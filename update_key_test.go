package busbar

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func TestUpdateKeyGroupThreeStates(t *testing.T) {
	for _, input := range []string{`{}`, `{"group":null}`, `{"group":"team"}`} {
		var request UpdateKeyReq
		if err := json.Unmarshal([]byte(input), &request); err != nil {
			t.Fatal(err)
		}
		output, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		if string(output) != input {
			t.Errorf("round trip %s became %s", input, output)
		}
	}
}

func TestKeyGrantUnmarshalRoundTripAndMerge(t *testing.T) {
	for _, input := range []string{
		`{"allowed_pools":null}`,
		`{"allowed_pools":[]}`,
		`{"allowed_pools":["p"]}`,
	} {
		var request UpdateKeyReq
		if err := json.Unmarshal([]byte(input), &request); err != nil {
			t.Fatalf("unmarshal %s: %v", input, err)
		}
		output, err := json.Marshal(request)
		if err != nil {
			t.Fatalf("marshal %s: %v", input, err)
		}
		if string(output) != input {
			t.Errorf("round trip %s became %s", input, output)
		}
	}

	// Decoding a second grant into a receiver holding one must merge without mutating the original map.
	p1 := []string{"p1"}
	orig := map[string]*[]string{"allowed_pools": &p1}
	request := UpdateKeyReq{AdditionalProperties: orig}
	if err := json.Unmarshal([]byte(`{"allowed_tools":["t1"]}`), &request); err != nil {
		t.Fatalf("unmarshal second grant: %v", err)
	}
	if _, mutated := orig["allowed_tools"]; mutated {
		t.Fatal("unmarshal mutated original AdditionalProperties map")
	}
	output, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("marshal merged grants: %v", err)
	}
	if want := `{"allowed_pools":["p1"],"allowed_tools":["t1"]}`; string(output) != want {
		t.Errorf("merged grants = %s, want %s", output, want)
	}

	// CreateKeyReq also decodes allowed_* grants cleanly.
	var create CreateKeyReq
	if err := json.Unmarshal([]byte(`{"name":"k","allowed_pools":["p1"],"allowed_tools":["t1"]}`), &create); err != nil {
		t.Fatalf("CreateKeyReq unmarshal: %v", err)
	}
	createOut, err := json.Marshal(create)
	if err != nil {
		t.Fatalf("CreateKeyReq marshal: %v", err)
	}
	if !strings.Contains(string(createOut), `"allowed_pools":["p1"]`) || !strings.Contains(string(createOut), `"allowed_tools":["t1"]`) {
		t.Errorf("CreateKeyReq round trip lost grants: %s", createOut)
	}
}

func TestUpdateKeyExpiryThreeStates(t *testing.T) {
	const expiry uint64 = 1793836800
	for _, tt := range []struct {
		input  string
		output string
		null   bool
		value  *uint64
	}{
		{input: `{}`, output: `{"expires_at":null}`, null: true},
		{input: `{"expires_at":null}`, null: true},
		{input: `{"expires_at":1793836800}`, value: new(expiry)},
	} {
		t.Run(tt.input, func(t *testing.T) {
			request := UpdateKeyReq{ExpiresAtNull: true}
			if tt.input == `{"expires_at":null}` {
				request = UpdateKeyReq{ExpiresAt: new(uint64)}
			}
			if err := json.Unmarshal([]byte(tt.input), &request); err != nil {
				t.Fatal(err)
			}
			if request.ExpiresAtNull != tt.null || (request.ExpiresAt == nil) != (tt.value == nil) {
				t.Fatalf("unexpected expiry state: %+v", request)
			}
			if tt.value != nil && *request.ExpiresAt != *tt.value {
				t.Errorf("expires_at = %d, want %d", *request.ExpiresAt, *tt.value)
			}
			output, err := json.Marshal(request)
			if err != nil {
				t.Fatal(err)
			}
			want := tt.output
			if want == "" {
				want = tt.input
			}
			if string(output) != want {
				t.Errorf("round trip produced %s, want %s", output, want)
			}
		})
	}
	if _, err := json.Marshal(UpdateKeyReq{ExpiresAt: new(expiry), ExpiresAtNull: true}); err == nil {
		t.Fatal("contradictory expiry settings accepted")
	}
}

