package busbar

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
)

func TestResponseParseErrorRetainsRawBodyOnDecodeFailure(t *testing.T) {
	const rawBody = `{"id":"k1","token":"bb_secret_one_time_token","allowed_pools":123}`
	rsp := &http.Response{
		StatusCode: http.StatusCreated,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(rawBody)),
	}
	parsed, err := ParsePostKeysResponse(rsp)
	if parsed != nil || err == nil {
		t.Fatalf("expected decode error, got (%+v, %v)", parsed, err)
	}
	var parseErr *ResponseParseError
	if !errors.As(err, &parseErr) {
		t.Fatalf("expected *ResponseParseError, got %T: %v", err, err)
	}
	if parseErr.StatusCode() != http.StatusCreated {
		t.Fatalf("StatusCode() = %d, want %d", parseErr.StatusCode(), http.StatusCreated)
	}
	if string(parseErr.Body) != rawBody {
		t.Fatalf("Body = %q, want %q", string(parseErr.Body), rawBody)
	}
	if strings.Contains(parseErr.Error(), "bb_secret_one_time_token") {
		t.Fatalf("Error() leaked secret token: %q", parseErr.Error())
	}
	if got := parseErr.Error(); got != "parse HTTP response (status 201)" {
		t.Fatalf("Error() = %q, want %q", got, "parse HTTP response (status 201)")
	}

	// Verify rotated key decode failures also retain raw body for recovery.
	const malformedRotate = `{"id":"k1","token":"bb_rotated_secret",`
	rotateRsp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(malformedRotate)),
	}
	_, err = ParsePostKeysIdRotateResponse(rotateRsp)
	var rotateErr *ResponseParseError
	if !errors.As(err, &rotateErr) || rotateErr.StatusCode() != http.StatusOK || string(rotateErr.Body) != malformedRotate {
		t.Fatalf("rotate parse error lost status or body: %+v (%v)", rotateErr, err)
	}

	// Body read failures have no complete buffered body.
	readRsp := &http.Response{
		StatusCode: http.StatusBadGateway,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(iotest.ErrReader(errors.New("boom"))),
	}
	_, err = ParsePostKeysResponse(readRsp)
	var readErr *ResponseParseError
	if !errors.As(err, &readErr) || readErr.Body != nil {
		t.Fatalf("expected nil Body on read failure, got %+v (%v)", readErr, err)
	}
}

