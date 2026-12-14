package busbar

import (
	"encoding/json"
	"io"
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

func TestUpdateKeyUnmarshalPreservesAbsentFields(t *testing.T) {
	enabled := true
	request := UpdateKeyReq{Enabled: &enabled, GroupNull: true}
	if err := json.Unmarshal([]byte(`{}`), &request); err != nil {
		t.Fatal(err)
	}
	if request.Enabled != &enabled || !request.GroupNull {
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

func TestUpdateKeyUnbindRequest(t *testing.T) {
	enabled := false
	request, err := NewPatchKeysIdRequest("https://example.test/", "key", nil, UpdateKeyReq{Enabled: &enabled, GroupNull: true})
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
	group, present := fields["group"]
	if !present || group != nil || fields["enabled"] != false {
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
}
