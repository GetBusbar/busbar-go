package busbar

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
)

type auditScheme uint8

func (scheme *auditScheme) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return errors.New("audit scheme must be an integer")
	}
	return json.Unmarshal(data, (*uint8)(scheme))
}

// Only the SDK response parser applies the wire default for a missing scheme.
type auditEntryScheme uint8

func (scheme *auditEntryScheme) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return errors.New("audit entry must be an object")
	}
	fields := struct {
		Scheme auditScheme `json:"scheme"`
	}{Scheme: 1}
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	*scheme = auditEntryScheme(fields.Scheme)
	return nil
}

type auditWireItems []AuditEntry

func (items *auditWireItems) UnmarshalJSON(data []byte) error {
	// Read the public fields from the existing response bytes. A second pass
	// records one scheme byte per entry, including the default for older records.
	entries := []AuditEntry(*items)
	if err := json.Unmarshal(data, &entries); err != nil {
		return err
	}
	schemes := make([]auditEntryScheme, len(entries))
	if err := json.Unmarshal(data, &schemes); err != nil {
		return err
	}
	for i, scheme := range schemes {
		entries[i].Scheme = uint8(scheme)
	}
	// A later, shorter items array can leave discarded records in the
	// first array's backing storage. Keep only the final records.
	if len(entries) > 0 && len(entries) < len(*items) {
		entries = slices.Clone(entries)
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