func TestUpdateKeyUnmarshalPreservesAbsentFields(t *testing.T) {
	enabled := true
	const timestamp uint64 = 1793836800
	expiry := timestamp
	request := UpdateKeyReq{Enabled: &enabled, GroupNull: true, ExpiresAt: &expiry}
	if err := json.Unmarshal([]byte(`{}`), &request); err != nil {
		t.Fatal(err)
	}
	if request.Enabled != &enabled || !request.GroupNull || request.ExpiresAt != &expiry || expiry != timestamp || request.ExpiresAtNull {
		t.Fatal("absent fields changed existing values")
	}
	if err := json.Unmarshal([]byte(`{"group":"new"}`), &request); err != nil {
		t.Fatal(err)
	}
	if request.GroupNull || request.Group == nil || *request.Group != "new" {
		t.Fatal("string did not replace explicit null")
	}
}

func TestUpdateKeyUnmarshalKeepsValuesOnError(t *testing.T) {
	for _, input := range []string{
		`{"enabled":false,"group":1}`,
		`{"enabled":false,"expirse_at":1793836800}`,
		`{"group":"new","enabled":"off"}`,
		`{"group":"new","enabled":null}`,
	} {
		enabled := true
		group := "original"
		request := UpdateKeyReq{Enabled: &enabled, Group: &group}
		if err := json.Unmarshal([]byte(input), &request); err == nil {
			t.Fatalf("accepted invalid key update %s", input)
		}
		if request.Enabled != &enabled || !enabled || request.Group != &group || group != "original" || request.GroupNull {
			t.Fatalf("invalid key update %s changed existing values", input)
		}
	}
}

func TestUpdateKeyUnmarshalUpdatesExistingPointers(t *testing.T) {
	enabled := true
	group := "original"
	request := UpdateKeyReq{Enabled: &enabled, Group: &group}
	if err := json.Unmarshal([]byte(`{"enabled":false,"group":"new"}`), &request); err != nil {
		t.Fatal(err)
	}
	if request.Enabled != &enabled || enabled || request.Group != &group || group != "new" || request.GroupNull {
		t.Fatal("key update did not update existing values in place")
	}
}

func TestUpdateKeyClearGroupAndExpiryRequest(t *testing.T) {
	enabled := false
	request, err := NewPatchKeysIdRequest("https://example.test/", "key", nil, UpdateKeyReq{Enabled: &enabled, GroupNull: true, ExpiresAtNull: true})
	if err != nil {
		t.Fatal(err)
	}
	defer request.Body.Close()
	body, err := io.ReadAll(request.Body)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]interface{}
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	group, groupPresent := fields["group"]
	expiry, expiryPresent := fields["expires_at"]
	if !groupPresent || group != nil || !expiryPresent || expiry != nil || fields["enabled"] != false {
		t.Fatalf("unexpected patch: %s", body)
	}
	name := "team"
	if _, err := json.Marshal(UpdateKeyReq{Group: &name, GroupNull: true}); err == nil {
		t.Fatal("contradictory group settings accepted")
	}
}

func TestKeyWriteBuildersPreserveDiscoveredGrants(t *testing.T) {
	const server = "https://example.test"
	mint := CreateKeyReq{Name: "service"}
	mint.Set("allowed_member", &[]string{"example"})
	update := UpdateKeyReq{GroupNull: true}
	update.Set("allowed_member", &[]string{})
	update.Set("allowed_agent", nil)
	mintRequest, err := NewPostKeysRequest(server, nil, mint)
	if err != nil {
		t.Fatal(err)
	}
	defer mintRequest.Body.Close()
	updateRequest, err := NewPatchKeysIdRequest(server, "key", nil, update)
	if err != nil {
		t.Fatal(err)
	}
	defer updateRequest.Body.Close()

	for _, tc := range []struct {
		body io.Reader
		want map[string]string
	}{
		{mintRequest.Body, map[string]string{"name": `"service"`, "allowed_member": `["example"]`}},
		{updateRequest.Body, map[string]string{"group": "null", "allowed_member": "[]", "allowed_agent": "null"}},
	} {
		var fields map[string]json.RawMessage
		if err := json.NewDecoder(tc.body).Decode(&fields); err != nil {
			t.Fatal(err)
		}
		for name, want := range tc.want {
			if string(fields[name]) != want {
				t.Errorf("%s encoded as %s, want %s", name, fields[name], want)
			}
		}
	}

	mint.Set("admin", nil)
	update.Set("group", nil)
	for _, request := range []any{mint, update} {
		if _, err := json.Marshal(request); err == nil {
			t.Errorf("%T allowed a grant to overwrite a declared field", request)
		}
	}

	// Undeclared non-matching grant names must fail the pattern check on both CreateKeyReq and UpdateKeyReq.
	for _, badName := range []string{"allow_pools", "allowed-pools", "allowed_"} {
		var badMint CreateKeyReq
		badMint.Name = "service"
		badMint.Set(badName, &[]string{"p"})
		if _, err := json.Marshal(badMint); err == nil || !strings.Contains(err.Error(), "invalid key grant field") {
			t.Errorf("CreateKeyReq.MarshalJSON(%q) = %v, want invalid key grant field error", badName, err)
		}
		var badUpdate UpdateKeyReq
		badUpdate.Set(badName, &[]string{"p"})
		if _, err := json.Marshal(badUpdate); err == nil || !strings.Contains(err.Error(), "invalid key grant field") {
			t.Errorf("UpdateKeyReq.MarshalJSON(%q) = %v, want invalid key grant field error", badName, err)
		}
	}
}