func TestKeyViewsTolerateUnknownNonListFields(t *testing.T) {
	const payload = `{
		"id":"k1",
		"token":"bb_one_time_token",
		"allowed_pools":["p1"],
		"tier":"enterprise",
		"beta":true,
		"quota":42,
		"meta":{"region":"us-east"},
		"tags":[1,2]
	}`

	// CreatedKeyView via response parser
	createdRsp, err := ParsePostKeysResponse(&http.Response{
		StatusCode: http.StatusCreated,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(payload)),
	})
	if err != nil || createdRsp.JSON201 == nil {
		t.Fatalf("ParsePostKeysResponse failed on unknown non-list fields: %v", err)
	}
	if createdRsp.JSON201.Id != "k1" || createdRsp.JSON201.Token != "bb_one_time_token" {
		t.Fatalf("CreatedKeyView lost core fields: %+v", createdRsp.JSON201)
	}
	if pools, ok := createdRsp.JSON201.Get("allowed_pools"); !ok || pools == nil || len(*pools) != 1 || (*pools)[0] != "p1" {
		t.Fatalf("CreatedKeyView lost allowed_pools: (%v, %v)", pools, ok)
	}
	for _, ignored := range []string{"tier", "beta", "quota", "meta", "tags"} {
		if _, found := createdRsp.JSON201.Get(ignored); found {
			t.Errorf("CreatedKeyView stored non-list unknown field %q", ignored)
		}
	}

	// KeyView via response parser
	keyRsp, err := ParseGetKeysIdResponse(finalSchemaResponse(payload))
	if err != nil || keyRsp.JSON200 == nil {
		t.Fatalf("ParseGetKeysIdResponse failed on unknown non-list fields: %v", err)
	}
	if keyRsp.JSON200.Id != "k1" {
		t.Fatalf("KeyView.Id = %q, want k1", keyRsp.JSON200.Id)
	}
	if pools, ok := keyRsp.JSON200.Get("allowed_pools"); !ok || pools == nil || len(*pools) != 1 || (*pools)[0] != "p1" {
		t.Fatalf("KeyView lost allowed_pools: (%v, %v)", pools, ok)
	}

	// RotatedKeyView via response parser
	rotRsp, err := ParsePostKeysIdRotateResponse(finalSchemaResponse(payload))
	if err != nil || rotRsp.JSON200 == nil {
		t.Fatalf("ParsePostKeysIdRotateResponse failed on unknown non-list fields: %v", err)
	}
	if rotRsp.JSON200.Id != "k1" || rotRsp.JSON200.Token == nil || *rotRsp.JSON200.Token != "bb_one_time_token" {
		t.Fatalf("RotatedKeyView lost core fields: %+v", rotRsp.JSON200)
	}

	// Malformed allowed_* grant fields must still fail on all key views.
	for _, bad := range []string{
		`{"id":"k1","allowed_pools":123}`,
		`{"id":"k1","allowed_tools":{"a":1}}`,
	} {
		var cv CreatedKeyView
		if err := json.Unmarshal([]byte(bad), &cv); err == nil {
			t.Errorf("CreatedKeyView accepted malformed grant %s", bad)
		}
		var kv KeyView
		if err := json.Unmarshal([]byte(bad), &kv); err == nil {
			t.Errorf("KeyView accepted malformed grant %s", bad)
		}
		var rv RotatedKeyView
		if err := json.Unmarshal([]byte(bad), &rv); err == nil {
			t.Errorf("RotatedKeyView accepted malformed grant %s", bad)
		}
	}

	// CreateKeyReq (request model) must still reject unknown non-grant fields.
	var createReq CreateKeyReq
	if err := json.Unmarshal([]byte(`{"name":"k1","tier":"enterprise"}`), &createReq); err == nil {
		t.Fatal("CreateKeyReq accepted unknown non-grant field")
	}
}

