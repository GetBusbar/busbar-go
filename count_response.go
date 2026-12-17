package busbar

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// UnmarshalJSON requires an unquoted count and preserves its exact token.
func (usage *ClassUsage) UnmarshalJSON(data []byte) error {
	var decoded ClassUsage
	if err := decodeUsageCount(data, &decoded.Count, "cost", &decoded.Cost); err != nil {
		return err
	}
	*usage = decoded
	return nil
}

// UnmarshalJSON requires an unquoted count and preserves its exact token.
func (usage *UnitCountView) UnmarshalJSON(data []byte) error {
	var decoded UnitCountView
	if err := decodeUsageCount(data, &decoded.Count, "unit", &decoded.Unit); err != nil {
		return err
	}
	*usage = decoded
	return nil
}

func decodeUsageCount(data []byte, count *json.Number, otherKey string, otherField any) error {
	if !json.Valid(data) {
		return fmt.Errorf("invalid usage count JSON")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return fmt.Errorf("expected a usage count object")
	}

	seen := make(map[string]bool, 2)
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		key := token.(string)
		if seen[key] {
			return fmt.Errorf("duplicate usage count field %q", key)
		}
		seen[key] = true

		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			return err
		}
		var field any
		switch key {
		case "count":
			field = count
		case otherKey:
			if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
				return fmt.Errorf("usage count field %q: expected non-null value, got null", key)
			}
			field = otherField
		default:
			continue
		}
		if err := unmarshalJSONExact(raw, field); err != nil {
			return fmt.Errorf("usage count field %q: %w", key, err)
		}
	}
	if !seen["count"] {
		return fmt.Errorf("missing usage count field %q", "count")
	}
	if !seen[otherKey] {
		return fmt.Errorf("missing usage count field %q", otherKey)
	}
	return nil
}