func TestUpdateKeyUnmarshalAcceptsCallerCredential(t *testing.T) {
	var request UpdateKeyReq
	if err := json.Unmarshal([]byte(`{"allow_caller_credential":["upstream"]}`), &request); err != nil {
		t.Fatal(err)
	}
	if request.AllowCallerCredential == nil || len(*request.AllowCallerCredential) != 1 || (*request.AllowCallerCredential)[0] != "upstream" {
		t.Fatalf("unexpected caller credential: %+v", request.AllowCallerCredential)
	}
}

func TestUpdateKeyUnmarshalRejectsNullCallerCredentialOnReuse(t *testing.T) {
	credentials := []string{"*"}
	enabled := true
	request := UpdateKeyReq{AllowCallerCredential: &credentials, Enabled: &enabled}
	input := `{"enabled":false,"allow_caller_credential":[null]}`
	if err := json.Unmarshal([]byte(input), &request); err == nil {
		t.Fatal("accepted null caller credential")
	}
	if request.AllowCallerCredential != &credentials || len(credentials) != 1 || credentials[0] != "*" {
		t.Fatal("invalid key update changed existing credentials")
	}
	if request.Enabled != &enabled || !enabled {
		t.Fatal("invalid key update changed enabled")
	}
}

func TestUpdateKeyUnmarshalRejectsNullLabelValue(t *testing.T) {
	origLabels := map[string]string{"tier": "pro"}
	enabled := true
	request := UpdateKeyReq{Labels: &origLabels, Enabled: &enabled}

	if err := json.Unmarshal([]byte(`{"enabled":false,"labels":{"tier":null}}`), &request); err == nil {
		t.Fatal("accepted null label value")
	}
	if request.Labels != &origLabels || origLabels["tier"] != "pro" || len(origLabels) != 1 {
		t.Fatalf("failed decode mutated existing labels: %v", request.Labels)
	}
	if request.Enabled != &enabled || !enabled {
		t.Fatal("failed decode mutated enabled")
	}

	// Explicitly null labels map and empty labels map remain valid.
	var emptyReq UpdateKeyReq
	if err := json.Unmarshal([]byte(`{"labels":{}}`), &emptyReq); err != nil {
		t.Fatalf("empty labels map rejected: %v", err)
	}
	if emptyReq.Labels == nil || len(*emptyReq.Labels) != 0 {
		t.Fatalf("empty labels = %v, want non-nil empty map", emptyReq.Labels)
	}
	if err := json.Unmarshal([]byte(`{"labels":null}`), &emptyReq); err != nil {
		t.Fatalf("null labels map rejected: %v", err)
	}
	if emptyReq.Labels != nil {
		t.Fatalf("null labels = %v, want nil", emptyReq.Labels)
	}
}

func TestUpdateKeyUnmarshalRejectsNullDynamicGrantElements(t *testing.T) {
	p1 := []string{"p1"}
	enabled := true
	request := UpdateKeyReq{
		Enabled:              &enabled,
		AdditionalProperties: map[string]*[]string{"allowed_models": &p1},
	}

	for _, input := range []string{
		`{"enabled":false,"allowed_models":[null]}`,
		`{"enabled":false,"allowed_models":["gpt-4",null]}`,
	} {
		if err := json.Unmarshal([]byte(input), &request); err == nil {
			t.Fatalf("accepted invalid dynamic grant %s", input)
		}
		if request.Enabled != &enabled || !enabled {
			t.Fatalf("failed decode of %s mutated enabled", input)
		}
		got := request.AdditionalProperties["allowed_models"]
		if got != &p1 || len(*got) != 1 || (*got)[0] != "p1" {
			t.Fatalf("failed decode of %s mutated existing grants: %v", input, request.AdditionalProperties)
		}
	}
}

