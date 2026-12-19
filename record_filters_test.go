package busbar

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestRecordAttributeFilterEncodesQuery(t *testing.T) {
	queries := make(chan url.Values, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries <- r.URL.Query()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	client, err := NewClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	limit := 5
	rsp, err := client.GetRecords(context.Background(), &GetRecordsParams{Limit: &limit},
		WithRecordAttributeFilter("region", "eu west"), WithRecordAttributeFilter("tier", "a&b=c"))
	if err != nil {
		t.Fatal(err)
	}
	_ = rsp.Body.Close()
	query := <-queries
	for name, want := range map[string]string{"limit": "5", "attr.region": "eu west", "attr.tier": "a&b=c"} {
		if got := query[name]; len(got) != 1 || got[0] != want {
			t.Errorf("query %s = %q, want %q (all: %v)", name, got, want, query)
		}
	}
}

func TestRecordAttributeFilterRejectsMisuse(t *testing.T) {
	records, err := NewGetRecordsRequest("https://example.test/api/v1/admin", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := WithRecordAttributeFilter("", "x")(context.Background(), records); err == nil {
		t.Error("accepted an empty attribute name")
	}
	info, err := NewGetInfoRequest("https://example.test/api/v1/admin")
	if err != nil {
		t.Fatal(err)
	}
	if err := WithRecordAttributeFilter("region", "eu")(context.Background(), info); err == nil || info.URL.RawQuery != "" {
		t.Errorf("filtered a request other than GET /records: %v, %q", err, info.URL.RawQuery)
	}
	groupsRecords, err := http.NewRequest(http.MethodGet, "https://example.test/api/v1/admin/groups/records", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := WithRecordAttributeFilter("region", "eu")(context.Background(), groupsRecords); err == nil || groupsRecords.URL.RawQuery != "" {
		t.Errorf("filtered /groups/records: %v, %q", err, groupsRecords.URL.RawQuery)
	}
	encodedSlashReq, err := http.NewRequest(http.MethodGet, "https://example.test/api/v1/admin/groups/x%2Fapi%2Fv1%2Fadmin%2Frecords", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := WithRecordAttributeFilter("region", "eu")(context.Background(), encodedSlashReq); err == nil || encodedSlashReq.URL.RawQuery != "" {
		t.Errorf("filtered encoded-slash group path: %v, %q", err, encodedSlashReq.URL.RawQuery)
	}
	proxyRecords, err := NewGetRecordsRequest("https://example.test/proxy", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := WithRecordAttributeFilter("region", "eu")(context.Background(), proxyRecords); err != nil || proxyRecords.URL.RawQuery != "attr.region=eu" {
		t.Errorf("prefixed GET /api/v1/admin/records failed: err=%v query=%q", err, proxyRecords.URL.RawQuery)
	}
	escapedProxyRecords, err := NewGetRecordsRequest("https://example.test/my%20proxy", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := WithRecordAttributeFilter("region", "eu")(context.Background(), escapedProxyRecords); err != nil || escapedProxyRecords.URL.RawQuery != "attr.region=eu" {
		t.Errorf("escaped-prefix GET /api/v1/admin/records failed: err=%v query=%q", err, escapedProxyRecords.URL.RawQuery)
	}
	for _, opaque := range []string{"/api/v1/admin/info", "/api/v1/admin/records"} {
		opaqueReq := &http.Request{
			Method: http.MethodGet,
			URL: &url.URL{
				Scheme: "https",
				Host:   "example.test",
				Path:   "/api/v1/admin/records",
				Opaque: opaque,
			},
		}
		if err := WithRecordAttributeFilter("region", "eu")(context.Background(), opaqueReq); err == nil || opaqueReq.URL.RawQuery != "" {
			t.Errorf("filtered URL with Opaque=%q: err=%v query=%q", opaque, err, opaqueReq.URL.RawQuery)
		}
	}
}
