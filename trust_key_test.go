package busbar

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAuditAndTrustModelsPreserveCallerDecoderOptions(t *testing.T) {
	for _, value := range []any{new(AuditEntry), new(TrustKeyReq)} {
		decoder := json.NewDecoder(strings.NewReader(`{"unknown_field":1}`))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(value); err == nil {
			t.Fatalf("%T ignored the caller's unknown-field check", value)
		}
		if err := json.Unmarshal([]byte(`{"unknown_field":1}`), value); err != nil {
			t.Fatalf("default decoder rejected additive fields for %T: %v", value, err)
		}
	}
}