func TestKeyModelsRejectNullStringListElementsAndPreserveNullVsEmpty(t *testing.T) {
	cases := []struct {
		name      string
		unmarshal func([]byte) error
	}{
		{"CreateKeyReq", func(b []byte) error { var v CreateKeyReq; return json.Unmarshal(b, &v) }},
		{"CreatedKeyView", func(b []byte) error { var v CreatedKeyView; return json.Unmarshal(b, &v) }},
		{"KeyView", func(b []byte) error { var v KeyView; return json.Unmarshal(b, &v) }},
		{"RotatedKeyView", func(b []byte) error { var v RotatedKeyView; return json.Unmarshal(b, &v) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, bad := range []string{
				`{"allow_caller_credential":[null]}`,
				`{"allow_caller_credential":["upstream",null]}`,
				`{"allowed_pools":[null]}`,
				`{"allowed_pools":["p1",null]}`,
			} {
				if err := tc.unmarshal([]byte(bad)); err == nil {
					t.Errorf("%s accepted %s", tc.name, bad)
				}
			}
		})
	}

	// Verify null vs empty list distinction is preserved on CreateKeyReq and views.
	for _, input := range []string{
		`{"allow_caller_credential":null,"allowed_pools":null,"allowed_tools":[],"name":"k"}`,
		`{"allow_caller_credential":[],"allowed_pools":[],"allowed_tools":null,"name":"k"}`,
	} {
		var create CreateKeyReq
		if err := json.Unmarshal([]byte(input), &create); err != nil {
			t.Fatalf("CreateKeyReq unmarshal %s: %v", input, err)
		}
		wantAllowNil := strings.Contains(input, `"allow_caller_credential":null`)
		if (create.AllowCallerCredential == nil) != wantAllowNil {
			t.Fatalf("CreateKeyReq %s: AllowCallerCredential=%v, wantNil=%v", input, create.AllowCallerCredential, wantAllowNil)
		}
		if !wantAllowNil && len(*create.AllowCallerCredential) != 0 {
			t.Fatalf("CreateKeyReq %s: AllowCallerCredential=%v, want empty slice", input, *create.AllowCallerCredential)
		}
		pools, hasPools := create.Get("allowed_pools")
		tools, hasTools := create.Get("allowed_tools")
		if !hasPools || !hasTools {
			t.Fatalf("CreateKeyReq %s missing grants: %#v", input, create.AdditionalProperties)
		}
		if wantAllowNil && (pools != nil || tools == nil || len(*tools) != 0) {
			t.Fatalf("CreateKeyReq %s: pools=%v tools=%v", input, pools, tools)
		}
		if !wantAllowNil && (pools == nil || len(*pools) != 0 || tools != nil) {
			t.Fatalf("CreateKeyReq %s: pools=%v tools=%v", input, pools, tools)
		}
	}

	var keyView KeyView
	if err := json.Unmarshal([]byte(`{"allow_caller_credential":[],"allowed_pools":null,"allowed_tools":[]}`), &keyView); err != nil {
		t.Fatalf("KeyView unmarshal: %v", err)
	}
	if keyView.AllowCallerCredential == nil || len(*keyView.AllowCallerCredential) != 0 {
		t.Fatalf("KeyView AllowCallerCredential = %v, want non-nil empty slice", keyView.AllowCallerCredential)
	}
	if pools, ok := keyView.Get("allowed_pools"); !ok || pools != nil {
		t.Fatalf("KeyView allowed_pools = (%v, %v), want (nil, true)", pools, ok)
	}
	if tools, ok := keyView.Get("allowed_tools"); !ok || tools == nil || len(*tools) != 0 {
		t.Fatalf("KeyView allowed_tools = (%v, %v), want (&[], true)", tools, ok)
	}
}

