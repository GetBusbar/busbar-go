package busbar

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestUnionAccessorsRejectWrongVariant(t *testing.T) {
	appliedPayload := `{"operation":"key.rotate","resource":"key:key-1","effect":"applied","recovery":"rotate_with_new_action","credential_recoverable":false,"error":{"code":"mutation_applied","message":"cache refresh failed"}}`
	ordinaryErrPayload := `{"code":"conflict","error":{"code":"conflict","message":"already exists"}}`

	var applied409 PostKeysIdRotate409JSONResponseBody
	if err := json.Unmarshal([]byte(appliedPayload), &applied409); err != nil {
		t.Fatal(err)
	}
	if _, err := applied409.AsMutationAppliedError(); err != nil {
		t.Fatalf("AsMutationAppliedError on applied payload: %v", err)
	}
	if _, err := applied409.AsError(); err == nil {
		t.Fatal("AsError accepted MutationAppliedError payload")
	}

	var plain409 PostKeysIdRotate409JSONResponseBody
	if err := json.Unmarshal([]byte(ordinaryErrPayload), &plain409); err != nil {
		t.Fatal(err)
	}
	if _, err := plain409.AsError(); err != nil {
		t.Fatalf("AsError on ordinary error payload: %v", err)
	}
	if _, err := plain409.AsMutationAppliedError(); err == nil {
		t.Fatal("AsMutationAppliedError accepted ordinary Error payload")
	}

	var cred LibraryCredentialView
	if err := json.Unmarshal([]byte(`{"binding":"instance","instance":"oidc-1"}`), &cred); err != nil {
		t.Fatal(err)
	}
	if _, err := cred.AsLibraryCredentialView0(); err == nil {
		t.Fatal("AsLibraryCredentialView0 accepted instance binding")
	}
	if _, err := cred.AsLibraryCredentialView1(); err == nil {
		t.Fatal("AsLibraryCredentialView1 accepted instance binding")
	}
	if got, err := cred.AsLibraryCredentialView2(); err != nil || got.Instance != "oidc-1" {
		t.Fatalf("AsLibraryCredentialView2 = (%#v, %v)", got, err)
	}
}

func TestRotatedKeyViewReuseClearsPreviousRepresentation(t *testing.T) {
	var view RotatedKeyView
	first := `{"id":"k1","name":"n1","group":"g1","enabled":true,"created_at":1,"labels":{},"state":"active","etag":"e1","minted_by":"u","minted_via":null,"idp_subject":null,"binding_mode":"bearer","admin":{},"revocation":null,"deleted_at":null,"rotation":{},"credentials":[],"origin":"local","token":"bbk_tok1","expires_at":1234}`
	if err := json.Unmarshal([]byte(first), &view); err != nil {
		t.Fatal(err)
	}
	if view.Token == nil || view.ExpiresAt == nil {
		t.Fatalf("first decode missing token/expires_at: %#v", view)
	}
	second := `{"id":"k2","name":"n2","group":"g1","enabled":true,"created_at":2,"labels":{},"state":"active","etag":"e2","minted_by":"u","minted_via":null,"idp_subject":null,"binding_mode":"bearer","admin":{},"revocation":null,"deleted_at":null,"rotation":{},"credentials":[],"origin":"local","secret":"legacy_sec"}`
	if err := json.Unmarshal([]byte(second), &view); err != nil {
		t.Fatal(err)
	}
	if view.Token != nil || view.ExpiresAt != nil {
		t.Fatalf("reused RotatedKeyView retained stale token/expires_at: token=%v expires_at=%v", view.Token, view.ExpiresAt)
	}
	if view.Secret == nil || *view.Secret != "legacy_sec" {
		t.Fatalf("second decode missing secret: %#v", view.Secret)
	}
}

func TestConfigInputLimitRejectsCrossVariantMerge(t *testing.T) {
	var lim ConfigInputLimit
	if err := lim.FromConfigInputLimit0(ConfigInputLimit0{Requests: 10, Per: "day"}); err != nil {
		t.Fatal(err)
	}
	before, err := json.Marshal(lim)
	if err != nil {
		t.Fatal(err)
	}
	err = lim.MergeConfigInputLimit1(ConfigInputLimit1{Tokens: 20, Per: "day"})
	if err == nil || !strings.Contains(err.Error(), `cannot merge "tokens" limit into a limit with "requests"`) {
		t.Fatalf("cross-variant limit merge error = %v", err)
	}
	after, err := json.Marshal(lim)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("failed cross-variant merge mutated receiver: %s -> %s", before, after)
	}
}

