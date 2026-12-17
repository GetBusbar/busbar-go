package busbar

import (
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