func TestKeyModelsRejectNullIssueAndLabelEntries(t *testing.T) {
	// CreateKeyReq rejects null elements in issue and null values in labels.
	for _, bad := range []string{
		`{"name":"k","issue":[null]}`,
		`{"name":"k","issue":["oidc",null]}`,
		`{"name":"k","labels":{"tier":null}}`,
		`{"name":"k","labels":{"a":"1","b":null}}`,
	} {
		var req CreateKeyReq
		if err := json.Unmarshal([]byte(bad), &req); err == nil {
			t.Errorf("CreateKeyReq accepted %s", bad)
		}
	}

	// Valid empty and null issue/labels remain distinct on CreateKeyReq.
	var createEmpty CreateKeyReq
	if err := json.Unmarshal([]byte(`{"name":"k","issue":[],"labels":{}}`), &createEmpty); err != nil {
		t.Fatalf("CreateKeyReq empty issue/labels: %v", err)
	}
	if createEmpty.Issue == nil || len(*createEmpty.Issue) != 0 {
		t.Fatalf("CreateKeyReq.Issue = %v, want non-nil empty slice", createEmpty.Issue)
	}
	if createEmpty.Labels == nil || len(*createEmpty.Labels) != 0 {
		t.Fatalf("CreateKeyReq.Labels = %v, want non-nil empty map", createEmpty.Labels)
	}
	var createNull CreateKeyReq
	if err := json.Unmarshal([]byte(`{"name":"k","issue":null,"labels":null}`), &createNull); err != nil {
		t.Fatalf("CreateKeyReq null issue/labels: %v", err)
	}
	if createNull.Issue != nil || createNull.Labels != nil {
		t.Fatalf("CreateKeyReq null issue/labels: issue=%v labels=%v", createNull.Issue, createNull.Labels)
	}

	// All three key views reject null label values and preserve empty vs null maps.
	viewCases := []struct {
		name      string
		unmarshal func([]byte) (map[string]string, error)
	}{
		{"CreatedKeyView", func(b []byte) (map[string]string, error) {
			var v CreatedKeyView
			err := json.Unmarshal(b, &v)
			return v.Labels, err
		}},
		{"KeyView", func(b []byte) (map[string]string, error) {
			var v KeyView
			err := json.Unmarshal(b, &v)
			return v.Labels, err
		}},
		{"RotatedKeyView", func(b []byte) (map[string]string, error) {
			var v RotatedKeyView
			err := json.Unmarshal(b, &v)
			return v.Labels, err
		}},
	}
	for _, tc := range viewCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.unmarshal([]byte(`{"labels":{"tier":null}}`)); err == nil {
				t.Errorf("%s accepted null label value", tc.name)
			}
			got, err := tc.unmarshal([]byte(`{"labels":{"tier":"pro"}}`))
			if err != nil || got["tier"] != "pro" {
				t.Fatalf("%s valid labels = (%v, %v)", tc.name, got, err)
			}
			empty, err := tc.unmarshal([]byte(`{"labels":{}}`))
			if err != nil || empty == nil || len(empty) != 0 {
				t.Fatalf("%s empty labels = (%v, %v)", tc.name, empty, err)
			}
			nilMap, err := tc.unmarshal([]byte(`{"labels":null}`))
			if err != nil || nilMap != nil {
				t.Fatalf("%s null labels = (%v, %v)", tc.name, nilMap, err)
			}
		})
	}
}

