package busbar

import (
	"encoding/json"
	"testing"
)

func TestExactUsageCountNumericTokens(t *testing.T) {
	for _, token := range []string{
		"9007199254.740993",
		"170141183460469231731687303715884.105727",
		"-170141183460469231731687303715884.105728",
	} {
		t.Run(token, func(t *testing.T) {
			var usage ClassUsage
			if err := json.Unmarshal([]byte(`{"cost":0,"count":`+token+`}`), &usage); err != nil {
				t.Fatal(err)
			}
			requireUnionJSON(t, usage.Count, token)
		})
	}
}

func TestExactNumericDecoderRejectsOtherWireTypes(t *testing.T) {
	for _, input := range []string{`"9007199254.740993"`, "null"} {
		var number json.Number
		if err := unmarshalJSONExact([]byte(input), &number); err == nil {
			t.Errorf("numeric decoder accepted %s", input)
		}
	}
}

func TestFinalSchemaUnsignedLimitRetainsFullU64(t *testing.T) {
	const token = "18446744073709551615"
	var limit ConfigInputLimit0
	if err := json.Unmarshal([]byte(`{"per":"total","requests":`+token+`}`), &limit); err != nil {
		t.Fatal(err)
	}
	if value, ok := any(limit.Requests).(uint64); !ok || value != ^uint64(0) {
		t.Fatalf("unsigned settings limit is %T(%v), want uint64 max", limit.Requests, limit.Requests)
	}
	encoded, err := json.Marshal(limit)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil || string(fields["requests"]) != token {
		t.Fatalf("unsigned settings limit changed: %s, %v", encoded, err)
	}
}
