package busbar

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

// cannedDoer answers every request in memory, so the benchmarks measure the
// SDK's own request building and response parsing, not the network stack.
type cannedDoer struct {
	body   []byte
	header http.Header
}

func newCannedDoer(contentType string, body []byte) *cannedDoer {
	return &cannedDoer{body: body, header: http.Header{"Content-Type": {contentType}}}
}

func (d *cannedDoer) Do(req *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode:    http.StatusOK,
		Status:        "200 OK",
		Header:        d.header,
		Body:          io.NopCloser(bytes.NewReader(d.body)),
		ContentLength: int64(len(d.body)),
		Request:       req,
	}, nil
}

const benchInfoBody = `{"build":{"auth_modules":["tokens"],"hook_plugins":["ranking","complexity"],"weighted_floor":true},"config_persistence":true,"config_version":42,"process_boot_nonce":"0123456789abcdef0123456789abcdef","started_at":1700000000,"topology":{"models":12,"pools":3,"providers":4},"uptime_seconds":86400,"version":"1.6.0"}`

func benchKeysBody(n int) []byte {
	var b strings.Builder
	b.WriteString(`{"items":[`)
	for i := range n {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"allowed_pools":["default","pool-%d"],"created_at":%d,"enabled":true,"group":"team-%d","id":"key_%08d","labels":{"env":"prod","owner":"user-%d"},"name":"service key %d","state":"active"}`, i, 1700000000+i, i%7, i, i, i)
	}
	b.WriteString(`],"next_cursor":"c_0000200"}`)
	return []byte(b.String())
}

func benchConfigSettingsBody() []byte {
	var b strings.Builder
	b.WriteString(`{"applied":false,"config_version":7,"configuration":{`)
	for i := range 64 {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `"section_%d":{"enabled":true,"limit":%d,"ratio":0.%d5,"names":["a","b","c"],"nested":{"u64":18446744073709551615,"label":"value %d"}}`, i, i*1000, i, i)
	}
	b.WriteString(`}}`)
	return []byte(b.String())
}

func benchClient(b *testing.B, doer HttpRequestDoer) *ClientWithResponses {
	b.Helper()
	client, err := NewClientWithResponses("http://127.0.0.1:8081", WithHTTPClient(doer),
		WithRequestEditorFn(func(_ context.Context, req *http.Request) error {
			req.Header.Set("x-admin-token", "bench-token")
			return nil
		}))
	if err != nil {
		b.Fatal(err)
	}
	return client
}

func BenchmarkGetInfo(b *testing.B) {
	client := benchClient(b, newCannedDoer("application/json", []byte(benchInfoBody)))
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		rsp, err := client.GetInfoWithResponse(ctx)
		if err != nil || rsp.JSON200 == nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGetInfoCharset(b *testing.B) {
	client := benchClient(b, newCannedDoer("application/json; charset=utf-8", []byte(benchInfoBody)))
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		rsp, err := client.GetInfoWithResponse(ctx)
		if err != nil || rsp.JSON200 == nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGetKeys200(b *testing.B) {
	body := benchKeysBody(200)
	client := benchClient(b, newCannedDoer("application/json", body))
	ctx := context.Background()
	limit, prefix := "200", "key_"
	params := &GetKeysParams{Limit: &limit, Prefix: &prefix}
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for b.Loop() {
		rsp, err := client.GetKeysWithResponse(ctx, params)
		if err != nil || rsp.JSON200 == nil || len(rsp.JSON200.Items) != 200 {
			b.Fatal(err)
		}
	}
}

func BenchmarkGetKeysId(b *testing.B) {
	body := []byte(`{"allowed_pools":null,"created_at":1700000000,"enabled":true,"group":null,"id":"key_00000001","labels":{},"name":"svc","state":"active"}`)
	client := benchClient(b, newCannedDoer("application/json", body))
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		rsp, err := client.GetKeysIdWithResponse(ctx, "key_00000001")
		if err != nil || rsp.JSON200 == nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPatchKeysId(b *testing.B) {
	body := []byte(`{"allowed_pools":null,"created_at":1700000000,"enabled":false,"group":null,"id":"key_00000001","labels":{},"name":"svc","state":"disabled"}`)
	client := benchClient(b, newCannedDoer("application/json", body))
	ctx := context.Background()
	enabled := false
	b.ReportAllocs()
	for b.Loop() {
		rsp, err := client.PatchKeysIdWithResponse(ctx, "key_00000001", nil, UpdateKeyReq{Enabled: &enabled, GroupNull: true})
		if err != nil || rsp.JSON200 == nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGetConfigSettings(b *testing.B) {
	body := benchConfigSettingsBody()
	client := benchClient(b, newCannedDoer("application/json", body))
	ctx := context.Background()
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for b.Loop() {
		rsp, err := client.GetConfigSettingsWithResponse(ctx)
		if err != nil || rsp.JSON200 == nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkNewGetKeysIdRequest(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := NewGetKeysIdRequest("http://127.0.0.1:8081", "key_00000001"); err != nil {
			b.Fatal(err)
		}
	}
}

func benchAuditRangeBody(n int) []byte {
	var b strings.Builder
	b.WriteString(`{"from":1,"to":1000,"gaps":[],"incomplete":false,"next_cursor":null,"recipe":"audit-v1","records":[`)
	for i := range n {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"seq":"%d","at":"1700000000","actor":"key_%08d","action":"keys.patch","target":"key_%08d","outcome":"ok","fields":["enabled","group"],"hash":"%064x","key_id":"k1","signature":"%0128x"}`, i, i, i, i, i)
	}
	b.WriteString(`],"retention":{},"returned_from":"1","returned_to":"256","scan_limit":"64","scanned_positions":"64","semantics":"bounded_live_range","signature_domain":"audit","snapshot_to":"1000","truncated":false}`)
	return []byte(b.String())
}

func BenchmarkGetAuditRange256(b *testing.B) {
	body := benchAuditRangeBody(256)
	client := benchClient(b, newCannedDoer("application/json", body))
	ctx := context.Background()
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for b.Loop() {
		rsp, err := client.GetAuditRangeWithResponse(ctx, &GetAuditRangeParams{From: 1, To: 1000})
		if err != nil {
			b.Fatalf("get audit range: %v", err)
		}
		if rsp == nil {
			b.Fatal("get audit range returned no response")
		}
		if rsp.JSON200 == nil || len(rsp.JSON200.Records) != 256 {
			b.Fatalf("expected a 200 response with 256 audit records, got status %d with body %q",
				rsp.StatusCode(), rsp.Body[:min(200, len(rsp.Body))])
		}
	}
}