func TestKeyModelsRejectNullAdminVerbsAndCredentialElements(t *testing.T) {
	// All four key models reject null verbs inside admin grants, including
	// duplicate verbs keys where an earlier key carries a null element.
	for _, tc := range []struct {
		name      string
		unmarshal func([]byte) error
	}{
		{"CreateKeyReq", func(b []byte) error { var v CreateKeyReq; return json.Unmarshal(b, &v) }},
		{"CreatedKeyView", func(b []byte) error { var v CreatedKeyView; return json.Unmarshal(b, &v) }},
		{"KeyView", func(b []byte) error { var v KeyView; return json.Unmarshal(b, &v) }},
		{"RotatedKeyView", func(b []byte) error { var v RotatedKeyView; return json.Unmarshal(b, &v) }},
	} {
		t.Run(tc.name+"/admin", func(t *testing.T) {
			for _, bad := range []string{
				`{"admin":{"scope":"full","verbs":[null]}}`,
				`{"admin":{"scope":"full","verbs":["read",null]}}`,
				`{"admin":{"scope":"full","verbs":[null],"verbs":["read"]}}`,
			} {
				if err := tc.unmarshal([]byte(bad)); err == nil {
					t.Errorf("%s accepted %s", tc.name, bad)
				}
			}
			for _, good := range []string{
				`{"admin":null}`,
				`{"admin":{"scope":"full","verbs":[]}}`,
				`{"admin":{"scope":"full","verbs":null}}`,
				`{"admin":{"scope":"full","verbs":["keys:read"]}}`,
			} {
				if err := tc.unmarshal([]byte(good)); err != nil {
					t.Errorf("%s rejected valid %s: %v", tc.name, good, err)
				}
			}
		})
	}

	// Direct AdminReq and KeyAdminView unmarshaling also reject null verbs.
	var adminReq AdminReq
	if err := json.Unmarshal([]byte(`{"scope":"full","verbs":[null]}`), &adminReq); err == nil {
		t.Error("AdminReq accepted null verb element")
	}
	var adminView KeyAdminView
	if err := json.Unmarshal([]byte(`{"scope":"full","verbs":[null],"verbs_all":false}`), &adminView); err == nil {
		t.Error("KeyAdminView accepted null verb element")
	}

	// All three key views reject null elements in credentials.
	for _, tc := range []struct {
		name      string
		unmarshal func([]byte) ([]KeyCredentialView, error)
	}{
		{"CreatedKeyView", func(b []byte) ([]KeyCredentialView, error) {
			var v CreatedKeyView
			err := json.Unmarshal(b, &v)
			return v.Credentials, err
		}},
		{"KeyView", func(b []byte) ([]KeyCredentialView, error) {
			var v KeyView
			err := json.Unmarshal(b, &v)
			return v.Credentials, err
		}},
		{"RotatedKeyView", func(b []byte) ([]KeyCredentialView, error) {
			var v RotatedKeyView
			err := json.Unmarshal(b, &v)
			return v.Credentials, err
		}},
	} {
		t.Run(tc.name+"/credentials", func(t *testing.T) {
			for _, bad := range []string{
				`{"credentials":[null]}`,
				`{"credentials":[{"kind":"sig","public_id":"p1","slot":1,"created_at":1},null]}`,
			} {
				if _, err := tc.unmarshal([]byte(bad)); err == nil {
					t.Errorf("%s accepted %s", tc.name, bad)
				}
			}
			empty, err := tc.unmarshal([]byte(`{"credentials":[]}`))
			if err != nil || empty == nil || len(empty) != 0 {
				t.Fatalf("%s empty credentials = (%v, %v)", tc.name, empty, err)
			}
			nilCreds, err := tc.unmarshal([]byte(`{"credentials":null}`))
			if err != nil || nilCreds != nil {
				t.Fatalf("%s null credentials = (%v, %v)", tc.name, nilCreds, err)
			}
		})
	}

	// CreatedKeyView rejects null elements in issued while preserving [] vs null.
	for _, bad := range []string{
		`{"issued":[null]}`,
		`{"issued":[{"kind":"sig","public_id":"p1","secret":"s1"},null]}`,
	} {
		var v CreatedKeyView
		if err := json.Unmarshal([]byte(bad), &v); err == nil {
			t.Errorf("CreatedKeyView accepted %s", bad)
		}
	}
	var createdEmpty CreatedKeyView
	if err := json.Unmarshal([]byte(`{"issued":[]}`), &createdEmpty); err != nil {
		t.Fatalf("CreatedKeyView empty issued: %v", err)
	}
	if createdEmpty.Issued == nil || len(*createdEmpty.Issued) != 0 {
		t.Fatalf("CreatedKeyView empty issued = %v, want non-nil empty slice", createdEmpty.Issued)
	}
	var createdNull CreatedKeyView
	if err := json.Unmarshal([]byte(`{"issued":null}`), &createdNull); err != nil {
		t.Fatalf("CreatedKeyView null issued: %v", err)
	}
	if createdNull.Issued != nil {
		t.Fatalf("CreatedKeyView null issued = %v, want nil", createdNull.Issued)
	}
	var createdCase CreatedKeyView
	if err := json.Unmarshal([]byte(`{"issued":[{"kind":"sig","Kind":"evil","public_id":"p1","Public_Id":"p2","secret":"s1","Secret":"evil"}]}`), &createdCase); err != nil {
		t.Fatalf("CreatedKeyView issued case-colliding extension: %v", err)
	}
	if createdCase.Issued == nil || len(*createdCase.Issued) != 1 || (*createdCase.Issued)[0].Kind != "sig" || (*createdCase.Issued)[0].PublicId != "p1" || (*createdCase.Issued)[0].Secret != "s1" {
		t.Fatalf("CreatedKeyView issued overwritten by case-colliding key: %+v", createdCase.Issued)
	}
}