func TestNewStreamingHTTPClientHardeningAndRedirects(t *testing.T) {
	client := NewStreamingHTTPClient()
	if client.Timeout != 0 {
		t.Fatalf("NewStreamingHTTPClient().Timeout = %v, want 0", client.Timeout)
	}
	transport, ok := client.Transport.(*http.Transport)
	if !ok || transport == nil {
		t.Fatalf("NewStreamingHTTPClient().Transport = %T, want *http.Transport", client.Transport)
	}
	if defaultTransport, ok := http.DefaultTransport.(*http.Transport); ok && transport == defaultTransport {
		t.Fatal("NewStreamingHTTPClient() reused http.DefaultTransport without cloning")
	}
	if transport.TLSClientConfig == nil || transport.TLSClientConfig.MinVersion < tls.VersionTLS12 {
		t.Fatalf("TLS MinVersion = %v, want >= TLS 1.2", transport.TLSClientConfig)
	}

	// Default client also enforces TLS 1.2+.
	defaultClient := newDefaultHTTPClient()
	defaultTr, ok := defaultClient.Transport.(*http.Transport)
	if !ok || defaultTr == nil || defaultTr.TLSClientConfig == nil || defaultTr.TLSClientConfig.MinVersion < tls.VersionTLS12 {
		t.Fatalf("newDefaultHTTPClient() missing TLS 1.2+ hardening: %#v", defaultClient.Transport)
	}

	// Rejects HTTPS-to-HTTP downgrade on the same host and port.
	from, _ := http.NewRequest(http.MethodGet, "https://example.test:8443/api/v1/admin/audit/stream", nil)
	to, _ := http.NewRequest(http.MethodGet, "http://example.test:8443/api/v1/admin/audit/stream", nil)
	to.Header.Set("Authorization", "Bearer secret-token")
	if err := client.CheckRedirect(to, []*http.Request{from}); err != http.ErrUseLastResponse {
		t.Fatalf("HTTPS->HTTP downgrade returned %v, want http.ErrUseLastResponse", err)
	}

	// Rejects cross-origin redirects without forwarding Authorization.
	var attackerSawAuth bool
	attacker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			attackerSawAuth = true
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer attacker.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, attacker.URL+"/steal", http.StatusFound)
	}))
	defer origin.Close()

	sdkClient, err := NewClientWithResponses(
		origin.URL,
		WithHTTPClient(client),
		WithRequestEditorFn(func(_ context.Context, req *http.Request) error {
			req.Header.Set("Authorization", "Bearer top-secret")
			return nil
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := sdkClient.GetInfoWithResponse(context.Background())
	if err != nil {
		t.Fatalf("GetInfoWithResponse: %v", err)
	}
	if resp.StatusCode() != http.StatusFound {
		t.Fatalf("status = %d, want 302", resp.StatusCode())
	}
	if attackerSawAuth {
		t.Fatal("streaming client forwarded Authorization header across origins")
	}
}

func TestHookAttachmentIfMatchHeader(t *testing.T) {
	const wantETag = `"hook-etag-1"`
	const wantIdem = "idem-attach-1"

	var seenMethod, seenPath, seenIfMatch, seenIdem string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenMethod = r.Method
		seenPath = r.URL.Path
		seenIfMatch = r.Header.Get("If-Match")
		seenIdem = r.Header.Get("Idempotency-Key")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"name":"audit-hook","attachments":[]}`)
	}))
	defer server.Close()

	client, err := NewClientWithResponses(server.URL)
	if err != nil {
		t.Fatal(err)
	}

	etag := wantETag
	idem := wantIdem
	putResp, err := client.PutHooksNameAttachmentsTargetWithResponse(
		context.Background(),
		"audit-hook",
		"pools.default",
		&PutHooksNameAttachmentsTargetParams{
			IfMatch:        &etag,
			IdempotencyKey: &idem,
		},
		PutHooksNameAttachmentsTargetJSONRequestBody{},
	)
	if err != nil || putResp.JSON200 == nil {
		t.Fatalf("PUT attachment failed: (%+v, %v)", putResp, err)
	}
	if seenMethod != http.MethodPut || seenPath != "/api/v1/admin/hooks/audit-hook/attachments/pools.default" {
		t.Fatalf("unexpected PUT request: %s %s", seenMethod, seenPath)
	}
	if seenIfMatch != wantETag || seenIdem != wantIdem {
		t.Fatalf("PUT headers If-Match=%q Idempotency-Key=%q, want %q %q", seenIfMatch, seenIdem, wantETag, wantIdem)
	}

	delResp, err := client.DeleteHooksNameAttachmentsTargetWithResponse(
		context.Background(),
		"audit-hook",
		"pools.default",
		&DeleteHooksNameAttachmentsTargetParams{
			IfMatch:        &etag,
			IdempotencyKey: &idem,
		},
	)
	if err != nil || delResp.JSON200 == nil {
		t.Fatalf("DELETE attachment failed: (%+v, %v)", delResp, err)
	}
	if seenMethod != http.MethodDelete || seenPath != "/api/v1/admin/hooks/audit-hook/attachments/pools.default" {
		t.Fatalf("unexpected DELETE request: %s %s", seenMethod, seenPath)
	}
	if seenIfMatch != wantETag || seenIdem != wantIdem {
		t.Fatalf("DELETE headers If-Match=%q Idempotency-Key=%q, want %q %q", seenIfMatch, seenIdem, wantETag, wantIdem)
	}

	// Nil IfMatch omits the header.
	_, err = client.DeleteHooksNameAttachmentsTargetWithResponse(
		context.Background(),
		"audit-hook",
		"pools.default",
		&DeleteHooksNameAttachmentsTargetParams{},
	)
	if err != nil {
		t.Fatalf("DELETE attachment without If-Match: %v", err)
	}
	if seenIfMatch != "" {
		t.Fatalf("expected empty If-Match when nil, got %q", seenIfMatch)
	}
}
