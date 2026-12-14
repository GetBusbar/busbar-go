package busbar

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func additiveJSON(t *testing.T, raw []byte) map[string]interface{} {
	t.Helper()
	value, err := decodeAdditiveJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func decodeAdditiveJSON(raw []byte) (map[string]interface{}, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value map[string]interface{}
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	return value, nil
}

func assertAdditiveRequestJSON(t *testing.T, body io.Reader, want map[string]interface{}) {
	t.Helper()
	raw, err := io.ReadAll(body)
	if err != nil {
		t.Errorf("read request body: %v", err)
		return
	}
	got, err := decodeAdditiveJSON(raw)
	if err != nil {
		t.Errorf("decode request JSON %q: %v", raw, err)
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("request JSON changed: got %s, want %v", raw, want)
	}
}

func TestKeyReadbackExactStringsAndErrors(t *testing.T) {
	const body = `{"rotation":{"generation":"9007199254740993","count":"18446744073709551615","rotated_at":null},"allowed_pools":null}`
	parsed, err := ParseGetKeysIdResponse(finalSchemaResponse(body))
	if err != nil || parsed.JSON200 == nil {
		t.Fatalf("key readback: %v", err)
	}
	encoded, err := json.Marshal(parsed.JSON200)
	if err != nil {
		t.Fatal(err)
	}
	before, after := additiveJSON(t, []byte(body)), additiveJSON(t, encoded)
	for _, field := range []string{"rotation", "allowed_pools"} {
		if value, present := after[field]; !present || !reflect.DeepEqual(value, before[field]) {
			t.Fatalf("key readback lost %s: %s", field, encoded)
		}
	}

	for status, code := range map[int]string{401: "unauthorized", 503: "unavailable"} {
		response := finalSchemaResponse(`{"error":{"code":"` + code + `","message":"key readback unavailable"}}`)
		response.StatusCode = status
		parsed, err := ParseGetKeysIdResponse(response)
		if err != nil {
			t.Fatal(err)
		}
		envelope := parsed.JSON503
		if status == 401 {
			envelope = parsed.JSON401
		}
		if envelope == nil || envelope.Error.Code != code || envelope.Error.Message != "key readback unavailable" || parsed.StatusCode() != status {
			t.Fatalf("key readback error lost its typed envelope: %+v", parsed)
		}
	}
}

func TestConfigSettingsModesPreserveWireAndResponses(t *testing.T) {
	const configETag = `"dep_0123456789abcdef0123456789abcdef.7"`
	cases := []struct{ name, request, response string }{
		{"legacy", `{"limits":{"request_body_max_bytes":5000123}}`, `{"applied":true,"config_version":8,"settings":{"limits":{"request_body_max_bytes":5000123}},"reload_to_apply":[]}`},
		{"document", `{"document_patch":{"set":{"/limits/request_body_max_bytes":5000123,"/rate_card/llm/input":0.125,"/tls":null},"remove":["/providers/retired"]},"providers_patch":{"set":{"/example/base_url":"https://api.example.com"}},"reset_document_paths":["/limits"],"reset_providers_paths":["/example"]}`, `{"applied":true,"persisted":true,"config_version":9,"configuration":{"config_version":9,"state":"restart_pending","source":"installed_generation","config_locked":false,"values":{"limits":{"request_body_max_bytes":5000123}},"reload_to_apply":["listen"]},"reload_to_apply":["listen"]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantRequest := additiveJSON(t, []byte(tc.request))
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "PUT" || r.URL.Path != "/api/v1/admin/config/settings" || r.Header.Get("If-Match") != configETag {
					t.Errorf("unexpected config request: %s %s %s", r.Method, r.URL.Path, r.Header.Get("If-Match"))
				}
				assertAdditiveRequestJSON(t, r.Body, wantRequest)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tc.response)
			}))
			defer server.Close()
			client, err := NewClientWithResponses(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			var body PutConfigSettingsJSONRequestBody
			if err := json.Unmarshal([]byte(tc.request), &body); err != nil {
				t.Fatal(err)
			}
			etag := configETag
			got, err := client.PutConfigSettingsWithResponse(context.Background(), &PutConfigSettingsParams{IfMatch: &etag}, body)
			if err != nil || got.JSON200 == nil {
				t.Fatalf("config union response: %v", err)
			}
			encoded, err := json.Marshal(got.JSON200)
			if err != nil {
				t.Fatal(err)
			}
			actual, expected := additiveJSON(t, encoded), additiveJSON(t, []byte(tc.response))
			for key, value := range expected {
				if !reflect.DeepEqual(actual[key], value) {
					t.Errorf("response %s changed: %s", key, encoded)
				}
			}
		})
	}
}

func TestTrustExpectedDigestAndConflict(t *testing.T) {
	digest := "reviewed-digest"
	body := TrustKeyReq{Key: "instance/peer", ExpectedDigest: &digest}
	for _, operation := range []string{"approve", "revoke"} {
		t.Run(operation, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.Path != "/api/v1/admin/trust/"+operation {
					t.Errorf("wrong trust operation")
				}
				assertAdditiveRequestJSON(t, r.Body, map[string]interface{}{"key": "instance/peer", "expected_digest": digest})
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(409)
				_, _ = io.WriteString(w, `{"error":{"code":"conflict","message":"sighting changed"}}`)
			}))
			defer server.Close()
			client, err := NewClientWithResponses(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			var envelope *Error
			if operation == "approve" {
				result, err := client.PostTrustApproveWithResponse(context.Background(), nil, body)
				if err != nil {
					t.Fatal(err)
				}
				envelope = result.JSON409
			} else {
				result, err := client.PostTrustRevokeWithResponse(context.Background(), nil, body)
				if err != nil {
					t.Fatal(err)
				}
				envelope = result.JSON409
			}
			if envelope == nil || envelope.Error.Code != "conflict" {
				t.Fatalf("trust conflict missing: %+v", envelope)
			}
		})
	}
	body.ExpectedDigest = nil
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	if value, present := additiveJSON(t, encoded)["expected_digest"]; !present || value != nil {
		t.Fatalf("missing explicit null reviewed digest: %s", encoded)
	}
}

func TestHookSettingsEditAndSafeReadback(t *testing.T) {
	const bodyText = `{"edit":{"set":{"endpoint":"https://collector.example","optional":null},"remove":["obsolete"]}}`
	const responseText = `{"name":"metrics","settings_keys":["endpoint","optional","secret"]}`
	wantRequest := additiveJSON(t, []byte(bodyText))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PATCH" || r.URL.Path != "/api/v1/admin/hooks/metrics/settings" {
			t.Errorf("wrong named edit endpoint")
		}
		assertAdditiveRequestJSON(t, r.Body, wantRequest)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, responseText)
	}))
	defer server.Close()
	client, err := NewClientWithResponses(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	var body PatchHooksNameSettingsJSONRequestBody
	if err := json.Unmarshal([]byte(bodyText), &body); err != nil {
		t.Fatal(err)
	}
	result, err := client.PatchHooksNameSettingsWithResponse(context.Background(), "metrics", nil, body)
	if err != nil || result.JSON200 == nil {
		t.Fatalf("named response: %v", err)
	}
	encoded, err := json.Marshal(result.JSON200)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(additiveJSON(t, encoded)["settings_keys"], additiveJSON(t, []byte(responseText))["settings_keys"]) {
		t.Fatalf("redacted settings keys lost: %s", encoded)
	}
}
