package busbar

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDefaultUsageResponsePreservesExactCounts(t *testing.T) {
	for _, count := range []string{
		"0.1", "27.5", "9007199254740993", "9223372036854.775807",
		"170141183460469231731687303715884.105727",
	} {
		t.Run(count, func(t *testing.T) {
			body := strings.ReplaceAll(`{"as_of":1700000000,"currency":"USD","window":{"start":1699920000,"end":1700006400},"rate_card_version":null,"by_key":[],"by_key_truncated":false,"by_member":[{"member":"member","provider":"provider","attributes":{},"requests":3,"spend_micros":4200,"classes":{"input":{"count":COUNT,"cost":4200}}}],"total":{"requests":3,"spend_micros":4200,"classes":{"input":{"count":COUNT,"cost":4200}}}}`, "COUNT", count)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/api/v1/admin/usage" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, body)
			}))
			defer server.Close()
			client, err := NewClientWithResponses(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			response, err := client.GetUsageWithResponse(context.Background(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if response.JSON200 == nil {
				t.Fatalf("missing typed usage response: %s", response.Body)
			}
			usage := response.JSON200
			if len(usage.ByMember) != 1 {
				t.Fatalf("wrong member rows: %+v", usage.ByMember)
			}
			for _, classes := range []*map[string]ClassUsage{usage.Total.Classes, usage.ByMember[0].Classes} {
				if classes == nil {
					t.Fatal("missing usage classes")
				}
				number := (*classes)["input"].Count
				if number.String() != count {
					t.Fatalf("Count decoded as %s, want %s", number, count)
				}
			}
			if usage.Total.SpendMicros != 4200 || usage.Total.Requests != 3 {
				t.Fatalf("unrelated money/counter changed: %+v", usage.Total)
			}
			encoded, err := json.Marshal(usage)
			if err != nil {
				t.Fatal(err)
			}
			var roundtrip struct {
				Total struct {
					Classes map[string]struct {
						Count json.RawMessage
					}
				}
			}
			if err := json.Unmarshal(encoded, &roundtrip); err != nil {
				t.Fatal(err)
			}
			if raw := roundtrip.Total.Classes["input"].Count; string(raw) != count {
				t.Fatalf("Count encoded as %s, want numeric %s", raw, count)
			}
		})
	}
}

func TestUsageErrorEnvelopesRemainTyped(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusServiceUnavailable} {
		body := `{"error":{"code":"invalid_request","message":"invalid history entry key"}}`
		response, err := ParseGetUsageResponse(&http.Response{
			StatusCode: status,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
		})
		if err != nil {
			t.Fatal(err)
		}
		var envelope *Error
		switch status {
		case http.StatusBadRequest:
			envelope = response.JSON400
		case http.StatusUnauthorized:
			envelope = response.JSON401
		case http.StatusServiceUnavailable:
			envelope = response.JSON503
		}
		if response.JSON200 != nil || envelope == nil || envelope.Error.Code != "invalid_request" || envelope.Error.Message != "invalid history entry key" {
			t.Fatalf("status %d lost typed error: %+v", status, response)
		}
		if response.StatusCode() != status || string(response.Body) != body {
			t.Fatalf("status %d lost original response", status)
		}
	}
}

func TestUsageMalformedCountRetainsHTTPContext(t *testing.T) {
	for _, endpoint := range []struct {
		name  string
		wrap  func(string) string
		parse func(*http.Response) error
	}{
		{"class", func(fields string) string {
			return `{"total":{"classes":{"input":{"cost":1` + fields + `}}}}`
		}, func(rsp *http.Response) error {
			_, err := ParseGetUsageResponse(rsp)
			return err
		}},
		{"unit", func(fields string) string {
			return `{"units":[{"unit":"tokens"` + fields + `}]}`
		}, func(rsp *http.Response) error {
			_, err := ParseGetKeysIdUsageResponse(rsp)
			return err
		}},
	} {
		t.Run(endpoint.name+"/valid", func(t *testing.T) {
			if err := endpoint.parse(&http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"application/json"}},
				Body:       io.NopCloser(strings.NewReader(endpoint.wrap(`,"count":1`))),
			}); err != nil {
				t.Fatalf("fixture is invalid apart from its count: %v", err)
			}
		})
		for _, fields := range []string{
			`,"count":null`, `,"count":"123"`, `,"count":true`, "",
			`,"count":1,"count":2`,
		} {
			t.Run(endpoint.name+"/"+fields, func(t *testing.T) {
				original := &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": {"application/json"}},
					Body:       io.NopCloser(strings.NewReader(endpoint.wrap(fields))),
				}
				err := endpoint.parse(original)
				var parse *ResponseParseError
				if !errors.As(err, &parse) || parse.HTTPResponse != original {
					t.Fatalf("malformed Count lost response context: %v", err)
				}
				if cause := parse.Unwrap(); cause == nil || !strings.Contains(cause.Error(), `usage count field "count"`) {
					t.Fatalf("error does not concern the count: %v", cause)
				}
			})
		}
	}
}

func TestCountKeyAndGroupUsageResponses(t *testing.T) {
	response := func(body string) *http.Response {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
		}
	}
	key, err := ParseGetKeysIdUsageResponse(response(`{"id":"key","units":[{"unit":"tokens","count":27.5}],"rate_headroom":0.25,"requests":1,"spend_cents":2}`))
	if err != nil || key.JSON200 == nil || len(key.JSON200.Units) != 1 {
		t.Fatalf("key usage failed: %v", err)
	}
	count, ok := any(key.JSON200.Units[0].Count).(json.Number)
	if !ok || count.String() != "27.5" || key.JSON200.RateHeadroom == nil || *key.JSON200.RateHeadroom != 0.25 {
		t.Fatalf("key Count or unrelated ratio changed: %+v", key.JSON200)
	}
	group, err := ParseGetGroupsNameUsageResponse(response(`{"group":"group","as_of":1,"buckets":[{"window":"total","units":[{"unit":"tokens","count":9007199254740993.125}],"requests":1,"spend_cents":2,"unit_caps":[{"unit":"tokens","cap":42}]}]}`))
	if err != nil || group.JSON200 == nil || len(group.JSON200.Buckets) != 1 {
		t.Fatalf("group usage failed: %v", err)
	}
	bucket := group.JSON200.Buckets[0]
	if len(bucket.Units) != 1 {
		t.Fatalf("wrong group units: %+v", bucket.Units)
	}
	count, ok = any(bucket.Units[0].Count).(json.Number)
	if !ok || count.String() != "9007199254740993.125" || len(bucket.UnitCaps) != 1 || bucket.UnitCaps[0].Cap != 42 {
		t.Fatalf("group Count or unrelated integer cap changed: %+v", bucket)
	}
}
