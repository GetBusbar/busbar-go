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

// EffectiveScheme returns the hash recipe selector for an AuditEntry, treating
// any zero value as 1 for callers that decode legacy records with encoding/json.
//
// Read Scheme directly after UnmarshalAuditEntry or UnmarshalAuditPage to
// distinguish an explicit 0 from an omitted scheme. Both helpers already
// default an omitted scheme to 1.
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
		return errNullAuditEntry
	}
	staged := auditEntryWire{Scheme: 1}
	if err := unmarshalJSONExact(data, &staged); err != nil {
		return err
	}
	*entry = staged.entry()
	return nil
}

var errNullAuditEntry = errors.New("audit entry must be an object")

type auditEntryPlain AuditEntry

// auditEntryWire stages an AuditEntry whose omitted scheme defaults to 1.
type auditEntryWire struct {
	auditEntryPlain
	Scheme auditScheme `json:"scheme"`
}

func (wire *auditEntryWire) entry() AuditEntry {
	wire.auditEntryPlain.Scheme = uint8(wire.Scheme)
	return AuditEntry(wire.auditEntryPlain)
}

// MaxAuditPageItems is the opt-in item limit enforced by UnmarshalAuditPage.
const MaxAuditPageItems = 1000

type auditWireItems struct {
	entries []AuditEntry
	limit   int
}

func (items *auditWireItems) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.Trim(data, " \t\r\n"), []byte("null")) {
		items.entries = nil
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	start, err := decoder.Token()
	if err != nil {
		return err
	}
	if start != json.Delim('[') {
		return errors.New("audit page items must be an array")
	}
	entries := make([]AuditEntry, 0)
	for decoder.More() {
		if items.limit > 0 && len(entries) == items.limit {
			return fmt.Errorf("audit page exceeds %d items", items.limit)
		}
		// Decoding null into the pointer clears it instead of the staged entry.
		staged := &auditEntryWire{Scheme: 1}
		target := staged
		if err := decoder.Decode(&target); err != nil {
			return err
		}
		if target == nil {
			return errNullAuditEntry
		}
		entries = append(entries, staged.entry())
	}
	if _, err := decoder.Token(); err != nil {
		return err
	}
	if len(bytes.Trim(data[decoder.InputOffset():], " \t\r\n")) != 0 {
		return errors.New("unexpected data after audit page items")
	}
	items.entries = entries
	return nil
}

// UnmarshalAuditPage decodes an AuditPageView with an opt-in MaxAuditPageItems
// limit and defaults omitted entry schemes to 1. HTTP response parsers use
// MaxResponseBodyBytes as their limit.
func UnmarshalAuditPage(data []byte, page *AuditPageView) error {
	if page == nil {
		return errors.New("audit page target must be non-nil")
	}
	return unmarshalAuditPage(data, page, MaxAuditPageItems)
}

func unmarshalAuditPage(data []byte, page *AuditPageView, limit int) error {
	if isJSONNull(data) {
		return errors.New("audit page must be an object")
	}
	type plain AuditPageView
	var staged plain
	fields := struct {
		*plain
		Items auditWireItems `json:"items"`
	}{plain: &staged, Items: auditWireItems{limit: limit}}
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	staged.Items = fields.Items.entries
	*page = AuditPageView(staged)
	return nil
}
