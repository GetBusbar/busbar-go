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
	var postGroups PostGroupsJSONRequestBody
	var putGroup PutGroupsNameJSONRequestBody
	var postHooks PostHooksJSONRequestBody
	var putHook PutHooksNameJSONRequestBody
	tests := []struct {
		name    string
		body    any
		extras  *map[string]any
		request func() (*http.Request, error)
	}{
		{"PostGroups", &postGroups, &postGroups.AdditionalProperties, func() (*http.Request, error) {
			return NewPostGroupsRequest(server, nil, postGroups)
		}},
		{"PutGroupsName", &putGroup, &putGroup.AdditionalProperties, func() (*http.Request, error) {
			return NewPutGroupsNameRequest(server, "group", nil, putGroup)
		}},
		{"PostHooks", &postHooks, &postHooks.AdditionalProperties, func() (*http.Request, error) {
			return NewPostHooksRequest(server, nil, postHooks)
		}},
		{"PutHooksName", &putHook, &putHook.AdditionalProperties, func() (*http.Request, error) {
			return NewPutHooksNameRequest(server, "hook", nil, putHook)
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

func TestAdditionalPropertiesMergeWhenReusingRequestBody(t *testing.T) {
	var body PostGroupsJSONRequestBody
	if err := json.Unmarshal([]byte(`{"name":"group","config":{},"x-old":18446744073709551615,"x-shared":0}`), &body); err != nil {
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
		PostGroupsJSONBody{AdditionalProperties: map[string]any{"name": "other"}},
		AuditChainRecordView{AdditionalProperties: map[string]AuditRecipeValue{"signature": {}}},
	} {
		if _, err := json.Marshal(value); err == nil {
			t.Fatalf("%T accepted a reserved additional property", value)
		}
	}
}
