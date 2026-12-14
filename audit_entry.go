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
	if !json.Valid(data) {
		return json.Unmarshal(data, new(json.RawMessage))
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	staged, err := decodeAuditEntry(decoder)
	if err != nil {
		return err
	}
	*entry = staged
	return nil
}

func decodeAuditEntry(decoder *json.Decoder) (AuditEntry, error) {
	entry := AuditEntry{Scheme: 1}
	err := auditEntryFields.decode(decoder, &entry, "audit entry", map[string]any{
		"scheme": (*auditScheme)(&entry.Scheme),
	})
	return entry, err
}

var (
	auditEntryFields = indexJSONFields[AuditEntry]()
	auditPageFields  = indexJSONFields[AuditPageView]()
	auditChainFields = indexJSONFields[AuditChainSpan]()
)

func decodeAuditChain(decoder *json.Decoder) (AuditChainSpan, error) {
	var span AuditChainSpan
	err := auditChainFields.decode(decoder, &span, "audit chain span", nil)
	return span, err
}

// MaxAuditPageItems is the opt-in item limit enforced by UnmarshalAuditPage.
const MaxAuditPageItems = 1000

type auditWireItems struct {
	entries []AuditEntry
	limit   int
}

func (items *auditWireItems) UnmarshalJSON(data []byte) error {
	return decodeAuditArray(data, "items", &items.entries, items.limit, decodeAuditEntry)
}

type auditWireChains []AuditChainSpan

func (chains *auditWireChains) UnmarshalJSON(data []byte) error {
	return decodeAuditArray(data, "chains", (*[]AuditChainSpan)(chains), 0, decodeAuditChain)
}

func decodeAuditArray[T any](data []byte, name string, dst *[]T, limit int, decode func(*json.Decoder) (T, error)) error {
	if bytes.Equal(bytes.Trim(data, " \t\r\n"), []byte("null")) {
		*dst = nil
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	start, err := decoder.Token()
	if err != nil {
		return err
	}
	if start != json.Delim('[') {
		return fmt.Errorf("audit page %s must be an array", name)
	}
	entries := make([]T, 0)
	for decoder.More() {
		if limit > 0 && len(entries) == limit {
			return fmt.Errorf("audit page exceeds %d items", limit)
		}
		entry, err := decode(decoder)
		if err != nil {
			return err
		}
		entries = append(entries, entry)
	}
	if _, err := decoder.Token(); err != nil {
		return err
	}
	if len(bytes.Trim(data[decoder.InputOffset():], " \t\r\n")) != 0 {
		return fmt.Errorf("unexpected data after audit page %s", name)
	}
	*dst = entries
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
	if !json.Valid(data) {
		return json.Unmarshal(data, new(json.RawMessage))
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	var staged AuditPageView
	items := auditWireItems{limit: limit}
	if err := auditPageFields.decode(decoder, &staged, "audit page", map[string]any{
		"items":  &items,
		"chains": (*auditWireChains)(&staged.Chains),
	}); err != nil {
		return err
	}
	staged.Items = items.entries
	*page = staged
	return nil
}
