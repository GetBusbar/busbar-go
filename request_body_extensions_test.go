package busbar

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestAdditionalPropertiesOnDefinedRequestBodies(t *testing.T) {
	const server = "https://example.test"
	var putGroup PutGroupsNameJSONBody
	var postHooks PostHooksJSONBody
	var putHook PutHooksNameJSONBody
	tests := []struct {
		name    string
		body    any
		extras  *map[string]any
		request func() (*http.Request, error)
	}{
		{"PutGroupsName", &putGroup, &putGroup.AdditionalProperties, func() (*http.Request, error) {
			return NewPutGroupsNameRequest(server, "group", nil, PutGroupsNameJSONRequestBody(putGroup))
		}},
		{"PostHooks", &postHooks, &postHooks.AdditionalProperties, func() (*http.Request, error) {
			return NewPostHooksRequest(server, nil, PostHooksJSONRequestBody(postHooks))
		}},
		{"PutHooksName", &putHook, &putHook.AdditionalProperties, func() (*http.Request, error) {
			return NewPutHooksNameRequest(server, "hook", nil, PutHooksNameJSONRequestBody(putHook))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			const number = "18446744073709551615"
			if err := json.Unmarshal([]byte(`{"config":{},"x-number":`+number+`}`), tt.body); err != nil {
				t.Fatal(err)
			}
			requireExactGenericNumber(t, (*tt.extras)["x-number"], number)
			(*tt.extras)["x-extension"] = true

			request, err := tt.request()
			if err != nil {
				t.Fatal(err)
			}
			defer request.Body.Close()
			raw, err := io.ReadAll(request.Body)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(raw, &fields); err != nil {
				t.Fatal(err)
			}
			if string(fields["x-number"]) != number || string(fields["x-extension"]) != "true" {
				t.Fatalf("request body lost extensions or number precision: %s", raw)
			}
		})
	}
}

func TestDefinedRequestBodiesHonorCallerJSONDecoder(t *testing.T) {
	for _, body := range []any{
		&PostGroupsJSONRequestBody{}, &PutGroupsNameJSONRequestBody{},
		&PostHooksJSONRequestBody{}, &PutHooksNameJSONRequestBody{},
	} {
		for _, tc := range []struct{ input, field string }{
			{`{"config":{},"x-extension":true}`, "x-extension"},
			{`{"config":{"enabld":true}}`, "enabld"},
		} {
			strict := json.NewDecoder(strings.NewReader(tc.input))
			strict.DisallowUnknownFields()
			if err := strict.Decode(body); err == nil || !strings.Contains(err.Error(), `unknown field "`+tc.field+`"`) {
				t.Errorf("strict decode of %s into %T returned %v", tc.input, body, err)
			}
			if err := json.Unmarshal([]byte(tc.input), body); err != nil {
				t.Fatalf("tolerant decode of %s into %T: %v", tc.input, body, err)
			}
		}
	}
}

func TestDefinedRequestBodyUsesGoJSONFieldMatching(t *testing.T) {
	var body PostGroupsJSONRequestBody
	if err := json.Unmarshal([]byte(`{"NAME":"first","Name":"second","CONFIG":{"PARENT":"root"},"unknown":true}`), &body); err != nil {
		t.Fatal(err)
	}
	if body.Name != "second" || body.Config.Parent == nil || *body.Config.Parent != "root" {
		t.Fatalf("decoded request body = %+v", body)
	}
	var hookBody PostHooksJSONRequestBody
	if err := json.Unmarshal([]byte(`{"NAME":"first","Name":"second","unknown":true}`), &hookBody); err != nil {
		t.Fatal(err)
	}
	if hookBody.Name != "second" || hookBody.AdditionalProperties != nil {
		t.Fatalf("decoded hook request body = %+v", hookBody)
	}
	hookBody.AdditionalProperties = map[string]any{"x-extension": true}
	raw, err := json.Marshal(hookBody)
	if err != nil || strings.Contains(string(raw), "x-extension") {
		t.Fatalf("directly marshaled request body = %s, error = %v", raw, err)
	}
}

func TestAdditionalPropertiesMergeWhenReusingBaseModel(t *testing.T) {
	var body PostHooksJSONBody
	if err := json.Unmarshal([]byte(`{"name":"hook","config":{},"x-old":18446744073709551615,"x-shared":0}`), &body); err != nil {
		t.Fatal(err)
	}
	extras := body.AdditionalProperties

	if err := json.Unmarshal([]byte(`{"x-shared":18446744073709551614,"x-new":18446744073709551613}`), &body); err != nil {
		t.Fatal(err)
	}
	requireExactGenericNumber(t, body.AdditionalProperties["x-old"], "18446744073709551615")
	requireExactGenericNumber(t, body.AdditionalProperties["x-shared"], "18446744073709551614")
	requireExactGenericNumber(t, body.AdditionalProperties["x-new"], "18446744073709551613")

	delete(extras, "x-new")
	if _, found := body.AdditionalProperties["x-new"]; found {
		t.Fatal("decoding replaced the additional properties map")
	}
}