func TestUpdateKeyUnmarshalAbsentLabelsPreservesMapAlias(t *testing.T) {
	alias := map[string]string{"tier": "pro"}
	labels := alias
	req := UpdateKeyReq{Labels: &labels}
	if err := json.Unmarshal([]byte(`{}`), &req); err != nil {
		t.Fatalf("unmarshal {}: %v", err)
	}
	if req.Labels != &labels {
		t.Fatalf("absent labels replaced pointer")
	}
	alias["env"] = "prod"
	if (*req.Labels)["env"] != "prod" {
		t.Fatalf("absent labels broke map alias: %v", *req.Labels)
	}
}

func TestAdminUnmarshalPreservesOmittedFieldsOnReuseAndError(t *testing.T) {
	origVerbs := []string{"keys:read"}
	adminReq := AdminReq{Scope: "read-only", Verbs: &origVerbs}

	if err := json.Unmarshal([]byte(`{"scope":"full"}`), &adminReq); err != nil {
		t.Fatalf("AdminReq partial unmarshal: %v", err)
	}
	if adminReq.Scope != "full" || adminReq.Verbs != &origVerbs || len(*adminReq.Verbs) != 1 || (*adminReq.Verbs)[0] != "keys:read" {
		t.Fatalf("AdminReq partial unmarshal dropped omitted verbs: %+v", adminReq)
	}

	if err := json.Unmarshal([]byte(`{"scope":"read-only","verbs":[null]}`), &adminReq); err == nil {
		t.Fatal("AdminReq accepted null verb element on reuse")
	}
	if adminReq.Scope != "full" || adminReq.Verbs != &origVerbs || len(origVerbs) != 1 || origVerbs[0] != "keys:read" {
		t.Fatalf("AdminReq failed unmarshal mutated receiver: %+v", adminReq)
	}

	if err := json.Unmarshal([]byte(`{"verbs":null}`), &adminReq); err != nil {
		t.Fatalf("AdminReq null verbs unmarshal: %v", err)
	}
	if adminReq.Scope != "full" || adminReq.Verbs != nil {
		t.Fatalf("AdminReq explicit null verbs did not preserve scope or clear verbs: %+v", adminReq)
	}

	adminView := KeyAdminView{Scope: "read-only", Verbs: []string{"keys:read"}, VerbsAll: false}
	if err := json.Unmarshal([]byte(`{"scope":"full"}`), &adminView); err != nil {
		t.Fatalf("KeyAdminView partial unmarshal: %v", err)
	}
	if adminView.Scope != "full" || len(adminView.Verbs) != 1 || adminView.Verbs[0] != "keys:read" || adminView.VerbsAll {
		t.Fatalf("KeyAdminView partial unmarshal dropped omitted fields: %+v", adminView)
	}

	if err := json.Unmarshal([]byte(`{"scope":"read-only","verbs":[null],"verbs_all":true}`), &adminView); err == nil {
		t.Fatal("KeyAdminView accepted null verb element on reuse")
	}
	if adminView.Scope != "full" || len(adminView.Verbs) != 1 || adminView.Verbs[0] != "keys:read" || adminView.VerbsAll {
		t.Fatalf("KeyAdminView failed unmarshal mutated receiver: %+v", adminView)
	}

	if err := json.Unmarshal([]byte(`{"verbs":null}`), &adminView); err != nil {
		t.Fatalf("KeyAdminView null verbs unmarshal: %v", err)
	}
	if adminView.Scope != "full" || adminView.Verbs != nil || adminView.VerbsAll {
		t.Fatalf("KeyAdminView explicit null verbs did not preserve omitted fields or clear verbs: %+v", adminView)
	}
}

