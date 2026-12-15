package busbar

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"
)

func TestMalformedEndpointErrorRedactsCredentials(t *testing.T) {
	const endpoint = "https://private-user:private-password@example.test/%zz"
	client, err := NewClientWithResponses(endpoint, WithHTTPClient(unexpectedRequestDoer{t}))
	if err != nil {
		t.Fatal(err)
	}
	_, clientErr := client.GetInfoWithResponse(t.Context())
	_, builderErr := NewGetInfoRequest(endpoint)
	_, overrideErr := NewClient("https://example.test", WithBaseURL(endpoint))

	for _, tt := range []struct {
		name string
		err  error
	}{
		{"client", clientErr},
		{"standalone builder", builderErr},
		{"WithBaseURL", overrideErr},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var parseErr *url.Error
			var escapeErr url.EscapeError
			if !errors.As(tt.err, &parseErr) || parseErr.Op != "parse" || !errors.As(tt.err, &escapeErr) {
				t.Fatalf("expected URL escape parse error, got %T", tt.err)
			}
			for _, secret := range []string{"private-user", "private-password"} {
				if strings.Contains(tt.err.Error(), secret) || strings.Contains(parseErr.URL, secret) {
					t.Error("endpoint parse error exposed credentials")
				}
			}
		})
	}
}

func TestDefaultClientDoesNotForwardAuthenticationAcrossOrigins(t *testing.T) {
	received := make(chan struct{}, 1)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received <- struct{}{}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" || r.Header.Get("X-Custom-Auth") != "secret" {
			t.Error("credential missing on the original request")
		}
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer source.Close()
	client, err := NewClient(source.URL, WithRequestEditorFn(func(_ context.Context, req *http.Request) error {
		req.Header.Set("Authorization", "Bearer secret")
		req.Header.Set("X-Custom-Auth", "secret")
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.GetInfo(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	select {
	case <-received:
		t.Fatal("cross-origin redirect was followed")
	default:
	}
	if response.StatusCode != http.StatusFound {
		t.Fatalf("status = %d", response.StatusCode)
	}
}

func TestRequestEditorReplacementBodyOnRedirect(t *testing.T) {
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		for _, replay := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/replay=%t", status, replay), func(t *testing.T) {
				const edited = `{"name":"edited"}`
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, err := io.ReadAll(r.Body)
					if err != nil || string(body) != edited || r.Method != http.MethodPost {
						t.Errorf("%s %s received body %q, err %v", r.Method, r.URL.Path, body, err)
					}
					if r.URL.Path == "/redirected" {
						w.WriteHeader(http.StatusNoContent)
						return
					}
					http.Redirect(w, r, "/redirected", status)
				}))
				defer server.Close()
				client, err := NewClient(server.URL)
				if err != nil {
					t.Fatal(err)
				}
				response, err := client.PostGroups(context.Background(), nil, PostGroupsJSONRequestBody{}, func(_ context.Context, req *http.Request) error {
					req.Body = io.NopCloser(strings.NewReader(edited))
					req.ContentLength = int64(len(edited))
					if replay {
						req.GetBody = func() (io.ReadCloser, error) {
							return io.NopCloser(strings.NewReader(edited)), nil
						}
					}
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
				defer response.Body.Close()
				want := status
				if replay {
					want = http.StatusNoContent
				}
				if response.StatusCode != want {
					t.Errorf("status = %d, want %d", response.StatusCode, want)
				}
			})
		}
	}
}

type replayBody struct {
	payload string
}

func (b *replayBody) open() (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader(b.payload)), nil
}

func TestRequestEditorsReplaceBoundGetBodyOnRedirect(t *testing.T) {
	first := &replayBody{payload: "first"}
	second := &replayBody{payload: "second"}
	replaceBody := func(body *replayBody) RequestEditorFn {
		return func(_ context.Context, req *http.Request) error {
			req.Body = io.NopCloser(strings.NewReader(body.payload))
			req.ContentLength = int64(len(body.payload))
			req.GetBody = body.open
			return nil
		}
	}
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				body, err := io.ReadAll(req.Body)
				if err != nil || req.Method != http.MethodPost || string(body) != second.payload {
					t.Errorf("%s %s received body %q, err %v; want POST with %q", req.Method, req.URL.Path, body, err, second.payload)
				}
				if req.URL.Path == "/redirected" {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				http.Redirect(w, req, "/redirected", status)
			}))
			defer server.Close()
			client, err := NewClient(server.URL, WithRequestEditorFn(replaceBody(first)))
			if err != nil {
				t.Fatal(err)
			}
			response, err := client.PostGroupsWithBody(context.Background(), nil, "text/plain", strings.NewReader("original"), replaceBody(second))
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != http.StatusNoContent {
				t.Errorf("status = %d, want %d", response.StatusCode, http.StatusNoContent)
			}
		})
	}
}

func TestRequestEditorsRestoreGetBodyOnRedirect(t *testing.T) {
	const original = "original"
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		for _, restore := range []string{"setter", "direct", "setter with current factory"} {
			t.Run(fmt.Sprintf("%d/%s", status, restore), func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					body, err := io.ReadAll(req.Body)
					if err != nil || req.Method != http.MethodPost || string(body) != original {
						t.Errorf("%s %s received body %q, err %v, want POST with %q", req.Method, req.URL.Path, body, err, original)
					}
					if req.URL.Path == "/redirected" {
						w.WriteHeader(http.StatusNoContent)
						return
					}
					http.Redirect(w, req, "/redirected", status)
				}))
				defer server.Close()

				var saved func() (io.ReadCloser, error)
				replacement := &replayBody{payload: "replacement"}
				client, err := NewClient(server.URL, WithRequestEditorFn(func(_ context.Context, req *http.Request) error {
					saved = req.GetBody
					body, err := replacement.open()
					if err != nil {
						return err
					}
					req.Body, req.ContentLength, req.GetBody = body, int64(len(replacement.payload)), replacement.open
					if restore == "setter with current factory" {
						SetRequestBody(req, body, req.ContentLength, saved)
					}
					return nil
				}))
				if err != nil {
					t.Fatal(err)
				}
				response, err := client.PostGroupsWithBody(t.Context(), nil, "text/plain", strings.NewReader(original), func(_ context.Context, req *http.Request) error {
					body := io.NopCloser(strings.NewReader(original))
					switch restore {
					case "setter":
						SetRequestBody(req, body, int64(len(original)), saved)
					case "direct":
						req.Body, req.ContentLength, req.GetBody = body, int64(len(original)), saved
					case "setter with current factory":
						SetRequestBody(req, body, int64(len(original)), req.GetBody)
					}
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
				defer response.Body.Close()
				if response.StatusCode != http.StatusNoContent {
					t.Errorf("status = %d, want %d", response.StatusCode, http.StatusNoContent)
				}
			})
		}
	}
}

