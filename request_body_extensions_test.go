package busbar

import (
	"encoding/json"
	"io"
	"net/http"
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
