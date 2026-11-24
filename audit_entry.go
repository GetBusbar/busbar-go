package busbar

import (
	"bytes"
	"encoding/json"
	"errors"
)

type auditScheme uint8

func (scheme *auditScheme) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return errors.New("audit scheme must be an integer")
	}
	return json.Unmarshal(data, (*uint8)(scheme))
}

// Keep the wire default local to SDK response parsing so callers that decode
// exported AuditEntry values retain their own encoding/json decoder options.
type auditWireEntry AuditEntry

func (entry *auditWireEntry) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return errors.New("audit entry must be an object")
	}
	type plain AuditEntry
	staged := plain(*entry)
	fields := struct {
		*plain
		Scheme auditScheme `json:"scheme"`
	}{plain: &staged, Scheme: 1}
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	staged.Scheme = uint8(fields.Scheme)
	*entry = auditWireEntry(staged)
	return nil
}

func unmarshalAuditPage(data []byte, page *AuditPageView) error {
	type plain AuditPageView
	var staged plain
	fields := struct {
		*plain
		Items []auditWireEntry `json:"items"`
	}{plain: &staged}
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if fields.Items != nil {
		staged.Items = make([]AuditEntry, len(fields.Items))
		for i, item := range fields.Items {
			staged.Items[i] = AuditEntry(item)
		}
	}
	*page = AuditPageView(staged)
	return nil
}