func TestRequestEditorRemovesBodyWithHTTPClient(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, err := io.ReadAll(req.Body)
		if err != nil || len(body) != 0 {
			t.Errorf("received body %q, err %v, want an empty body", body, err)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	client, err := NewClient(server.URL, WithHTTPClient(server.Client()))
	if err != nil {
		t.Fatal(err)
	}
	for _, removal := range []struct {
		name string
		body io.ReadCloser
	}{{"nil", nil}, {"NoBody", http.NoBody}} {
		t.Run(removal.name, func(t *testing.T) {
			response, err := client.PostGroupsWithBody(t.Context(), nil, "text/plain", strings.NewReader("original"), func(_ context.Context, req *http.Request) error {
				req.Body = removal.body
				return nil
			}, func(_ context.Context, req *http.Request) error {
				if req.ContentLength != 0 || req.GetBody != nil {
					t.Errorf("after removal, ContentLength = %d, GetBody set = %t", req.ContentLength, req.GetBody != nil)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != http.StatusOK {
				t.Errorf("status = %d, want %d", response.StatusCode, http.StatusOK)
			}
		})
	}
}

func TestParseResponseRejectsOversizedBody(t *testing.T) {
	body := &countingBody{remaining: (64 << 20) + 1}
	response := &http.Response{StatusCode: 502, Header: make(http.Header), Body: body}
	_, err := ParseGetInfoResponse(response)
	if err == nil {
		t.Fatal("oversized response accepted")
	}
	if body.closes != 1 {
		t.Fatalf("response body closed %d times, want once", body.closes)
	}
}

type countingBody struct {
	remaining int64
	closes    int
}

func (b *countingBody) Read(p []byte) (int, error) {
	if b.remaining == 0 {
		return 0, io.EOF
	}
	n := len(p)
	if int64(n) > b.remaining {
		n = int(b.remaining)
	}
	for i := 0; i < n; i++ {
		p[i] = 'x'
	}
	b.remaining -= int64(n)
	return n, nil
}
func (b *countingBody) Close() error {
	b.closes++
	return nil
}

func TestParseNoContentResponseWithoutBody(t *testing.T) {
	original := &http.Response{
		StatusCode:    http.StatusNoContent,
		Header:        http.Header{"Cache-Control": {"no-store"}},
		ContentLength: 12,
	}
	response, err := ParseDeleteHooksNameResponse(original)
	if err != nil {
		t.Fatal(err)
	}
	if response.Body == nil || len(response.Body) != 0 || response.HTTPResponse != original {
		t.Fatal("expected an empty body and the original response")
	}
	if response.Headers204 == nil || response.Headers204.CacheControl == nil || *response.Headers204.CacheControl != "no-store" {
		t.Fatalf("unexpected typed headers: %+v", response.Headers204)
	}
	if original.Body != nil || original.ContentLength != 12 {
		t.Fatal("original response changed")
	}
}

func TestParseMetadataOnlyResponse(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		method string
		length int64
	}{
		{"unknown length", http.StatusOK, http.MethodGet, -1},
		{"HEAD", http.StatusOK, http.MethodHead, 12},
		{"informational", http.StatusEarlyHints, http.MethodGet, 12},
		{"not modified", http.StatusNotModified, http.MethodGet, 12},
	} {
		t.Run(tt.name, func(t *testing.T) {
			original := &http.Response{
				StatusCode:    tt.status,
				Request:       &http.Request{Method: tt.method},
				ContentLength: tt.length,
			}
			response, err := ParseGetInfoResponse(original)
			if err != nil {
				t.Fatal(err)
			}
			if response.Body == nil || len(response.Body) != 0 || response.HTTPResponse != original {
				t.Fatal("expected an empty body and the original response")
			}
		})
	}
}

func TestParseBodylessResponseWithJSONContentType(t *testing.T) {
	const (
		contentType   = "application/json"
		contentLength = 8 << 20
		lengthHeader  = "8388608"
	)
	for _, tt := range []struct {
		name   string
		method string
		status int
		body   io.ReadCloser
	}{
		{"304 with net/http body", http.MethodGet, http.StatusNotModified, http.NoBody},
		{"304 with nil body", http.MethodGet, http.StatusNotModified, nil},
		{"205 with nil body", http.MethodGet, http.StatusResetContent, nil},
		{"HEAD with net/http body", http.MethodHead, http.StatusOK, http.NoBody},
		{"HEAD with nil body", http.MethodHead, http.StatusOK, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			original := &http.Response{
				StatusCode: tt.status,
				Request:    &http.Request{Method: tt.method},
				Header: http.Header{
					"Content-Type":   {contentType},
					"Content-Length": {lengthHeader},
					"Cache-Control":  {"no-store"},
				},
				ContentLength: contentLength,
				Body:          tt.body,
			}
			response, err := ParseGetInfoResponse(original)
			if err != nil {
				t.Fatal(err)
			}
			if response.Body == nil || len(response.Body) != 0 || cap(response.Body) != 0 {
				t.Errorf("expected a non-nil empty body with zero capacity, got nil=%t len=%d cap=%d", response.Body == nil, len(response.Body), cap(response.Body))
			}
			if response.HTTPResponse != original || response.JSON200 != nil || response.JSONDefault != nil {
				t.Fatalf("expected a bodyless response with original metadata, got %+v", response)
			}
			if original.Header.Get("Content-Type") != contentType || original.Header.Get("Content-Length") != lengthHeader ||
				original.ContentLength != contentLength || original.Body != tt.body {
				t.Fatal("original response metadata changed")
			}
			if tt.method == http.MethodHead && (response.Headers200 == nil || response.Headers200.CacheControl == nil || *response.Headers200.CacheControl != "no-store") {
				t.Fatalf("unexpected typed headers: %+v", response.Headers200)
			}
		})
	}
}

func TestParseResponseMissingRequiredJSONBody(t *testing.T) {
	original := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
	}
	response, err := ParseGetInfoResponse(original)
	var parse *ResponseParseError
	var syntax *json.SyntaxError
	if response != nil || !errors.As(err, &parse) || parse.HTTPResponse != original || !errors.As(err, &syntax) {
		t.Fatalf("expected a JSON syntax error with the original response, got %v", err)
	}
}

func TestParseResponseClassifiesBeforeClosingBody(t *testing.T) {
	for _, tt := range []struct {
		name, method, reusedMethod string
		contentType, reusedType    string
		payload                    string
		wantJSON                   bool
	}{
		{"GET reused as HEAD", http.MethodGet, http.MethodHead, "application/json", "application/json", `{}`, true},
		{"HEAD reused as GET", http.MethodHead, http.MethodGet, "application/json", "text/plain", "", false},
		{"JSON header replaced", http.MethodGet, http.MethodGet, "application/problem+json", "text/plain", `{}`, true},
		{"text header replaced", http.MethodGet, http.MethodGet, "text/plain", "application/json", "plain text", false},
		{"missing header added", http.MethodGet, http.MethodGet, "", "application/json", "plain text", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			request := &http.Request{Method: tt.method}
			header := http.Header{"Cache-Control": {"no-store"}}
			if tt.contentType != "" {
				header.Set("Content-Type", tt.contentType)
			}
			original := &http.Response{
				StatusCode:    http.StatusOK,
				Status:        "200 OK",
				Header:        header,
				Request:       request,
				ContentLength: int64(len(tt.payload)),
			}
			body := &requestReuseBody{Reader: strings.NewReader(tt.payload), onClose: func() {
				request.Method = tt.reusedMethod
				header.Set("Content-Type", tt.reusedType)
				header.Values("Cache-Control")[0] = "public"
				header.Del("Cache-Control")
				original.StatusCode = http.StatusUnauthorized
				original.Status = "401 Unauthorized"
			}}
			original.Body = body
			response, err := ParseGetInfoResponse(original)
			if body.closes != 1 {
				t.Errorf("response body closed %d times, want once", body.closes)
			}
			if err != nil {
				t.Fatal(err)
			}
			if response.HTTPResponse != original || (response.JSON200 != nil) != tt.wantJSON {
				t.Fatalf("expected original metadata and JSON presence %t, got %+v", tt.wantJSON, response)
			}
			if response.StatusCode() != http.StatusOK || response.Status() != "200 OK" {
				t.Errorf("typed status = %d %q, want 200 and %q", response.StatusCode(), response.Status(), "200 OK")
			}
			if got := response.ContentType(); got != tt.contentType {
				t.Errorf("ContentType() = %q, want pre-close value %q", got, tt.contentType)
			}
			if response.Headers200 == nil || response.Headers200.CacheControl == nil || *response.Headers200.CacheControl != "no-store" {
				t.Fatalf("expected pre-close Cache-Control, got %+v", response.Headers200)
			}
		})
	}
}