func TestAuditRecordReplacesPreviousEvidence(t *testing.T) {
	var record AuditChainRecordView
	for _, body := range []string{`{"hash":"h1","signature":"s1","seq":1}`, `{"hash":"h2","signature":"s2","node":"second"}`} {
		if err := json.Unmarshal([]byte(body), &record); err != nil {
			t.Fatal(err)
		}
	}
	if _, old := record.Get("seq"); old {
		t.Fatal("second signed record contains recipe data from the first")
	}
	node, found := record.Get("node")
	raw, err := json.Marshal(node)
	if !found || err != nil || string(raw) != `"second"` || record.Hash != "h2" || record.Signature == nil || *record.Signature != "s2" {
		t.Fatalf("second signed record lost its own evidence: %+v, node=%s, error=%v", record, raw, err)
	}
	if err := json.Unmarshal([]byte(`{"hash":"h3","signature":"s3"}`), &record); err != nil || len(record.AdditionalProperties) != 0 {
		t.Fatalf("empty recipe retained old fields: %+v, %v", record, err)
	}
}

func TestAuditPageReadsLegacyScheme(t *testing.T) {
	parse := func(item string) (*GetAuditResponse, error) {
		return ParseGetAuditResponse(&http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"items":[` + item + `]}`)),
		})
	}
	for _, tc := range []struct {
		body string
		want uint8
	}{{`{"scheme":2}`, 2}, {`{"action":"historical"}`, 1}, {`{"scheme":0}`, 0}} {
		reply, err := parse(tc.body)
		if err != nil || reply.JSON200 == nil || len(reply.JSON200.Items) != 1 || reply.JSON200.Items[0].Scheme != tc.want {
			t.Fatalf("decode %s: reply=%+v, error=%v", tc.body, reply, err)
		}
	}
	for _, input := range []string{"null", `{"scheme":null}`, `{"scheme":null,"scheme":1}`} {
		if _, err := parse(input); err == nil {
			t.Fatalf("accepted invalid audit scheme in %s", input)
		}
	}
}

func TestAdditionalPropertiesCannotReplaceDeclaredFields(t *testing.T) {
	for _, value := range []any{
		PostHooksJSONBody{AdditionalProperties: map[string]any{"name": "other"}},
		AuditChainRecordView{AdditionalProperties: map[string]AuditRecipeValue{"signature": {}}},
	} {
		if _, err := json.Marshal(value); err == nil {
			t.Fatalf("%T accepted a reserved additional property", value)
		}
	}
}

func TestKeyViewNullableAdditionalProperties(t *testing.T) {
	parsed, err := ParseGetKeysIdResponse(finalSchemaResponse(`{"allowed_pools":null,"allowed_models":[],"allowed_targets":["one"]}`))
	if err != nil || parsed.JSON200 == nil {
		t.Fatalf("decode key grants: %v", err)
	}
	key := parsed.JSON200
	if value, found := key.Get("allowed_pools"); !found || value != nil {
		t.Fatalf("null grant = %v, %v", value, found)
	}
	if _, found := key.Get("absent"); found {
		t.Fatal("absent grant appeared in additional properties")
	}
	if value, found := key.Get("allowed_models"); !found || value == nil || *value == nil || len(*value) != 0 {
		t.Fatalf("empty grant = %v, %v", value, found)
	}
	if value, found := key.Get("allowed_targets"); !found || value == nil || len(*value) != 1 || (*value)[0] != "one" {
		t.Fatalf("populated grant = %v, %v", value, found)
	}
	key.Set("allowed_targets", &[]string{"two"})
	key.Set("allowed_models", nil)
	encoded, err := json.Marshal(key)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"allowed_pools": "null", "allowed_models": "null", "allowed_targets": `["two"]`} {
		if string(fields[name]) != want {
			t.Errorf("%s = %s, want %s", name, fields[name], want)
		}
	}
}

func TestAdditionalPropertiesUnmarshalKeepsReceiverOnError(t *testing.T) {
	admin := AdminReq{Scope: "read-only"}
	grants := map[string]*[]string{"allowed_existing": new([]string{"original"})}
	request := CreateKeyReq{Name: "original", Admin: &admin, AdditionalProperties: grants}
	input := `{"admin":{"scope":"full"},"name":"replacement","allowed_added":["new"],"unexpected":true}`
	if err := json.Unmarshal([]byte(input), &request); err == nil {
		t.Fatal("accepted unknown field")
	}
	if request.Name != "original" || request.Admin != &admin || admin.Scope != "read-only" {
		t.Fatalf("failed decode changed declared fields: %+v", request)
	}
	if _, found := request.Get("allowed_added"); found || len(grants) != 1 {
		t.Fatal("failed decode changed the existing grants")
	}
}
