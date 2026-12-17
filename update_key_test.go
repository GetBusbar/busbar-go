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