func TestParseErrorKeepsStatusAfterClosingBody(t *testing.T) {
	original := &http.Response{
		StatusCode:    http.StatusOK,
		Header:        http.Header{"Content-Type": {"application/json"}},
		ContentLength: -1,
	}
	original.Body = &requestReuseBody{Reader: strings.NewReader("{"), onClose: func() {
		original.StatusCode = http.StatusUnauthorized
	}}
	_, err := ParseGetInfoResponse(original)
	var parse *ResponseParseError
	var syntax *json.SyntaxError
	if !errors.As(err, &parse) || !errors.As(err, &syntax) || parse.HTTPResponse != original || parse.StatusCode() != http.StatusOK || parse.Error() != "parse HTTP response (status 200)" {
		t.Fatalf("expected a JSON parse error for the original response and status, got %v", err)
	}
}

func TestStreamResponsePreservesContentTypeAfterClose(t *testing.T) {
	const contentType = "text/event-stream; charset=utf-8"
	header := http.Header{"Content-Type": {contentType}}
	body := &requestReuseBody{Reader: strings.NewReader(""), onClose: func() {
		header.Set("Content-Type", "text/plain")
	}}
	original := &http.Response{StatusCode: http.StatusOK, Header: header, Body: body}
	response, err := ParseGetAuditStreamResponse(original)
	if err != nil {
		t.Fatal(err)
	}
	if body.closes != 0 {
		t.Fatalf("stream body closed during parsing")
	}
	if err := response.HTTPResponse.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if got := response.ContentType(); got != contentType {
		t.Errorf("ContentType() = %q, want %q", got, contentType)
	}
	manual := GetAuditStreamResponse{HTTPResponse: original}
	if got := manual.ContentType(); got != "text/plain" {
		t.Errorf("manually constructed response ContentType() = %q, want text/plain", got)
	}
}

type requestReuseBody struct {
	io.Reader
	onClose func()
	closes  int
}

func (b *requestReuseBody) Close() error {
	b.closes++
	b.onClose()
	return nil
}

func TestParseResponseRejectsMissingResponseOrDeclaredBody(t *testing.T) {
	response, err := ParseGetInfoResponse(nil)
	var parse *ResponseParseError
	if response != nil || !errors.As(err, &parse) || parse.HTTPResponse != nil || errors.Unwrap(err) == nil {
		t.Fatalf("expected a parse error for the missing response, got %v", err)
	}

	for _, body := range []io.ReadCloser{nil, http.NoBody} {
		original := &http.Response{StatusCode: http.StatusOK, ContentLength: 12, Body: body}
		response, err = ParseGetInfoResponse(original)
		if response != nil || !errors.As(err, &parse) || parse.HTTPResponse != original || !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("expected a truncated body error with the original response, got %v", err)
		}
	}
}

func TestDefaultClientAllowsSameOriginRedirect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/info") {
			http.Redirect(w, r, "/final", http.StatusFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer secret" || r.Header.Get("X-Custom-Auth") != "secret" {
			t.Error("credential missing on same-origin redirect")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	client, err := NewClient(server.URL, WithRequestEditorFn(func(_ context.Context, r *http.Request) error {
		r.Header.Set("Authorization", "Bearer secret")
		r.Header.Set("X-Custom-Auth", "secret")
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.GetInfo(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d", response.StatusCode)
	}
}

func TestDefaultClientRejectsSameOriginRedirectChangingPatchToGet(t *testing.T) {
	for _, status := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/canonical" {
					t.Errorf("unexpected redirected %s request", r.Method)
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"id":"key1","enabled":true}`)
					return
				}
				http.Redirect(w, r, "/canonical", status)
			}))
			defer server.Close()
			client, err := NewClientWithResponses(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			enabled := false
			response, err := client.PatchKeysIdWithResponse(context.Background(), "key1", nil, UpdateKeyReq{Enabled: &enabled})
			if err != nil {
				t.Fatal(err)
			}
			if response.StatusCode() != status || response.JSON200 != nil {
				t.Fatalf("status = %d, JSON200 = %v, want %d and nil", response.StatusCode(), response.JSON200, status)
			}
		})
	}
}

func TestParseResponseRecognizesJSONMediaType(t *testing.T) {
	for _, contentType := range []string{"application/JSON", "APPLICATION/JSON; charset=utf-8", "application/problem+json"} {
		original := &http.Response{StatusCode: 401, Header: http.Header{"Content-Type": []string{contentType}}, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"unauthorized","message":"denied"}}`))}
		response, err := ParseGetInfoResponse(original)
		if err != nil {
			t.Fatal(err)
		}
		if response.JSON401 == nil {
			t.Errorf("did not parse %q", contentType)
		}
		if response.HTTPResponse != original || original.Header.Get("Content-Type") != contentType {
			t.Fatal("original response changed")
		}
	}
}

func TestDefaultClientHasSafeTimeout(t *testing.T) {
	if got := newDefaultHTTPClient().Timeout; got != DefaultHTTPTimeout {
		t.Fatalf("default HTTP client Timeout = %v, want %v", got, DefaultHTTPTimeout)
	}
}

