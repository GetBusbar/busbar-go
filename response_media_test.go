package busbar

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestGeneratedResponseMediaBranchSelection(t *testing.T) {
	const (
		defaultBranch = 0
		noBodyBranch  = -1
	)
	for _, tt := range []struct {
		name        string
		status      int
		contentType string
		method      string
		body        string
		wantBranch  int
	}{
		{"success", 200, "application/json", http.MethodGet, `{}`, 200},
		{"known error", 401, "APPLICATION/JSON; charset=utf-8", http.MethodGet, `{}`, 401},
		{"fallback error", 418, "application/problem+json", http.MethodGet, `{}`, defaultBranch},
		{"non-JSON success", 200, "text/plain; note=json", http.MethodGet, "text", noBodyBranch},
		{"non-JSON fallback", 418, "application/notjson", http.MethodGet, "text", noBodyBranch},
		{"bodyless response", 200, "application/json", http.MethodHead, "", noBodyBranch},
		{"reset content", http.StatusResetContent, "application/json", http.MethodGet, "", noBodyBranch},
	} {
		t.Run(tt.name, func(t *testing.T) {
			original := &http.Response{
				StatusCode:    tt.status,
				Header:        http.Header{"Content-Type": {tt.contentType}, "Cache-Control": {"no-cache"}},
				Request:       &http.Request{Method: tt.method},
				Body:          io.NopCloser(strings.NewReader(tt.body)),
				ContentLength: int64(len(tt.body)),
			}
			response, err := ParseGetInfoResponse(original)
			if err != nil {
				t.Fatal(err)
			}
			if response.HTTPResponse != original || response.ContentType() != tt.contentType || string(response.Body) != tt.body {
				t.Fatal("parser changed response metadata or raw body")
			}
			for branch, selected := range map[int]bool{
				200:           response.JSON200 != nil,
				401:           response.JSON401 != nil,
				403:           response.JSON403 != nil,
				413:           response.JSON413 != nil,
				500:           response.JSON500 != nil,
				503:           response.JSON503 != nil,
				defaultBranch: response.JSONDefault != nil,
			} {
				if selected != (branch == tt.wantBranch) {
					t.Errorf("JSON branch %d selected = %v, want branch %d", branch, selected, tt.wantBranch)
				}
			}
			var cacheControl *string
			switch {
			case tt.status == 200 && response.Headers200 != nil:
				cacheControl = response.Headers200.CacheControl
			case tt.status == 401 && response.Headers401 != nil:
				cacheControl = response.Headers401.CacheControl
			case tt.status != http.StatusOK && tt.status != http.StatusUnauthorized && response.HeadersDefault != nil:
				cacheControl = response.HeadersDefault.CacheControl
			}
			if cacheControl == nil || *cacheControl != "no-cache" {
				t.Fatal("typed Cache-Control header did not bind")
			}
		})
	}
}

func TestResponseHeaderBinding(t *testing.T) {
	reply, err := ParseGetAuditResponse(&http.Response{
		StatusCode: http.StatusUnauthorized,
		Header: http.Header{
			"Content-Type":     {"application/json"},
			"Www-Authenticate": {`Bearer realm="audit"`, `Basic realm="audit"`},
			"Cache-Control":    {"no-store", "private"},
		},
		Body: io.NopCloser(strings.NewReader(`{}`)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if headers := reply.Headers401; headers == nil || headers.WWWAuthenticate == nil ||
		*headers.WWWAuthenticate != `Bearer realm="audit", Basic realm="audit"` ||
		headers.CacheControl == nil || *headers.CacheControl != "no-store, private" {
		t.Fatalf("unexpected authentication or cache headers: %+v", headers)
	}

	reply, err = ParseGetAuditResponse(&http.Response{
		StatusCode: http.StatusServiceUnavailable,
		Header: http.Header{
			"Content-Type": {"application/json"},
			"Retry-After":  {"Wed, 21 Oct 2026 07:28:00 GMT"},
		},
		Body: io.NopCloser(strings.NewReader(`{}`)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if reply.JSON503 == nil || reply.Headers503 == nil || reply.Headers503.RetryAfter != nil {
		t.Fatalf("expected parsed 503 body and unset integer Retry-After, got %+v", reply)
	}

	reply, err = ParseGetAuditResponse(&http.Response{
		StatusCode: http.StatusServiceUnavailable,
		Header: http.Header{
			"Content-Type": {"application/json"},
			"Retry-After":  {"10"},
		},
		Body: io.NopCloser(strings.NewReader(`{}`)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if reply.JSON503 == nil || reply.Headers503 == nil || reply.Headers503.RetryAfter == nil || *reply.Headers503.RetryAfter != 10 {
		t.Fatalf("expected parsed 503 body and Retry-After=10, got %+v", reply)
	}
}
