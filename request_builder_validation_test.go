package busbar

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestNewRequestRequiresQueryParams(t *testing.T) {
	const server = "https://example.test"
	tests := []struct {
		operation string
		missing   func() (*http.Request, error)
		present   func() (*http.Request, error)
		want      url.Values
	}{
		{
			operation: "GetAuditRange",
			missing:   func() (*http.Request, error) { return NewGetAuditRangeRequest(server, nil) },
			present:   func() (*http.Request, error) { return NewGetAuditRangeRequest(server, &GetAuditRangeParams{}) },
			want:      url.Values{"from": {"0"}, "to": {"0"}},
		},
		{
			operation: "GetConfigDiff",
			missing:   func() (*http.Request, error) { return NewGetConfigDiffRequest(server, nil) },
			present:   func() (*http.Request, error) { return NewGetConfigDiffRequest(server, &GetConfigDiffParams{}) },
			want:      url.Values{"from": {"0"}, "to": {"0"}},
		},
		{
			operation: "GetPlugins",
			missing:   func() (*http.Request, error) { return NewGetPluginsRequest(server, nil) },
			present: func() (*http.Request, error) {
				return NewGetPluginsRequest(server, &GetPluginsParams{Type: "auth"})
			},
			want: url.Values{"type": {"auth"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.operation, func(t *testing.T) {
			req, err := tt.missing()
			if req != nil || err == nil || !strings.Contains(err.Error(), "missing required query parameters") {
				t.Fatalf("request = %v, error = %v, want a missing parameter error", req, err)
			}
			req, err = tt.present()
			if err != nil {
				t.Fatal(err)
			}
			if got := req.URL.Query(); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("query = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNewRequestAllowsNilOptionalParams(t *testing.T) {
	req, err := NewGetAuditRequest("https://example.test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if req.URL.RawQuery != "" {
		t.Errorf("query = %q, want empty", req.URL.RawQuery)
	}
}

func TestNewClientRejectsNilRequestEditor(t *testing.T) {
	for _, tt := range []struct {
		name   string
		option ClientOption
	}{
		{name: "WithRequestEditorFn", option: WithRequestEditorFn(nil)},
		{name: "custom option", option: func(c *Client) error {
			c.RequestEditors = []RequestEditorFn{nil}
			return nil
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client, err := NewClient("https://example.test", tt.option)
			if client != nil || err == nil || !strings.Contains(err.Error(), "request editor") {
				t.Fatalf("client = %v, error = %v, want a nil request editor error", client, err)
			}
		})
	}
}

func TestNilRequestEditorClosesRequestBody(t *testing.T) {
	for _, tt := range []struct {
		name       string
		configured []RequestEditorFn
		perRequest []RequestEditorFn
	}{
		{name: "directly configured", configured: []RequestEditorFn{nil}},
		{name: "per request", perRequest: []RequestEditorFn{nil}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := &Client{
				Server:         "https://example.test",
				Client:         unexpectedRequestDoer{t},
				RequestEditors: tt.configured,
			}
			body := &countingBody{remaining: 1}
			response, err := client.PostGroupsWithBody(t.Context(), nil, "application/json", body, tt.perRequest...)
			if response != nil || err == nil || !strings.Contains(err.Error(), "request editor at index 0 is nil") {
				t.Fatalf("response = %v, error = %v, want a nil request editor error", response, err)
			}
			if body.closes != 1 {
				t.Errorf("request body closed %d times, want once", body.closes)
			}
		})
	}
}

func TestClientRejectsNilOption(t *testing.T) {
	if _, err := NewClient("https://example.test", nil); err == nil {
		t.Fatal("missing client option was accepted")
	}
}

func TestCanceledTypedRequestSkipsBodyEncoding(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// This value reports a JSON error if the builder attempts to encode it.
	body := PostGroupsJSONRequestBody{AdditionalProperties: map[string]any{"invalid": make(chan int)}}
	client := &Client{Server: "https://example.test/"}
	if _, err := client.PostGroups(ctx, nil, body); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation before encoding the body, got %v", err)
	}
}

func TestConfigHistoryRequestsPreserveUint64Versions(t *testing.T) {
	const server = "https://example.test"
	const version uint64 = 18446744073709551615
	diff, err := NewGetConfigDiffRequest(server, &GetConfigDiffParams{From: version - 1, To: version})
	if err != nil {
		t.Fatal(err)
	}
	query := diff.URL.Query()
	if query.Get("from") != "18446744073709551614" || query.Get("to") != "18446744073709551615" {
		t.Fatalf("version diff query = %q", diff.URL.RawQuery)
	}
	detail, err := NewGetConfigVersionsVRequest(server, version)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := detail.URL.Path, "/api/v1/admin/config/versions/18446744073709551615"; got != want {
		t.Fatalf("version detail path = %q, want %q", got, want)
	}
}

func TestRecordTimeBoundsRetainFullUint64(t *testing.T) {
	const server = "https://example.test"
	from, to := ^uint64(0)-1, ^uint64(0)
	builders := []func() (*http.Request, error){
		func() (*http.Request, error) {
			return NewGetRecordsRequest(server, &GetRecordsParams{FromMs: &from, ToMs: &to})
		},
		func() (*http.Request, error) {
			return NewGetRecordsStreamRequest(server, &GetRecordsStreamParams{FromMs: &from, ToMs: &to})
		},
	}
	for _, build := range builders {
		req, err := build()
		if err != nil {
			t.Fatal(err)
		}
		if got := req.URL.Query(); got.Get("from_ms") != "18446744073709551614" || got.Get("to_ms") != "18446744073709551615" {
			t.Errorf("%s used unexpected time bounds: %s", req.URL.Path, req.URL.RawQuery)
		}
	}
}

func TestViewQueryPreservesWideTimeBoundsAndRepeatedFilters(t *testing.T) {
	const timestamp uint64 = 1793836800123
	params := &GetKindsKindInstancesIdViewsViewParams{
		FromMs: new(timestamp),
		ToMs:   new(timestamp),
		StepS:  new(uint64(60)),
		Filter: &[]string{"a:b", "c:d"},
	}
	req, err := NewGetKindsKindInstancesIdViewsViewRequest("https://example.test", "kind", "id", "view", params)
	if err != nil {
		t.Fatal(err)
	}
	want := url.Values{
		"from_ms": {"1793836800123"},
		"to_ms":   {"1793836800123"},
		"step_s":  {"60"},
		"filter":  {"a:b", "c:d"},
	}
	if got := req.URL.Query(); !reflect.DeepEqual(got, want) {
		t.Errorf("query = %v, want %v", got, want)
	}
}

func TestViewQueryOmitsEmptyFilter(t *testing.T) {
	params := &GetKindsKindInstancesIdViewsViewParams{Filter: &[]string{}}
	req, err := NewGetKindsKindInstancesIdViewsViewRequest("https://example.test", "kind", "id", "view", params)
	if err != nil {
		t.Fatal(err)
	}
	if req.URL.Query().Has("filter") {
		t.Errorf("empty filter was emitted in query %q", req.URL.RawQuery)
	}
}

func TestBuilderErrorClosesUnsentRequestBody(t *testing.T) {
	client := &Client{Server: "https://%zz", Client: unexpectedRequestDoer{t}}
	withResponses := &ClientWithResponses{ClientInterface: client}
	for _, tt := range []struct {
		name string
		send func(*countingBody) error
	}{
		{"WithBody", func(body *countingBody) error {
			_, err := client.PostGroupsWithBody(t.Context(), nil, "application/json", body)
			return err
		}},
		{"WithBodyWithResponse", func(body *countingBody) error {
			_, err := withResponses.PostGroupsWithBodyWithResponse(t.Context(), nil, "application/json", body)
			return err
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			body := &countingBody{remaining: 1}
			var parseErr *url.Error
			if err := tt.send(body); !errors.As(err, &parseErr) {
				t.Fatalf("error = %v, want a URL parse error", err)
			}
			if body.closes != 1 {
				t.Errorf("request body closed %d times, want once", body.closes)
			}
		})
	}
}