func TestDefaultTimeoutOutlastsLongPollWait(t *testing.T) {
	spec, err := os.ReadFile("openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Paths map[string]map[string]struct {
			Parameters []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				Schema      struct {
					Maximum json.Number `json:"maximum"`
				} `json:"schema"`
			} `json:"parameters"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(spec, &document); err != nil {
		t.Fatal(err)
	}
	describedMaximum := regexp.MustCompile(`\(0\.\.(\d+)\)`)
	for _, path := range []string{"/api/v1/admin/audit", "/api/v1/admin/records"} {
		longest := -1
		for _, parameter := range document.Paths[path]["get"].Parameters {
			if parameter.Name != "wait" {
				continue
			}
			bound := parameter.Schema.Maximum.String()
			if match := describedMaximum.FindStringSubmatch(parameter.Description); bound == "" && match != nil {
				bound = match[1]
			}
			if seconds, err := strconv.Atoi(bound); err == nil {
				longest = seconds
			}
		}
		if longest < 0 {
			t.Fatalf("GET %s: no bounded wait parameter", path)
		}
		// Leave room for connecting and transferring the response after the wait.
		if wait := time.Duration(longest) * time.Second; DefaultHTTPTimeout < wait+15*time.Second {
			t.Errorf("GET %s waits up to %v, DefaultHTTPTimeout %v leaves no room for the response", path, wait, DefaultHTTPTimeout)
		}
	}
}

func TestDefaultClientRejectsSchemeChangeOnSameHostAndPort(t *testing.T) {
	from, _ := http.NewRequest(http.MethodGet, "https://example.test:8443/info", nil)
	to, _ := http.NewRequest(http.MethodGet, "http://example.test:8443/info", nil)
	to.Header.Set("Authorization", "Bearer secret")
	to.Header.Set("X-Custom-Auth", "secret")
	if err := newDefaultHTTPClient().CheckRedirect(to, []*http.Request{from}); err != http.ErrUseLastResponse {
		t.Fatalf("scheme change returned %v, want http.ErrUseLastResponse", err)
	}
}

func TestDefaultClientRedirectLimit(t *testing.T) {
	client := newDefaultHTTPClient()
	origin := &url.URL{Scheme: "https", Host: "example.test"}
	replay := &countingBody{remaining: 4}
	to := &http.Request{URL: origin, Body: replay}
	via := make([]*http.Request, 10)
	for i := range via {
		via[i] = &http.Request{URL: origin}
	}
	if err := client.CheckRedirect(to, via[:9]); err != nil {
		t.Errorf("CheckRedirect with 9 prior requests returned %v, want nil", err)
	}
	if replay.closes != 0 {
		t.Fatalf("allowed redirect closed replay body %d times, want 0", replay.closes)
	}
	if err := client.CheckRedirect(to, via); err == nil {
		t.Error("CheckRedirect with 10 prior requests returned nil, want an error")
	}
	if replay.closes != 0 {
		t.Fatalf("CheckRedirect pre-closed replay body %d times before net/http cleanup, want 0", replay.closes)
	}
}

type singleCloseBody struct {
	reader       *strings.Reader
	panicOnReuse bool
	closed       chan struct{}
	closes       *int
}

func (b *singleCloseBody) Read(p []byte) (int, error) { return b.reader.Read(p) }
func (b *singleCloseBody) Close() error {
	*b.closes++
	if b.panicOnReuse {
		close(b.closed)
	}
	return nil
}

func TestDefaultClientRedirectLimitClosesReplayBodyOnce(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", server.URL+"/loop")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer server.Close()

	req, err := http.NewRequest(http.MethodPost, server.URL+"/start", nil)
	if err != nil {
		t.Fatal(err)
	}
	var bodies []*int
	req.GetBody = func() (io.ReadCloser, error) {
		closes := 0
		bodies = append(bodies, &closes)
		// The 11th body (index 10) is never sent because CheckRedirect stops
		// after 10 redirects; net/http's uerr must be the sole caller of Close.
		return &singleCloseBody{
			reader:       strings.NewReader("payload"),
			panicOnReuse: len(bodies) == 11,
			closed:       make(chan struct{}),
			closes:       &closes,
		}, nil
	}
	req.Body, err = req.GetBody()
	if err != nil {
		t.Fatal(err)
	}

	client := newDefaultHTTPClient()
	client.Transport = server.Client().Transport
	resp, err := client.Do(req)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "stopped after 10 redirects") {
		t.Fatalf("Do returned err=%v, want stopped after 10 redirects", err)
	}
	if len(bodies) != 11 {
		t.Fatalf("got %d replay bodies, want 11", len(bodies))
	}
	if *bodies[10] != 1 {
		t.Fatalf("final unsent replay body closed %d times, want 1", *bodies[10])
	}
}

func TestDefaultClientRejectsRedirectDroppingHostOverride(t *testing.T) {
	from, _ := http.NewRequest(http.MethodGet, "https://gateway.example/info", nil)
	from.Host = "tenant-a.internal"
	to, _ := http.NewRequest(http.MethodGet, "https://gateway.example/next", nil)
	if err := newDefaultHTTPClient().CheckRedirect(to, []*http.Request{from}); err != http.ErrUseLastResponse {
		t.Fatalf("redirect clearing Host override returned %v, want http.ErrUseLastResponse", err)
	}
	sameHost, _ := http.NewRequest(http.MethodGet, "https://gateway.example/next", nil)
	sameHost.Host = "TENANT-A.INTERNAL:443"
	if err := newDefaultHTTPClient().CheckRedirect(sameHost, []*http.Request{from}); err != nil {
		t.Fatalf("redirect preserving Host override returned %v, want nil", err)
	}
	fromExplicitDefaultPort, _ := http.NewRequest(http.MethodGet, "https://gateway.example/info", nil)
	fromExplicitDefaultPort.Host = "gateway.example:443"
	if err := newDefaultHTTPClient().CheckRedirect(to, []*http.Request{fromExplicitDefaultPort}); err != nil {
		t.Fatalf("redirect matching URL host and default port returned %v, want nil", err)
	}
	crossOriginPreservingHost, _ := http.NewRequest(http.MethodGet, "https://attacker.example/next", nil)
	crossOriginPreservingHost.Host = "tenant-a.internal"
	if err := newDefaultHTTPClient().CheckRedirect(crossOriginPreservingHost, []*http.Request{from}); err != http.ErrUseLastResponse {
		t.Fatalf("cross-origin redirect preserving Host override returned %v, want http.ErrUseLastResponse", err)
	}
	scopedFrom, _ := http.NewRequest(http.MethodGet, "http://[fe80::1%25en0]:8081/info", nil)
	scopedFrom.Host = "[fe80::1%en0]:8081"
	scopedTo, _ := http.NewRequest(http.MethodGet, "http://[fe80::1%25en0]:8081/next", nil)
	if err := newDefaultHTTPClient().CheckRedirect(scopedTo, []*http.Request{scopedFrom}); err != nil {
		t.Fatalf("same-origin scoped IPv6 redirect returned %v, want nil", err)
	}
}

func TestUpdateKeyReqUnmarshalReplacesLabelsOnReuse(t *testing.T) {
	initial := map[string]string{"env": "prod", "team": "core"}
	req := UpdateKeyReq{Labels: &initial}
	if err := json.Unmarshal([]byte(`{"labels":{}}`), &req); err != nil {
		t.Fatal(err)
	}
	if req.Labels == nil || len(*req.Labels) != 0 {
		t.Fatalf("got labels=%v, want empty map", req.Labels)
	}
	if len(initial) != 2 {
		t.Fatalf("mutated caller's original map: %v", initial)
	}
	if err := json.Unmarshal([]byte(`{"labels":{"only":"new"}}`), &req); err != nil {
		t.Fatal(err)
	}
	if req.Labels == nil || len(*req.Labels) != 1 || (*req.Labels)["only"] != "new" {
		t.Fatalf("got labels=%v, want map[only:new]", req.Labels)
	}
}

func TestUpdateKeyReqUnmarshalDoesNotWriteCallerStorage(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		wantErr     bool
	}{
		{"failed decode", `{"labels":{"env":"dev"},"allow_caller_credential":["b"],"enabled":"off"}`, true},
		{"successful decode", `{"labels":{"env":"dev"},"allow_caller_credential":["b"]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			labels := map[string]string{"env": "prod"}
			callerLabels := labels
			credentials := make([]string, 1, 4)
			credentials[0] = "a"
			callerCredentials := credentials[:cap(credentials)]
			req := UpdateKeyReq{Labels: &labels, AllowCallerCredential: &credentials}
			if err := json.Unmarshal([]byte(tc.input), &req); (err != nil) != tc.wantErr {
				t.Fatalf("Unmarshal error = %v, wantErr %v", err, tc.wantErr)
			}
			if callerLabels["env"] != "prod" || len(callerLabels) != 1 {
				t.Errorf("decode wrote into the caller's labels map: %v", callerLabels)
			}
			if callerCredentials[0] != "a" {
				t.Errorf("decode wrote into the caller's credential storage: %v", callerCredentials)
			}
			if tc.wantErr {
				return
			}
			if req.Labels == nil || (*req.Labels)["env"] != "dev" {
				t.Errorf("labels = %v, want env=dev", req.Labels)
			}
			if req.AllowCallerCredential == nil || len(*req.AllowCallerCredential) != 1 || (*req.AllowCallerCredential)[0] != "b" {
				t.Errorf("allow_caller_credential = %v, want [b]", req.AllowCallerCredential)
			}
		})
	}
}

