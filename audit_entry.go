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

// UnmarshalJSON decodes an AuditEntry, defaulting an omitted scheme to 1 per the
// OpenAPI contract while rejecting null entries and null schemes.
func (entry *AuditEntry) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.Trim(data, " \t\r\n"), []byte("null")) {
		return errors.New("audit entry must be an object")
	}
	type plain AuditEntry
	staged := struct {
		plain
		Scheme auditScheme `json:"scheme"`
	}{Scheme: 1}
	if err := json.Unmarshal(data, &staged); err != nil {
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
		var entry AuditEntry
		value := &entry
		if err := decoder.Decode(&value); err != nil {
			return err
		}
		if value == nil {
			return errors.New("audit entry must be an object")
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
