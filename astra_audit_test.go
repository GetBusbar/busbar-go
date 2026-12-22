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

func TestTypedResponsesIgnoreCaseCollidingExtensions(t *testing.T) {
	// Ordinary typed response: ConfigSettingsView via GET /config/settings.
	configPayload := `{"applied":false,"Applied":true,"config_version":7,"Config_Version":99,"settings":{"Applied":true,"nested":{"Applied":1}},"configuration":{"Applied":"preserved"}}`
	configRsp, err := ParseGetConfigSettingsResponse(finalSchemaResponse(configPayload))
	if err != nil || configRsp.JSON200 == nil {
		t.Fatalf("ParseGetConfigSettingsResponse failed: (%+v, %v)", configRsp, err)
	}
	if configRsp.JSON200.Applied || configRsp.JSON200.ConfigVersion != 7 {
		t.Fatalf("case-colliding extension overwrote ConfigSettingsView fields: applied=%v version=%d",
			configRsp.JSON200.Applied, configRsp.JSON200.ConfigVersion)
	}
	settingsMap, ok := configRsp.JSON200.Settings.(map[string]any)
	if !ok || settingsMap["Applied"] != true {
		t.Fatalf("Settings map lost case-distinct key: %#v", configRsp.JSON200.Settings)
	}
	if configRsp.JSON200.Configuration == nil || (*configRsp.JSON200.Configuration)["Applied"] != "preserved" {
		t.Fatalf("Configuration map lost case-distinct key: %#v", configRsp.JSON200.Configuration)
	}

	// Only case-distinct extension present must not populate the declared field.
	onlyUpperRsp, err := ParseGetConfigSettingsResponse(finalSchemaResponse(`{"Applied":true,"Config_Version":42}`))
	if err != nil || onlyUpperRsp.JSON200 == nil {
		t.Fatalf("ParseGetConfigSettingsResponse(upper) failed: (%+v, %v)", onlyUpperRsp, err)
	}
	if onlyUpperRsp.JSON200.Applied || onlyUpperRsp.JSON200.ConfigVersion != 0 {
		t.Fatalf("case-distinct extension populated declared fields: %+v", onlyUpperRsp.JSON200)
	}

	// Nested structs inside RecordsPage must ignore case-colliding extensions while preserving arbitrary map keys.
	recordsPayload := `{"next_cursor":"c1","NEXT_CURSOR":"evil","complete":false,"Complete":true,"source":{"node_id":"node_1","Node_Id":"evil"},"items":[{"hash":"h1","Hash":"evil","attributes":{"Hash":"keep","hash":"also-keep"}}]}`
	recordsRsp, err := ParseGetRecordsResponse(finalSchemaResponse(recordsPayload))
	if err != nil || recordsRsp.JSON200 == nil {
		t.Fatalf("ParseGetRecordsResponse failed: (%+v, %v)", recordsRsp, err)
	}
	if recordsRsp.JSON200.NextCursor != "c1" || recordsRsp.JSON200.Complete || recordsRsp.JSON200.Source.NodeId != "node_1" {
		t.Fatalf("case-colliding extension overwrote RecordsPage fields: %+v", recordsRsp.JSON200)
	}
	if len(recordsRsp.JSON200.Items) != 1 || recordsRsp.JSON200.Items[0].Hash != "h1" {
		t.Fatalf("case-colliding extension overwrote UnitRecord fields: %+v", recordsRsp.JSON200.Items)
	}
	if got := recordsRsp.JSON200.Items[0].Attributes; got["Hash"] != "keep" || got["hash"] != "also-keep" {
		t.Fatalf("UnitRecord attributes map lost keys: %#v", got)
	}

	// Custom unmarshalers (e.g. KeyView) retain their own decoding behavior.
	keyRsp, err := ParseGetKeysIdResponse(finalSchemaResponse(`{"id":"k1","Id":["ext"],"allowed_pools":["p1"]}`))
	if err != nil || keyRsp.JSON200 == nil {
		t.Fatalf("ParseGetKeysIdResponse failed: (%+v, %v)", keyRsp, err)
	}
	if keyRsp.JSON200.Id != "k1" {
		t.Fatalf("KeyView.Id = %q, want k1", keyRsp.JSON200.Id)
	}
	if ext, found := keyRsp.JSON200.Get("Id"); !found || ext == nil || len(*ext) != 1 || (*ext)[0] != "ext" {
		t.Fatalf("KeyView custom unmarshaler lost case-distinct additional property: (%v, %v)", ext, found)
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

func TestTypedResponsesRejectTrailingNonJSONWhitespace(t *testing.T) {
	for _, payload := range []string{
		"{\"Applied\":true}\v",
		"{\"Applied\":true}\f",
		"{\"Applied\":true}\u00a0",
		"{\"applied\":true,\"Applied\":false}\v",
		"null\v",
	} {
		if _, err := ParseGetConfigSettingsResponse(finalSchemaResponse(payload)); err == nil {
			t.Errorf("ParseGetConfigSettingsResponse accepted malformed trailing whitespace %q", payload)
		}
	}
	if _, err := ParseGetRecordsResponse(finalSchemaResponse("{\"next_cursor\":\"c1\",\"Complete\":true}\v")); err == nil {
		t.Error("ParseGetRecordsResponse accepted malformed trailing vertical tab")
	}
}

func TestKeyModelsIgnoreNestedCaseCollidingExtensions(t *testing.T) {
	payload := `{
		"id":"k1",
		"Id":["ext"],
		"rotation":{"count":"1","Count":"99","generation":"2","Generation":"88"},
		"revocation":{"reason":"ok","Reason":"evil","at":10,"At":99},
		"admin":{"scope":"all","Scope":"none","verbs":["read"],"Verbs":["write"]},
		"credentials":[{"kind":"sig","Kind":"evil","public_id":"p1","Public_Id":"p2","slot":1,"Slot":9}]
	}`

	keyRsp, err := ParseGetKeysIdResponse(finalSchemaResponse(payload))
	if err != nil || keyRsp.JSON200 == nil {
		t.Fatalf("ParseGetKeysIdResponse failed: (%+v, %v)", keyRsp, err)
	}
	kv := keyRsp.JSON200
	if kv.Rotation.Count != "1" || kv.Rotation.Generation != "2" {
		t.Fatalf("KeyView.Rotation overwritten by case-colliding key: %+v", kv.Rotation)
	}
	if kv.Revocation == nil || kv.Revocation.Reason != "ok" || kv.Revocation.At != 10 {
		t.Fatalf("KeyView.Revocation overwritten by case-colliding key: %+v", kv.Revocation)
	}
	if kv.Admin == nil || kv.Admin.Scope != "all" || len(kv.Admin.Verbs) != 1 || kv.Admin.Verbs[0] != "read" {
		t.Fatalf("KeyView.Admin overwritten by case-colliding key: %+v", kv.Admin)
	}
	if len(kv.Credentials) != 1 || kv.Credentials[0].Kind != "sig" || kv.Credentials[0].PublicId != "p1" || kv.Credentials[0].Slot != 1 {
		t.Fatalf("KeyView.Credentials overwritten by case-colliding key: %+v", kv.Credentials)
	}
	if ext, found := kv.Get("Id"); !found || ext == nil || len(*ext) != 1 || (*ext)[0] != "ext" {
		t.Fatalf("KeyView lost top-level case-distinct extension: (%v, %v)", ext, found)
	}

	// Direct json.Unmarshal on CreatedKeyView, RotatedKeyView, and CreateKeyReq must behave identically.
	var created CreatedKeyView
	if err := json.Unmarshal([]byte(payload), &created); err != nil {
		t.Fatalf("CreatedKeyView unmarshal: %v", err)
	}
	if created.Rotation.Count != "1" || created.Rotation.Generation != "2" {
		t.Fatalf("CreatedKeyView.Rotation overwritten: %+v", created.Rotation)
	}
	var rotated RotatedKeyView
	if err := json.Unmarshal([]byte(payload), &rotated); err != nil {
		t.Fatalf("RotatedKeyView unmarshal: %v", err)
	}
	if rotated.Rotation.Count != "1" || rotated.Rotation.Generation != "2" {
		t.Fatalf("RotatedKeyView.Rotation overwritten: %+v", rotated.Rotation)
	}
	var createReq CreateKeyReq
	if err := json.Unmarshal([]byte(`{"name":"k","admin":{"scope":"all","Scope":"none"}}`), &createReq); err != nil {
		t.Fatalf("CreateKeyReq unmarshal: %v", err)
	}
	if createReq.Admin == nil || createReq.Admin.Scope != "all" {
		t.Fatalf("CreateKeyReq.Admin overwritten: %+v", createReq.Admin)
	}
}