func TestRedirectDefaultPortIsSameOrigin(t *testing.T) {
	for _, pair := range [][2]string{{"https://example.test", "https://EXAMPLE.test:443/final"}, {"http://example.test:80", "http://example.test/final"}} {
		from, _ := url.Parse(pair[0])
		to, _ := url.Parse(pair[1])
		err := newDefaultHTTPClient().CheckRedirect(&http.Request{URL: to}, []*http.Request{{URL: from}})
		if err != nil {
			t.Errorf("same origin %v rejected: %v", pair, err)
		}
	}
}

func TestSameRedirectHostname(t *testing.T) {
	for _, tt := range []struct {
		name string
		a, b string
		want bool
	}{
		{"ASCII DNS case", "example.test", "EXAMPLE.test", true},
		{"distinct ASCII labels", "first.test", "other.test", false},
		{"different hostname lengths", "example.test", "sample.test", false},
		{"identical Unicode", "café.test", "café.test", true},
		{"distinct Unicode labels", "café.test", "cafè.test", false},
		{"Unicode with ASCII label case change", "café.test", "café.TEST", false},
		{"unscoped IPv6 hex case", "2001:db8::ab", "2001:DB8::AB", true},
		{"identical scoped IPv6", "fe80::1%uplink", "fe80::1%uplink", true},
		{"scoped IPv6 address case", "fe80::ab%uplink", "FE80::AB%uplink", true},
		{"scoped IPv6 zone case", "fe80::1%uplink", "fe80::1%UPLINK", false},
		{"scoped IPv6 address and zone case", "fe80::ab%uplink", "FE80::AB%UPLINK", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			from := &http.Request{URL: &url.URL{Scheme: "http", Host: net.JoinHostPort(tt.a, "80")}}
			to := &http.Request{URL: &url.URL{Scheme: "http", Host: net.JoinHostPort(tt.b, "80")}}
			err := newDefaultHTTPClient().CheckRedirect(to, []*http.Request{from})
			if (err == nil) != tt.want {
				t.Errorf("redirect from %q to %q: %v, want allowed=%t", tt.a, tt.b, err, tt.want)
			}
		})
	}
}

func TestParseResponseIgnoresJSONInNonJSONMediaType(t *testing.T) {
	for _, contentType := range []string{"text/plain; note=json", "application/notjson"} {
		original := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{contentType}}, Body: io.NopCloser(strings.NewReader("not JSON"))}
		response, err := ParseGetInfoResponse(original)
		if err != nil {
			t.Fatalf("%q: %v", contentType, err)
		}
		if response.JSON200 != nil || string(response.Body) != "not JSON" || response.HTTPResponse != original {
			t.Fatalf("unexpected response for %q", contentType)
		}
	}
}

func TestMalformedJSONRetainsHTTPContext(t *testing.T) {
	original := &http.Response{StatusCode: 401, Header: http.Header{"Content-Type": []string{"application/json"}, "Retry-After": []string{"10"}}, Body: io.NopCloser(strings.NewReader("{"))}
	_, err := ParseGetInfoResponse(original)
	if err == nil {
		t.Fatal("malformed JSON accepted")
	}
	if !strings.Contains(err.Error(), "401") {
		t.Fatalf("HTTP status missing: %v", err)
	}
	var parse *ResponseParseError
	if !errors.As(err, &parse) || parse.HTTPResponse != original || parse.HTTPResponse.Header.Get("Retry-After") != "10" {
		t.Fatalf("HTTP metadata lost: %v", err)
	}
	var syntax *json.SyntaxError
	if !errors.As(err, &syntax) {
		t.Fatalf("JSON cause lost: %v", err)
	}
}

func TestResponseParseErrorMessageKeepsReaderDetailsInCause(t *testing.T) {
	cause := errors.New("response reader example detail")
	original := &http.Response{
		StatusCode: http.StatusBadGateway,
		Body:       io.NopCloser(iotest.ErrReader(cause)),
	}
	_, err := ParseGetInfoResponse(original)
	if got := fmt.Sprint(err); got != "parse HTTP response (status 502)" {
		t.Fatalf("unexpected error message %q", got)
	}
	var parse *ResponseParseError
	if !errors.As(err, &parse) || parse.HTTPResponse != original || parse.Err != cause || !errors.Is(err, cause) {
		t.Fatal("expected the original response and reader error")
	}
}

type interfaceFieldRequestBody struct {
	io.ReadCloser
	value any
}

type sliceFieldRequestBody struct {
	io.ReadCloser
	data []byte
}

func TestRequestEditorClosesDisplacedBodies(t *testing.T) {
	doErr := errors.New("doer failed")
	for _, tt := range []struct {
		name      string
		wrap      bool
		remove    bool
		closeInDo bool
		doErr     error
	}{
		{name: "independent replacement", closeInDo: true},
		{name: "wrapper", wrap: true, closeInDo: true},
		{name: "custom doer skips close"},
		{name: "custom doer returns error", wrap: true, doErr: doErr},
		{name: "body removed", remove: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			original := &countingBody{remaining: 3}
			replacement := &countingBody{remaining: 2}
			doer := requestDoerFunc(func(req *http.Request) (*http.Response, error) {
				if tt.remove {
					if req.Body != http.NoBody || original.closes != 1 {
						t.Fatalf("removed body = %v, original close count = %d", req.Body, original.closes)
					}
				} else {
					if original.closes != 0 {
						t.Fatalf("original closed before the doer read the body")
					}
					want := "xx"
					if tt.wrap {
						want = "prefix:xxx"
					}
					body, err := io.ReadAll(req.Body)
					if err != nil || string(body) != want {
						t.Fatalf("body = %q, %v, want %q", body, err, want)
					}
					if tt.closeInDo {
						if err := req.Body.Close(); err != nil {
							t.Fatal(err)
						}
					}
				}
				if tt.doErr != nil {
					return nil, tt.doErr
				}
				return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
			})
			client, err := NewClient("https://example.test", WithHTTPClient(doer))
			if err != nil {
				t.Fatal(err)
			}
			rsp, err := client.PostGroupsWithBody(context.Background(), nil, "text/plain", original, func(_ context.Context, req *http.Request) error {
				switch {
				case tt.remove:
					req.Body = http.NoBody
				case tt.wrap:
					req.Body = struct {
						io.Reader
						io.Closer
					}{io.MultiReader(strings.NewReader("prefix:"), req.Body), req.Body}
				default:
					req.Body = replacement
				}
				return nil
			})
			if err != tt.doErr {
				t.Fatalf("Do error = %v, want %v", err, tt.doErr)
			}
			if rsp != nil {
				_ = rsp.Body.Close()
			}
			if original.closes != 1 {
				t.Errorf("original closed %d times, want once", original.closes)
			}
			if !tt.wrap && !tt.remove && (replacement.remaining != 0 || replacement.closes != 1) {
				t.Errorf("replacement has %d unread bytes and %d closes, want all bytes read and one close", replacement.remaining, replacement.closes)
			}
		})
	}
}

