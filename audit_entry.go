package busbar

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

type auditScheme uint8

func (scheme *auditScheme) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return errors.New("audit scheme must be an integer")
	}
	return json.Unmarshal(data, (*uint8)(scheme))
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
	type plain AuditEntry
	entries := make([]AuditEntry, 0)
	for decoder.More() {
		if len(entries) == MaxAuditPageItems {
			return fmt.Errorf("audit page exceeds %d items", MaxAuditPageItems)
		}
		entry := struct {
			plain
			Scheme auditScheme `json:"scheme"`
		}{Scheme: 1}
		value := &entry
		if err := decoder.Decode(&value); err != nil {
			return err
		}
		if value == nil {
			return errors.New("audit entry must be an object")
		}
		entry.plain.Scheme = uint8(entry.Scheme)
		entries = append(entries, AuditEntry(entry.plain))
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