func TestUpdateKeyUnmarshalRejectsInvalidEarlierDuplicateKeys(t *testing.T) {
	badPayloads := []string{
		`{"allow_caller_credential":[42],"allow_caller_credential":[]}`,
		`{"allow_caller_credential":[null],"allow_caller_credential":[]}`,
		`{"labels":{"a":42},"labels":{}}`,
		`{"labels":{"a":null},"labels":{}}`,
		`{"labels":42,"labels":{}}`,
		`{"labels":{"a":null,"a":"ok"}}`,
		`{"allowed_pools":[42],"allowed_pools":[]}`,
		`{"allowed_pools":[null],"allowed_pools":[]}`,
		`{"enabled":"bad","enabled":true}`,
		`{"group":1,"group":"team"}`,
		`{"expires_at":"bad","expires_at":123}`,
		`{"Allow_Caller_Credential":[]}`,
		`{"Labels":{}}`,
		`{"Enabled":true}`,
	}
	for _, input := range badPayloads {
		enabled := true
		group := "orig"
		creds := []string{"*"}
		labels := map[string]string{"tier": "pro"}
		pools := []string{"p1"}
		req := UpdateKeyReq{
			Enabled:               &enabled,
			Group:                 &group,
			AllowCallerCredential: &creds,
			Labels:                &labels,
			AdditionalProperties:  map[string]*[]string{"allowed_pools": &pools},
		}
		if err := json.Unmarshal([]byte(input), &req); err == nil {
			t.Errorf("UpdateKeyReq accepted invalid duplicate/case payload %s", input)
		}
		if req.Enabled != &enabled || !enabled || req.Group != &group || group != "orig" || req.GroupNull {
			t.Fatalf("failed decode of %s mutated scalar fields: %+v", input, req)
		}
		if req.AllowCallerCredential != &creds || len(creds) != 1 || creds[0] != "*" {
			t.Fatalf("failed decode of %s mutated credentials: %+v", input, req.AllowCallerCredential)
		}
		if req.Labels != &labels || len(labels) != 1 || labels["tier"] != "pro" {
			t.Fatalf("failed decode of %s mutated labels: %+v", input, req.Labels)
		}
		if got := req.AdditionalProperties["allowed_pools"]; got != &pools || len(*got) != 1 || (*got)[0] != "p1" {
			t.Fatalf("failed decode of %s mutated grants: %+v", input, req.AdditionalProperties)
		}
	}

	// Valid duplicate keys still evaluate in order.
	var req UpdateKeyReq
	if err := json.Unmarshal([]byte(`{"group":null,"group":"team","allow_caller_credential":["a"],"allow_caller_credential":[]}`), &req); err != nil {
		t.Fatalf("valid duplicate keys rejected: %v", err)
	}
	if req.GroupNull || req.Group == nil || *req.Group != "team" {
		t.Fatalf("duplicate group state = (%v, %v), want (&\"team\", false)", req.Group, req.GroupNull)
	}
	if req.AllowCallerCredential == nil || len(*req.AllowCallerCredential) != 0 {
		t.Fatalf("duplicate credentials = %v, want non-nil empty slice", req.AllowCallerCredential)
	}
	if err := json.Unmarshal([]byte(`{"group":"team","group":null}`), &req); err != nil {
		t.Fatalf("valid duplicate null group rejected: %v", err)
	}
	if !req.GroupNull || req.Group != nil {
		t.Fatalf("duplicate null group state = (%v, %v), want (nil, true)", req.Group, req.GroupNull)
	}
}

func TestGeneratedKeyDecodersValidateEveryOccurrence(t *testing.T) {
	for _, key := range []interface {
		json.Unmarshaler
		Get(string) (*[]string, bool)
	}{
		new(CreateKeyReq), new(CreatedKeyView), new(KeyView), new(RotatedKeyView),
	} {
		for _, input := range []string{
			`{"allowed_pools":[null],"allowed_pools":[]}`,
			`{"labels":{"bad":null},"labels":{}}`,
			`{"admin":{"verbs":[null]},"admin":null}`,
			`{"allow_caller_credential":[null],"allow_caller_credential":[]}`,
		} {
			if err := json.Unmarshal([]byte(input), key); err == nil {
				t.Errorf("%T accepted %s", key, input)
			}
		}
		if err := json.Unmarshal([]byte(`{"allowed_pools":["first"],"allowed_pools":[]}`), key); err != nil {
			t.Fatalf("%T: %v", key, err)
		}
		if got, ok := key.Get("allowed_pools"); !ok || got == nil || len(*got) != 0 {
			t.Errorf("%T did not keep last valid grant: %v", key, got)
		}
	}
}
