package busbar

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPathDotSegmentsRemainResourceNames(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("X-Test-Request-URI", req.RequestURI)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	}))
	defer server.Close()

	client, err := NewClientWithResponses(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name        string
		wantPath    string
		wantEscaped string
	}{
		{name: ".", wantPath: "/api/v1/admin/hooks/.", wantEscaped: "/api/v1/admin/hooks/%2e"},
		{name: "..", wantPath: "/api/v1/admin/hooks/..", wantEscaped: "/api/v1/admin/hooks/%2e%2e"},
	} {
		req, err := NewGetHooksNameRequest("https://example.test/", tc.name)
		if err != nil {
			t.Fatal(err)
		}
		if req.URL.Path != tc.wantPath {
			t.Errorf("name %q resolved to %q, want %q", tc.name, req.URL.Path, tc.wantPath)
		}
		if got := strings.ToLower(req.URL.EscapedPath()); got != tc.wantEscaped {
			t.Errorf("name %q EscapedPath = %q, want %q", tc.name, req.URL.EscapedPath(), tc.wantEscaped)
		}
		reply, err := client.GetHooksNameWithResponse(t.Context(), tc.name)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.ToLower(reply.HTTPResponse.Header.Get("X-Test-Request-URI")); got != tc.wantEscaped {
			t.Errorf("name %q wire RequestURI = %q, want %q", tc.name, reply.HTTPResponse.Header.Get("X-Test-Request-URI"), tc.wantEscaped)
		}
	}
}

func TestClientPreservesBasePathBeforeQueryAndFragment(t *testing.T) {
	const (
		suffix  = "?next=/elsewhere/#details/"
		wantURI = "/a%2fb/api/v1/admin/info"
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("X-Test-Request-URI", req.RequestURI)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	}))
	defer server.Close()

	for _, tc := range []struct {
		name     string
		basePath string
		override bool
	}{
		{name: "constructor", basePath: "/a%2fb"},
		{name: "existing slash", basePath: "/a%2fb/"},
		{name: "override", basePath: "/a%2fb", override: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			baseURL := server.URL + tc.basePath + suffix
			var options []ClientOption
			if tc.override {
				options = append(options, WithBaseURL(baseURL))
				baseURL = "http://unused.invalid"
			}
			client, err := NewClientWithResponses(baseURL, options...)
			if err != nil {
				t.Fatal(err)
			}
			wantBase := server.URL + "/a%2fb/" + suffix
			if got := client.ClientInterface.(*Client).Server; got != wantBase {
				t.Fatalf("base URL = %q, want %q", got, wantBase)
			}
			reply, err := client.GetInfoWithResponse(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if reply == nil || reply.HTTPResponse == nil {
				t.Fatal("missing HTTP response")
			}
			if got := reply.HTTPResponse.Header.Get("X-Test-Request-URI"); got != wantURI {
				t.Fatalf("observed request URI = %q, want %q", got, wantURI)
			}
		})
	}
}

func TestClientAppendsOperationsToCurrentServerPath(t *testing.T) {
	doer := newCannedDoer("application/json", []byte("{}"))

	t.Run("server updated after construction", func(t *testing.T) {
		client, err := NewClient("https://example.test/previous/", WithHTTPClient(doer))
		if err != nil {
			t.Fatal(err)
		}
		const server = "https://example.test/dev-test"
		client.Server = server

		response, err := client.GetInfo(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		const want = "https://example.test/dev-test/api/v1/admin/info"
		if got := response.Request.URL.String(); got != want {
			t.Errorf("request URL = %q, want %q", got, want)
		}
		if client.Server != server {
			t.Errorf("Server = %q, want %q", client.Server, server)
		}
	})

	t.Run("server set directly with query and fragment", func(t *testing.T) {
		const server = "https://example.test/a%2fb?next=/elsewhere/#details/"
		client := &Client{Server: server, Client: doer}

		response, err := client.PostAuthCacheFlush(t.Context(), nil, PostAuthCacheFlushJSONRequestBody{})
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		const want = "https://example.test/a%2fb/api/v1/admin/auth/cache/flush"
		if got := response.Request.URL.String(); got != want {
			t.Errorf("request URL = %q, want %q", got, want)
		}
		if client.Server != server {
			t.Errorf("Server = %q, want %q", client.Server, server)
		}
	})
}

func TestStandaloneRequestKeepsBasePath(t *testing.T) {
	req, err := NewGetInfoRequest("https://gateway.example/a%2fb/ops?next=/elsewhere/#details/")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := req.URL.String(), "https://gateway.example/a%2fb/ops/api/v1/admin/info"; got != want {
		t.Fatalf("URL = %q, want %q", got, want)
	}
}

func TestAuditRangeRequestUsesUint64Bounds(t *testing.T) {
	from, to := uint64(1)<<63, ^uint64(0)
	req, err := NewGetAuditRangeRequest("https://gateway.example", &GetAuditRangeParams{From: from, To: to})
	if err != nil {
		t.Fatal(err)
	}
	if got := req.URL.Query(); got.Get("from") != "9223372036854775808" || got.Get("to") != "18446744073709551615" {
		t.Fatalf("incorrect audit bounds: %v", got)
	}
}

func TestGroupRequestsRejectEmptyName(t *testing.T) {
	client, err := NewClient("https://example.test", WithHTTPClient(unexpectedRequestDoer{t: t}))
	if err != nil {
		t.Fatal(err)
	}
	if response, err := client.GetGroupsName(t.Context(), ""); err == nil || response != nil {
		t.Fatalf("GET with empty name returned %v, %v", response, err)
	}
	if response, err := client.PutGroupsName(t.Context(), "", nil, PutGroupsNameJSONRequestBody{}); err == nil || response != nil {
		t.Fatalf("PUT with empty name returned %v, %v", response, err)
	}
}