func TestRootSettingsNullMergePreservesPendingEdit(t *testing.T) {
	var body PutConfigSettingsJSONBody
	var firstLimits PutConfigSettingsJSONBody_0_Limits
	if err := firstLimits.FromPutConfigSettingsJSONBody0Limits0(PutConfigSettingsJSONBody0Limits0{
		"request_body_max_bytes": uint64(5000123),
	}); err != nil {
		t.Fatal(err)
	}
	if err := body.FromPutConfigSettingsJSONBody0(PutConfigSettingsJSONBody0{Limits: &firstLimits}); err != nil {
		t.Fatal(err)
	}
	var nullLimits PutConfigSettingsJSONBody_0_Limits
	if err := nullLimits.FromPutConfigSettingsJSONBody0Limits0(PutConfigSettingsJSONBody0Limits0{
		"request_body_max_bytes": nil,
	}); err != nil {
		t.Fatal(err)
	}
	if err := body.MergePutConfigSettingsJSONBody0(PutConfigSettingsJSONBody0{Limits: &nullLimits}); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"request_body_max_bytes":5000123`) {
		t.Fatalf("null root-settings merge erased pending edit: %s", raw)
	}
}

func TestUsageDecodersRequireNonNullCompanionFields(t *testing.T) {
	for _, bad := range []string{
		`{"count":1}`,
		`{"count":1,"cost":null}`,
	} {
		seeded := ClassUsage{Cost: 99, Count: "7"}
		u := seeded
		if err := json.Unmarshal([]byte(bad), &u); err == nil {
			t.Fatalf("ClassUsage accepted malformed %s: %#v", bad, u)
		}
		if u != seeded {
			t.Fatalf("failed ClassUsage decode of %s mutated the receiver: %#v", bad, u)
		}
	}
	for _, bad := range []string{
		`{"count":1}`,
		`{"count":1,"unit":null}`,
	} {
		seeded := UnitCountView{Unit: "tokens", Count: "7"}
		u := seeded
		if err := json.Unmarshal([]byte(bad), &u); err == nil {
			t.Fatalf("UnitCountView accepted malformed %s: %#v", bad, u)
		}
		if u != seeded {
			t.Fatalf("failed UnitCountView decode of %s mutated the receiver: %#v", bad, u)
		}
	}
}

func TestTopLevelNullJSONResponseRejected(t *testing.T) {
	rsp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader("null")),
	}
	parsed, err := ParseGetInfoResponse(rsp)
	if err == nil || parsed != nil {
		t.Fatalf("ParseGetInfoResponse(null) = (%#v, %v); want error", parsed, err)
	}
	var parseErr *ResponseParseError
	if !errors.As(err, &parseErr) {
		t.Fatalf("expected *ResponseParseError, got %T: %v", err, err)
	}
}

func TestOnlyInstanceEditMergeEnforcesMaxProperties(t *testing.T) {
	base := make(map[string]any, maxInstanceEditSetProperties)
	for i := range maxInstanceEditSetProperties {
		base[fmt.Sprintf("k%03d", i)] = i
	}
	overflow := map[string]any{"overflow": 1}

	var hook PatchHooksNameSettingsJSONBody
	var hookEdit PatchHooksNameSettingsJSONBody1
	hookEdit.Edit.Set = &base
	if err := hook.MergePatchHooksNameSettingsJSONBody1(hookEdit); err != nil {
		t.Fatal(err)
	}
	hookEdit.Edit.Set = &overflow
	if err := hook.MergePatchHooksNameSettingsJSONBody1(hookEdit); err != nil {
		t.Fatalf("hook settings edit inherited the instance edit limit: %v", err)
	}
	merged, err := hook.AsPatchHooksNameSettingsJSONBody1()
	if err != nil || merged.Edit.Set == nil || len(*merged.Edit.Set) != maxInstanceEditSetProperties+1 {
		t.Fatalf("hook settings edit lost properties: %v", err)
	}

	var body PutConfigSettingsJSONBody
	var instance PutConfigSettingsJSONBody2
	instance.InstanceEdit.Kind, instance.InstanceEdit.Id, instance.InstanceEdit.TargetRevision = "plane", "routing", "7"
	instance.InstanceEdit.Edit.Set = &base
	if err := body.MergePutConfigSettingsJSONBody2(instance); err != nil {
		t.Fatalf("instance edit rejected the maximum number of properties: %v", err)
	}
	before := string(body.union)
	instance.InstanceEdit.Edit.Set = &overflow
	if err := body.MergePutConfigSettingsJSONBody2(instance); err == nil || !strings.Contains(err.Error(), "maximum of 256") {
		t.Fatalf("instance edit overflow error = %v", err)
	}
	if string(body.union) != before {
		t.Fatal("failed instance edit merge changed the union")
	}
}

type panicOnReadCloser struct {
	closed bool
}

func (p *panicOnReadCloser) Read([]byte) (int, error) {
	panic("bodyless response must not read body or preallocate from ContentLength")
}

func (p *panicOnReadCloser) Close() error {
	p.closed = true
	return nil
}

func TestBodylessResponseSkipsReadAndPreallocation(t *testing.T) {
	body := &panicOnReadCloser{}
	rsp := &http.Response{
		StatusCode:    http.StatusNotModified,
		ContentLength: 8 << 20,
		Header:        http.Header{"Content-Type": {"application/json"}},
		Body:          body,
	}
	got, _, isJSON, err := readResponseForParsing(rsp, nil)
	if err != nil || isJSON || len(got) != 0 || !body.closed {
		t.Fatalf("readResponseForParsing(304) = (%d bytes, isJSON=%t, err=%v, closed=%t)", len(got), isJSON, err, body.closed)
	}
}

type asyncOwningDoer struct {
	received *http.Request
}

func (d *asyncOwningDoer) ClosesRequestBody() bool { return true }

func (d *asyncOwningDoer) Do(req *http.Request) (*http.Response, error) {
	d.received = req
	return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
}

func TestStoreModuleSwitchReplacesPreviousSettings(t *testing.T) {
	var body PutConfigSettingsJSONBody
	var sqliteStore PutConfigSettingsJSONBody_0_Store
	if err := sqliteStore.FromPutConfigSettingsJSONBody0Store0(PutConfigSettingsJSONBody0Store0{
		"module":   "sqlite",
		"settings": map[string]any{"path": "/tmp/busbar.db", "busy_timeout_ms": 5000},
	}); err != nil {
		t.Fatal(err)
	}
	if err := body.FromPutConfigSettingsJSONBody0(PutConfigSettingsJSONBody0{Store: &sqliteStore}); err != nil {
		t.Fatal(err)
	}
	var pgStore PutConfigSettingsJSONBody_0_Store
	if err := pgStore.FromPutConfigSettingsJSONBody0Store0(PutConfigSettingsJSONBody0Store0{
		"module":   "postgres",
		"settings": map[string]any{"url": "postgres://db.example/busbar"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := body.MergePutConfigSettingsJSONBody0(PutConfigSettingsJSONBody0{Store: &pgStore}); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	storeMap := decoded["store"].(map[string]any)
	settings := storeMap["settings"].(map[string]any)
	if storeMap["module"] != "postgres" {
		t.Fatalf("store module = %v, want postgres", storeMap["module"])
	}
	if _, leaked := settings["path"]; leaked {
		t.Fatalf("old sqlite settings leaked into postgres store: %v", settings)
	}
	if _, leaked := settings["busy_timeout_ms"]; leaked {
		t.Fatalf("old sqlite settings leaked into postgres store: %v", settings)
	}
	if settings["url"] != "postgres://db.example/busbar" {
		t.Fatalf("postgres url missing: %v", settings)
	}

	// Direct store union merge also replaces on module switch and keeps same-module settings.
	if err := sqliteStore.MergePutConfigSettingsJSONBody0Store0(PutConfigSettingsJSONBody0Store0{
		"module":   "sqlite",
		"settings": map[string]any{"synchronous": "normal"},
	}); err != nil {
		t.Fatal(err)
	}
	sameRaw, _ := json.Marshal(sqliteStore)
	if !strings.Contains(string(sameRaw), `"busy_timeout_ms":5000`) || !strings.Contains(string(sameRaw), `"synchronous":"normal"`) {
		t.Fatalf("same-module store merge dropped settings: %s", sameRaw)
	}
	if err := sqliteStore.MergePutConfigSettingsJSONBody0Store0(PutConfigSettingsJSONBody0Store0{
		"module": "valkey",
	}); err != nil {
		t.Fatal(err)
	}
	switchedRaw, _ := json.Marshal(sqliteStore)
	if strings.Contains(string(switchedRaw), "busy_timeout_ms") || !strings.Contains(string(switchedRaw), `"module":"valkey"`) {
		t.Fatalf("direct store union module switch retained old settings: %s", switchedRaw)
	}
}

func TestUnionAccessorsIgnoreCaseCollidingExtensions(t *testing.T) {
	var view ConfigSettingsMutationView
	payload := `{"applied":true,"Applied":false,"config_version":1,"Config_Version":99,"settings":{}}`
	if err := json.Unmarshal([]byte(payload), &view); err != nil {
		t.Fatal(err)
	}
	settings, err := view.AsConfigSettingsView()
	if err != nil {
		t.Fatalf("AsConfigSettingsView failed: %v", err)
	}
	if !settings.Applied || settings.ConfigVersion != 1 {
		t.Fatalf("case-colliding extension overwrote fields: applied=%v version=%d", settings.Applied, settings.ConfigVersion)
	}

	var conflict PostKeysIdRotate409JSONResponseBody
	errPayload := `{"code":"BUSBAR-4091","Code":"WRONG","error":{"code":"conflict","Code":"evil","message":"m","Message":"bad"}}`
	if err := json.Unmarshal([]byte(errPayload), &conflict); err != nil {
		t.Fatal(err)
	}
	decodedErr, err := conflict.AsError()
	if err != nil {
		t.Fatalf("AsError failed: %v", err)
	}
	if decodedErr.Code != "BUSBAR-4091" || decodedErr.Error.Code != "conflict" || decodedErr.Error.Message != "m" {
		t.Fatalf("case-colliding extension overwrote Error fields: %+v", decodedErr)
	}
}

func TestError409UnionAllowsAdditiveFieldsAndMetricVariantsAcceptAdditiveFields(t *testing.T) {
	ordinaryWithAdditive := `{"code":"BUSBAR-4090","error":{"code":"conflict","message":"busy"},"operation":"key.rotate","effect":"rejected"}`
	var rsp PostKeysIdRotate409JSONResponseBody
	if err := json.Unmarshal([]byte(ordinaryWithAdditive), &rsp); err != nil {
		t.Fatal(err)
	}
	if _, err := rsp.AsError(); err != nil {
		t.Fatalf("AsError rejected Error with additive operation/effect: %v", err)
	}
	if _, err := rsp.AsMutationAppliedError(); err == nil {
		t.Fatal("AsMutationAppliedError accepted ordinary Error")
	}

	appliedWithCode := `{"code":"BUSBAR-4091","credential_recoverable":false,"effect":"applied","error":{"code":"mutation_applied","message":"cache failed"},"operation":"key.rotate","recovery":"rotate_with_new_action","resource":"key:k1"}`
	if err := json.Unmarshal([]byte(appliedWithCode), &rsp); err != nil {
		t.Fatal(err)
	}
	if _, err := rsp.AsMutationAppliedError(); err != nil {
		t.Fatalf("AsMutationAppliedError rejected applied payload with additive code: %v", err)
	}
	if _, err := rsp.AsError(); err == nil {
		t.Fatal("AsError accepted MutationAppliedError with additive code")
	}

	sampleWithAdditiveBuckets := `{"labels":{"a":"b"},"value":1,"buckets":[]}`
	var sample MetricFamily_Series_Item
	if err := json.Unmarshal([]byte(sampleWithAdditiveBuckets), &sample); err != nil {
		t.Fatal(err)
	}
	if got, err := sample.AsMetricSample(); err != nil || got.Value == nil || *got.Value != 1 {
		t.Fatalf("AsMetricSample rejected valid sample with additive buckets: %v", err)
	}
	if _, err := sample.AsMetricHistogram(); err == nil {
		t.Fatal("AsMetricHistogram accepted MetricSample with additive buckets")
	}

	histWithAdditiveStringValue := `{"labels":{},"buckets":[],"sum":1,"count":1,"value":"tag"}`
	var hist MetricFamily_Series_Item
	if err := json.Unmarshal([]byte(histWithAdditiveStringValue), &hist); err != nil {
		t.Fatal(err)
	}
	if _, err := hist.AsMetricHistogram(); err != nil {
		t.Fatalf("AsMetricHistogram rejected histogram with additive string value: %v", err)
	}
	if _, err := hist.AsMetricSample(); err == nil {
		t.Fatal("AsMetricSample accepted histogram with non-numeric value")
	}
}

func TestFromPutConfigSettingsJSONBody2EnforcesMaxProperties(t *testing.T) {
	overflow := make(map[string]any, maxInstanceEditSetProperties+1)
	for i := range maxInstanceEditSetProperties + 1 {
		overflow[fmt.Sprintf("k%03d", i)] = i
	}
	var inst PutConfigSettingsJSONBody2
	inst.InstanceEdit.Kind, inst.InstanceEdit.Id, inst.InstanceEdit.TargetRevision = "plane", "routing", "7"
	inst.InstanceEdit.Edit.Set = &overflow
	var body PutConfigSettingsJSONBody
	if err := body.FromPutConfigSettingsJSONBody2(inst); err == nil || !strings.Contains(err.Error(), "maximum of 256") {
		t.Fatalf("FromPutConfigSettingsJSONBody2 accepted 257 properties: %v", err)
	}
	if body.union != nil {
		t.Fatalf("rejected FromPutConfigSettingsJSONBody2 mutated union: %s", body.union)
	}
}

func TestNonOwningDoerClosesUnchangedRequestBodyOnce(t *testing.T) {
	for _, tc := range []struct {
		name       string
		withEditor bool
		closeInDo  bool
		doErr      error
	}{
		{name: "no editors, doer keeps open"},
		{name: "no editors, doer closes", closeInDo: true},
		{name: "no editors, doer errors", doErr: errors.New("boom")},
		{name: "header editor, doer keeps open", withEditor: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &countingBody{remaining: 4}
			doer := requestDoerFunc(func(req *http.Request) (*http.Response, error) {
				if body.closes != 0 {
					t.Fatal("body closed before Do finished")
				}
				data, err := io.ReadAll(req.Body)
				if err != nil || string(data) != "xxxx" {
					t.Fatalf("read body = (%q, %v), want xxxx", data, err)
				}
				if tc.closeInDo {
					_ = req.Body.Close()
				}
				if tc.doErr != nil {
					return nil, tc.doErr
				}
				return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
			})
			var opts []ClientOption
			opts = append(opts, WithHTTPClient(doer))
			if tc.withEditor {
				opts = append(opts, WithRequestEditorFn(func(_ context.Context, req *http.Request) error {
					req.Header.Set("X-Test", "1")
					return nil
				}))
			}
			client, err := NewClient("https://example.test", opts...)
			if err != nil {
				t.Fatal(err)
			}
			rsp, err := client.PostGroupsWithBody(t.Context(), nil, "text/plain", body)
			if err != tc.doErr {
				t.Fatalf("err = %v, want %v", err, tc.doErr)
			}
			if rsp != nil {
				_ = rsp.Body.Close()
			}
			if body.closes != 1 {
				t.Fatalf("body closed %d times, want 1", body.closes)
			}
		})
	}

	// Owning doers still retain async ownership of unchanged bodies.
	body := &countingBody{remaining: 3}
	owner := &asyncOwningDoer{}
	client, err := NewClient("https://example.test", WithHTTPClient(owner))
	if err != nil {
		t.Fatal(err)
	}
	rsp, err := client.PostGroupsWithBody(t.Context(), nil, "text/plain", body)
	if err != nil {
		t.Fatal(err)
	}
	_ = rsp.Body.Close()
	if body.closes != 0 {
		t.Fatalf("owning doer had body prematurely closed %d times", body.closes)
	}
	if err := owner.received.Body.Close(); err != nil || body.closes != 1 {
		t.Fatalf("owner close: err=%v closes=%d", err, body.closes)
	}
}