func TestRequestEditorClosesBodyInstalledOnBodylessRequest(t *testing.T) {
	installed := &countingBody{remaining: 2}
	doer := requestDoerFunc(func(req *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(req.Body)
		if err != nil || string(body) != "xx" {
			t.Errorf("doer received body %q, err %v, want %q", body, err, "xx")
		}
		return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
	})
	client, err := NewClient("https://example.test", WithHTTPClient(doer))
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.PostGroupsWithBody(t.Context(), nil, "text/plain", nil, func(_ context.Context, req *http.Request) error {
		if req.Body != nil {
			t.Fatalf("initial request body = %v, want nil", req.Body)
		}
		req.Body = installed
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if installed.closes != 1 {
		t.Errorf("installed body closed %d times, want once", installed.closes)
	}
}

func TestRequestEditorsCloseAllReplacedBodies(t *testing.T) {
	for _, name := range []string{"success", "second editor error"} {
		t.Run(name, func(t *testing.T) {
			original := &countingBody{remaining: 1}
			intermediate := &countingBody{remaining: 2}
			final := &countingBody{remaining: 3}
			var editorErr error
			var doer HttpRequestDoer = requestDoerFunc(func(req *http.Request) (*http.Response, error) {
				body, err := io.ReadAll(req.Body)
				if err != nil || string(body) != "xxx" {
					t.Errorf("doer received body %q, err %v; want %q", body, err, "xxx")
				}
				return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, req.Body.Close()
			})
			if name == "second editor error" {
				editorErr = errors.New("second editor declined")
				doer = unexpectedRequestDoer{t}
			}
			client, err := NewClient("https://example.test", WithHTTPClient(doer), WithRequestEditorFn(func(_ context.Context, req *http.Request) error {
				req.Body = intermediate
				return nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			response, err := client.PostGroupsWithBody(context.Background(), nil, "text/plain", original, func(_ context.Context, req *http.Request) error {
				req.Body = final
				return editorErr
			})
			if err != editorErr {
				t.Errorf("request returned %v, want %v", err, editorErr)
			}
			if response != nil {
				_ = response.Body.Close()
			}
			for _, body := range []struct {
				name   string
				closes int
			}{{"original", original.closes}, {"intermediate", intermediate.closes}, {"final", final.closes}} {
				if body.closes != 1 {
					t.Errorf("%s body closed %d times, want once", body.name, body.closes)
				}
			}
		})
	}
}

func TestRequestEditorClosesBodiesFromRepeatedSetRequestBody(t *testing.T) {
	editorErr := errors.New("request editor declined")
	for _, tt := range []struct {
		name string
		err  error
	}{
		{name: "success"},
		{name: "editor error", err: editorErr},
	} {
		t.Run(tt.name, func(t *testing.T) {
			original := &countingBody{remaining: 1}
			intermediate := &countingBody{remaining: 2}
			final := &countingBody{remaining: 3}
			var doer HttpRequestDoer = unexpectedRequestDoer{t}
			if tt.err == nil {
				doer = requestDoerFunc(func(req *http.Request) (*http.Response, error) {
					if original.closes != 0 || intermediate.closes != 0 || final.closes != 0 {
						t.Fatal("request bodies closed before the doer received the request")
					}
					body, err := io.ReadAll(req.Body)
					if err != nil || string(body) != "xxx" {
						t.Fatalf("body = %q, %v, want %q", body, err, "xxx")
					}
					if err := req.Body.Close(); err != nil {
						t.Fatal(err)
					}
					return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
				})
			}
			client, err := NewClient("https://example.test", WithHTTPClient(doer))
			if err != nil {
				t.Fatal(err)
			}
			var editedReq *http.Request
			response, err := client.PostGroupsWithBody(t.Context(), nil, "text/plain", original, func(_ context.Context, req *http.Request) error {
				editedReq = req
				SetRequestBody(req, sliceFieldRequestBody{ReadCloser: intermediate}, 2, nil)
				SetRequestBody(req, sliceFieldRequestBody{ReadCloser: final}, 3, nil)
				return tt.err
			})
			if err != tt.err {
				t.Fatalf("request error = %v, want %v", err, tt.err)
			}
			if editedReq == nil {
				t.Fatal("request editor was not invoked")
			}
			if _, leaked := activeRequestBodyEdits.Load(editedReq); leaked {
				t.Fatal("activeRequestBodyEdits retained entry after request editors finished")
			}
			if response != nil {
				_ = response.Body.Close()
			}
			for name, body := range map[string]*countingBody{"original": original, "intermediate": intermediate, "final": final} {
				if body.closes != 1 {
					t.Errorf("%s body closed %d times, want once", name, body.closes)
				}
			}
		})
	}
}

func TestRequestEditorsCloseRestoredBodiesOnce(t *testing.T) {
	editorErr := errors.New("request editor declined")
	for _, tt := range []struct {
		name          string
		acrossEditors bool
		direct        bool
		nextEditor    bool
		err           error
	}{
		{name: "same editor"},
		{name: "same editor error", err: editorErr},
		{name: "across editors", acrossEditors: true},
		{name: "direct restoration", acrossEditors: true, direct: true},
		{name: "direct restoration before another editor", acrossEditors: true, direct: true, nextEditor: true},
		{name: "direct restoration on editor error", acrossEditors: true, direct: true, err: editorErr},
	} {
		t.Run(tt.name, func(t *testing.T) {
			original := &countingBody{remaining: 1}
			temporary := &countingBody{remaining: 2}
			var doer HttpRequestDoer = unexpectedRequestDoer{t}
			if tt.err == nil {
				doer = requestDoerFunc(func(req *http.Request) (*http.Response, error) {
					if original.closes != 0 || temporary.closes != 0 {
						t.Fatal("request bodies closed before the doer received the request")
					}
					body, err := io.ReadAll(req.Body)
					if err != nil || string(body) != "x" {
						t.Fatalf("body = %q, %v, want %q", body, err, "x")
					}
					return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, req.Body.Close()
				})
			}
			restore := func(_ context.Context, req *http.Request) error {
				if tt.direct {
					req.Body = original
					req.ContentLength = 1
				} else {
					SetRequestBody(req, original, 1, nil)
				}
				return tt.err
			}
			options := []ClientOption{WithHTTPClient(doer)}
			var editors []RequestEditorFn
			if tt.acrossEditors {
				options = append(options, WithRequestEditorFn(func(_ context.Context, req *http.Request) error {
					SetRequestBody(req, temporary, 2, nil)
					return nil
				}))
				editors = append(editors, restore)
			} else {
				editors = append(editors, func(ctx context.Context, req *http.Request) error {
					SetRequestBody(req, temporary, 2, nil)
					return restore(ctx, req)
				})
			}
			if tt.nextEditor {
				editors = append(editors, func(_ context.Context, _ *http.Request) error { return nil })
			}
			client, err := NewClient("https://example.test", options...)
			if err != nil {
				t.Fatal(err)
			}
			response, err := client.PostGroupsWithBody(t.Context(), nil, "text/plain", original, editors...)
			if err != tt.err {
				t.Fatalf("request error = %v, want %v", err, tt.err)
			}
			if response != nil {
				_ = response.Body.Close()
			}
			for name, body := range map[string]*countingBody{"original": original, "temporary": temporary} {
				if body.closes != 1 {
					t.Errorf("%s body closed %d times, want once", name, body.closes)
				}
			}
		})
	}
}

func TestRequestEditorDirectSameBodyReassignmentPreservesGetBody(t *testing.T) {
	for _, tt := range []struct {
		name string
		wrap func(io.ReadCloser) io.ReadCloser
	}{
		{
			name: "comparable pointer body",
			wrap: func(body io.ReadCloser) io.ReadCloser { return body },
		},
		{
			name: "non-comparable slice-backed body",
			wrap: func(body io.ReadCloser) io.ReadCloser {
				return sliceFieldRequestBody{ReadCloser: body, data: []byte{1, 2, 3}}
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			raw := &countingBody{remaining: 4}
			body := tt.wrap(raw)
			replay := func() (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader("replayed")), nil
			}
			doer := requestDoerFunc(func(req *http.Request) (*http.Response, error) {
				if req.GetBody == nil {
					t.Fatal("req.GetBody was cleared after direct reassignment of the same body")
				}
				replayed, err := req.GetBody()
				if err != nil {
					t.Fatalf("req.GetBody() error = %v", err)
				}
				defer replayed.Close()
				got, err := io.ReadAll(replayed)
				if err != nil || string(got) != "replayed" {
					t.Fatalf("replayed body = %q (%v), want %q", got, err, "replayed")
				}
				return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, req.Body.Close()
			})
			client, err := NewClient(
				"https://example.test",
				WithHTTPClient(doer),
				WithRequestEditorFn(func(_ context.Context, req *http.Request) error {
					SetRequestBody(req, body, 4, replay)
					return nil
				}),
			)
			if err != nil {
				t.Fatal(err)
			}
			response, err := client.PostGroupsWithBody(t.Context(), nil, "text/plain", nil, func(_ context.Context, req *http.Request) error {
				req.Body = body
				return nil
			})
			if err != nil {
				t.Fatalf("request error = %v", err)
			}
			_ = response.Body.Close()
			if raw.closes != 1 {
				t.Fatalf("raw body closed %d times, want once", raw.closes)
			}
		})
	}
}

func TestDefaultClientClosesUnusedReplayBodyOnRejectedCrossOriginRedirect(t *testing.T) {
	var targetHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		targetHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Location", target.URL+"/next")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer origin.Close()

	initial := &countingBody{remaining: 4}
	replay := &countingBody{remaining: 4}
	client, err := NewClient(origin.URL)
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.PostGroupsWithBody(t.Context(), nil, "text/plain", nil, func(_ context.Context, req *http.Request) error {
		SetRequestBody(req, initial, 4, func() (io.ReadCloser, error) {
			return replay, nil
		})
		return nil
	})
	if err != nil {
		t.Fatalf("request error = %v", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusTemporaryRedirect {
		t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusTemporaryRedirect)
	}
	if targetHits.Load() != 0 {
		t.Fatalf("cross-origin redirect target received %d requests, want 0", targetHits.Load())
	}
	if replay.closes != 1 {
		t.Fatalf("unused replay body closed %d times, want 1", replay.closes)
	}
}

type opaqueFuncRequestBody struct {
	read  func([]byte) (int, error)
	close func() error
}

func (b opaqueFuncRequestBody) Read(p []byte) (int, error) { return b.read(p) }
func (b opaqueFuncRequestBody) Close() error               { return b.close() }

func newOpaqueFuncRequestBody(payload string, closed *int) opaqueFuncRequestBody {
	r := strings.NewReader(payload)
	return opaqueFuncRequestBody{
		read:  func(p []byte) (int, error) { return r.Read(p) },
		close: func() error { *closed++; return nil },
	}
}

type privateReadCloser interface{ io.ReadCloser }
type wrappedFuncRequestBody struct{ privateReadCloser }

func TestRequestEditorReassignsSameOpaqueFuncBody(t *testing.T) {
	var closes int
	body := newOpaqueFuncRequestBody("first", &closes)
	testReassignFuncBody(t, body, &closes)
}

func TestRequestEditorReassignsFuncBodyInPrivateInterface(t *testing.T) {
	var closes int
	body := wrappedFuncRequestBody{newOpaqueFuncRequestBody("first", &closes)}
	testReassignFuncBody(t, body, &closes)
}

func TestRequestBodyPrivateInterfaceDistinguishesClosures(t *testing.T) {
	makeBody := func(closed *int) interfaceFieldRequestBody {
		return interfaceFieldRequestBody{ReadCloser: http.NoBody, value: func() { *closed++ }}
	}
	var firstCloses, secondCloses int
	first, second := makeBody(&firstCloses), makeBody(&secondCloses)
	if !sameRequestBodyValue(first, first) || sameRequestBodyValue(first, second) {
		t.Fatal("private interface must preserve the identity of the captured closure")
	}
}

func testReassignFuncBody[T io.ReadCloser](t *testing.T, body T, closes *int) {
	t.Helper()
	replay := func() (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("first")), nil
	}
	doer := requestDoerFunc(func(req *http.Request) (*http.Response, error) {
		if req.ContentLength != 5 || req.GetBody == nil {
			t.Errorf("after reassignment, ContentLength = %d, GetBody set = %t", req.ContentLength, req.GetBody != nil)
		}
		return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, req.Body.Close()
	})
	client, err := NewClient(
		"https://example.test",
		WithHTTPClient(doer),
		WithRequestEditorFn(func(_ context.Context, req *http.Request) error {
			SetRequestBody(req, body, 5, replay)
			return nil
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.PostGroupsWithBody(t.Context(), nil, "text/plain", nil, func(_ context.Context, req *http.Request) error {
		// Box the concrete value again instead of copying the tracked interface.
		req.Body = body
		return nil
	})
	if err != nil {
		t.Fatalf("request error = %v", err)
	}
	_ = response.Body.Close()
	if *closes != 1 {
		t.Fatalf("body closed %d times, want once", *closes)
	}
}

func TestRequestEditorReplacementWithOpaqueFuncBodiesAreDistinct(t *testing.T) {
	var firstCloses, secondCloses int
	first := newOpaqueFuncRequestBody("first", &firstCloses)
	second := newOpaqueFuncRequestBody("second", &secondCloses)
	doer := requestDoerFunc(func(req *http.Request) (*http.Response, error) {
		got, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatalf("ReadAll(req.Body) error = %v", err)
		}
		if string(got) != "second" {
			t.Fatalf("sent body = %q, want %q", got, "second")
		}
		return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, req.Body.Close()
	})
	client, err := NewClient(
		"https://example.test",
		WithHTTPClient(doer),
		WithRequestEditorFn(func(_ context.Context, req *http.Request) error {
			SetRequestBody(req, first, 5, nil)
			return nil
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.PostGroupsWithBody(t.Context(), nil, "text/plain", nil, func(_ context.Context, req *http.Request) error {
		req.Body = second
		return nil
	})
	if err != nil {
		t.Fatalf("request error = %v", err)
	}
	_ = response.Body.Close()
	if firstCloses != 1 || secondCloses != 1 {
		t.Fatalf("closes = (first:%d, second:%d), want (1, 1)", firstCloses, secondCloses)
	}
}

func TestRequestEditorDirectUnequalLengthReplacementResetsContentLength(t *testing.T) {
	longer := `{"name":"replacement-body-much-longer-than-original-typed-payload"}`
	var received string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read replacement body: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		received = string(body)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client, err := NewClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.PostGroups(t.Context(), nil, PostGroupsJSONRequestBody{Name: "a"}, func(_ context.Context, req *http.Request) error {
		req.Body = io.NopCloser(strings.NewReader(longer))
		return nil
	})
	if err != nil {
		t.Fatalf("PostGroups with longer direct replacement failed: %v", err)
	}
	_ = response.Body.Close()
	if received != longer {
		t.Fatalf("received body = %q, want %q", received, longer)
	}
}

func TestRequestEditorDirectOverrideAfterSetRequestBodyClearsGetBodyAndClosesIntermediate(t *testing.T) {
	original := &countingBody{remaining: 4}
	intermediate := &countingBody{remaining: 4}
	final := &countingBody{remaining: 4}
	replay := func() (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("stale")), nil
	}
	doer := requestDoerFunc(func(req *http.Request) (*http.Response, error) {
		if req.GetBody != nil {
			t.Fatal("stale GetBody from SetRequestBody was retained after direct req.Body replacement")
		}
		if original.closes != 0 || intermediate.closes != 0 || final.closes != 0 {
			t.Fatal("request bodies closed before doer received request")
		}
		return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, req.Body.Close()
	})
	client, err := NewClient("https://example.test", WithHTTPClient(doer))
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.PostGroupsWithBody(t.Context(), nil, "text/plain", original, func(_ context.Context, req *http.Request) error {
		SetRequestBody(req, intermediate, 4, replay)
		req.Body = final
		return nil
	})
	if err != nil {
		t.Fatalf("request error = %v", err)
	}
	_ = response.Body.Close()
	for name, body := range map[string]*countingBody{
		"original":     original,
		"intermediate": intermediate,
		"final":        final,
	} {
		if body.closes != 1 {
			t.Errorf("%s body closed %d times, want once", name, body.closes)
		}
	}
}

func TestRequestEditorErrorClosesUnsentBody(t *testing.T) {
	for _, tt := range []struct {
		name      string
		perCall   bool
		clearBody bool
		swapBody  bool
		wrapBody  func(io.ReadCloser) io.ReadCloser
	}{
		{name: "client editor"},
		{name: "call editor", perCall: true},
		{name: "client editor clears body", clearBody: true},
		{name: "call editor clears body", perCall: true, clearBody: true},
		{name: "call editor replaces body", perCall: true, swapBody: true},
		{name: "body with slice in interface field", wrapBody: func(body io.ReadCloser) io.ReadCloser {
			return interfaceFieldRequestBody{ReadCloser: body, value: []byte{1}}
		}},
		{name: "replacement has same non-comparable type", perCall: true, swapBody: true, wrapBody: func(body io.ReadCloser) io.ReadCloser {
			return sliceFieldRequestBody{ReadCloser: body, data: []byte{1}}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			editorErr := errors.New("request editor declined")
			var replacement *countingBody
			editor := func(_ context.Context, req *http.Request) error {
				if tt.clearBody {
					req.Body = nil
				}
				if tt.swapBody {
					replacement = &countingBody{remaining: 1}
					req.Body = replacement
					if tt.wrapBody != nil {
						req.Body = tt.wrapBody(replacement)
					}
				}
				return editorErr
			}
			options := []ClientOption{WithHTTPClient(unexpectedRequestDoer{t})}
			var callEditors []RequestEditorFn
			if tt.perCall {
				callEditors = append(callEditors, editor)
			} else {
				options = append(options, WithRequestEditorFn(editor))
			}
			client, err := NewClient("https://example.test", options...)
			if err != nil {
				t.Fatal(err)
			}
			body := &countingBody{remaining: 1}
			var requestBody io.ReadCloser = body
			if tt.wrapBody != nil {
				requestBody = tt.wrapBody(body)
			}
			response, err := client.PostGroupsWithBody(context.Background(), nil, "application/json", requestBody, callEditors...)
			if response != nil || err != editorErr {
				t.Fatalf("expected the editor error, got %v", err)
			}
			if body.closes != 1 {
				t.Fatalf("request body closed %d times, want once", body.closes)
			}
			if replacement != nil && replacement.closes != 1 {
				t.Fatalf("replacement request body closed %d times, want once", replacement.closes)
			}
		})
	}
}

type unexpectedRequestDoer struct {
	t *testing.T
}

func (d unexpectedRequestDoer) Do(*http.Request) (*http.Response, error) {
	d.t.Fatal("doer received a request rejected by an editor")
	return nil, nil
}

type blockingUpgradedBody struct {
	reads  int
	closes int
}

func (b *blockingUpgradedBody) Read([]byte) (int, error) {
	b.reads++
	return 0, errors.New("unexpected read on 101 Switching Protocols upgraded stream")
}

func (b *blockingUpgradedBody) Close() error {
	b.closes++
	return nil
}

func TestParseSwitchingProtocolsDoesNotReadUpgradedBody(t *testing.T) {
	body := &blockingUpgradedBody{}
	original := &http.Response{
		StatusCode: http.StatusSwitchingProtocols,
		Request:    &http.Request{Method: http.MethodGet},
		Header:     http.Header{"Upgrade": {"websocket"}, "Connection": {"Upgrade"}},
		Body:       body,
	}
	response, err := ParseGetInfoResponse(original)
	if err != nil {
		t.Fatalf("unexpected error parsing 101 response: %v", err)
	}
	if body.reads != 0 {
		t.Fatalf("101 upgraded body was read %d times, want 0", body.reads)
	}
	if body.closes != 1 {
		t.Fatalf("101 upgraded body was closed %d times, want 1", body.closes)
	}
	if response.Body == nil || len(response.Body) != 0 {
		t.Fatalf("expected empty body for 101 response, got %q", response.Body)
	}
}

func TestNewClientRejectsTypedNilDoer(t *testing.T) {
	for _, doer := range []HttpRequestDoer{(*http.Client)(nil), requestDoerFunc(nil)} {
		if client, err := NewClient("https://example.test", WithHTTPClient(doer)); client != nil || err == nil || !strings.Contains(err.Error(), "typed nil") {
			t.Fatalf("typed nil %T: client = %v, error = %v", doer, client, err)
		}
	}
	if client, err := NewClient("https://example.test", WithHTTPClient(nil)); err != nil || client.Client == nil {
		t.Fatalf("nil interface did not select the default doer: %v", err)
	}
}

func TestParseResponseRejectsShortJSONBody(t *testing.T) {
	original := &http.Response{
		StatusCode:    http.StatusOK,
		ContentLength: 100,
		Header:        http.Header{"Content-Type": {"application/json"}},
		Body:          io.NopCloser(strings.NewReader(`{}`)),
	}
	got, err := ParseGetInfoResponse(original)
	var parse *ResponseParseError
	if got != nil || !errors.Is(err, io.ErrUnexpectedEOF) || !errors.As(err, &parse) || parse.HTTPResponse != original {
		t.Fatalf("short body: got %+v, %v", got, err)
	}
}

func TestResponseParserAbortsBeforeClosingOversizedBody(t *testing.T) {
	for _, standalone := range []bool{false, true} {
		t.Run(fmt.Sprint(standalone), func(t *testing.T) {
			reader := &countingBody{remaining: MaxResponseBodyBytes + 100}
			var transportCtx context.Context
			aborted := false
			body := &requestReuseBody{Reader: reader, onClose: func() {
				if standalone && !aborted || !standalone && (transportCtx == nil || transportCtx.Err() != context.Canceled) {
					t.Error("body was closed before aborting the stream")
				}
			}}
			rsp := &http.Response{StatusCode: http.StatusOK, ContentLength: -1, Body: body}
			var err error
			if standalone {
				rsp.Body = WithResponseAbort(body, func() { aborted = true })
				_, err = ParseGetInfoResponse(rsp)
			} else {
				doer := requestDoerFunc(func(req *http.Request) (*http.Response, error) {
					transportCtx = req.Context()
					return rsp, nil
				})
				client, clientErr := NewClientWithResponses("https://example.test", WithHTTPClient(doer))
				if clientErr != nil {
					t.Fatal(clientErr)
				}
				_, err = client.GetInfoWithResponse(t.Context())
			}
			if !errors.Is(err, errResponseBodyTooLarge) || body.closes != 1 || reader.remaining != 99 {
				t.Fatalf("oversized body: error %v, closes %d, remaining %d", err, body.closes, reader.remaining)
			}
		})
	}
}
