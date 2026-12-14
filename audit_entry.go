package busbar

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

type auditScheme uint8

func (scheme *auditScheme) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.Trim(data, " \t\r\n"), []byte("null")) {
		return errors.New("audit scheme must be an integer")
	}
	return json.Unmarshal(data, (*uint8)(scheme))
}

// EffectiveScheme returns the hash recipe selector for an AuditEntry, defaulting
// an unset zero value (from direct encoding/json decoding of a legacy record
// without a "scheme" field) to 1 per the OpenAPI contract.
//
// AuditEntry intentionally does not implement json.Unmarshaler so callers using
// json.Decoder.DisallowUnknownFields retain strict unknown-field checking; use
// UnmarshalAuditEntry / UnmarshalAuditPage or EffectiveScheme when decoding
// legacy records directly.
func (entry AuditEntry) EffectiveScheme() uint8 {
	if entry.Scheme == 0 {
		return 1
	}
	return entry.Scheme
}

// UnmarshalAuditEntry decodes a single AuditEntry from JSON, defaulting an
// omitted "scheme" field to 1 and rejecting null entries or null schemes.
func UnmarshalAuditEntry(data []byte, entry *AuditEntry) error {
	if entry == nil {
		return errors.New("audit entry target must be non-nil")
	}
	if bytes.Equal(bytes.Trim(data, " \t\r\n"), []byte("null")) {
		return errors.New("audit entry must be an object")
	}
	type plain AuditEntry
	staged := struct {
		plain
		Scheme auditScheme `json:"scheme"`
	}{Scheme: 1}
	if err := unmarshalJSONExact(data, &staged); err != nil {
		return err
	}
	staged.plain.Scheme = uint8(staged.Scheme)
	*entry = AuditEntry(staged.plain)
	return nil
}

// MaxAuditPageItems bounds the records decoded from one audit page.
const MaxAuditPageItems = 1000

type auditWireItems []AuditEntry

func (items *auditWireItems) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.Trim(data, " \t\r\n"), []byte("null")) {
		*items = nil
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	start, err := decoder.Token()
	if err != nil {
		return err
	}
	if start != json.Delim('[') {
		return errors.New("audit page items must be an array")
	}
	entries := make([]AuditEntry, 0)
	for decoder.More() {
		if len(entries) == MaxAuditPageItems {
			return fmt.Errorf("audit page exceeds %d items", MaxAuditPageItems)
		}
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			return err
		}
		var entry AuditEntry
		if err := UnmarshalAuditEntry(raw, &entry); err != nil {
			return err
		}
		entries = append(entries, entry)
	}
	if _, err := decoder.Token(); err != nil {
		return err
	}
	if len(bytes.Trim(data[decoder.InputOffset():], " \t\r\n")) != 0 {
		return errors.New("unexpected data after audit page items")
	}
	*items = entries
	return nil
}

// UnmarshalAuditPage decodes an AuditPageView from JSON, applying the
// MaxAuditPageItems bound and legacy scheme=1 default to each item.
func UnmarshalAuditPage(data []byte, page *AuditPageView) error {
	if page == nil {
		return errors.New("audit page target must be non-nil")
	}
	return unmarshalAuditPage(data, page)
}

func unmarshalAuditPage(data []byte, page *AuditPageView) error {
	type plain AuditPageView
	var staged plain
	fields := struct {
		*plain
		Items auditWireItems `json:"items"`
	}{plain: &staged}
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	staged.Items = fields.Items
	*page = AuditPageView(staged)
	return nil
}
