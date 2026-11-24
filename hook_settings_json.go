package busbar

import (
	"encoding/json"
	"maps"
	"strings"
)

// MarshalJSON encodes the current settings patch and extensions.
func (t PatchHooksNameSettingsJSONBody) MarshalJSON() ([]byte, error) {
	if t.AdditionalProperties != nil {
		return json.Marshal(t.AdditionalProperties)
	}
	if t.union != nil {
		return marshalOwnedRawJSON(t.union)
	}
	return []byte("{}"), nil
}

// UnmarshalJSON replaces the settings patch and extensions as one object.
func (t *PatchHooksNameSettingsJSONBody) UnmarshalJSON(b []byte) error {
	var fields map[string]any
	if err := unmarshalJSONExact(b, &fields); err != nil {
		return err
	}
	t.AdditionalProperties = fields
	t.union = nil
	if fields == nil {
		t.union = json.RawMessage("null")
	}
	return nil
}

// AsPatchHooksNameSettingsJSONBody0 returns the settings arm of the current object.
func (t PatchHooksNameSettingsJSONBody) AsPatchHooksNameSettingsJSONBody0() (PatchHooksNameSettingsJSONBody0, error) {
	var body PatchHooksNameSettingsJSONBody0
	err := t.decodePatch(&body)
	return body, err
}

// FromPatchHooksNameSettingsJSONBody0 replaces the arm and preserves extensions.
func (t *PatchHooksNameSettingsJSONBody) FromPatchHooksNameSettingsJSONBody0(v PatchHooksNameSettingsJSONBody0) error {
	return t.replacePatchArm(v)
}

// MergePatchHooksNameSettingsJSONBody0 merges the settings arm into the current object.
func (t *PatchHooksNameSettingsJSONBody) MergePatchHooksNameSettingsJSONBody0(v PatchHooksNameSettingsJSONBody0) error {
	return t.mergePatch(v)
}

// AsPatchHooksNameSettingsJSONBody1 returns the edit arm of the current object.
func (t PatchHooksNameSettingsJSONBody) AsPatchHooksNameSettingsJSONBody1() (PatchHooksNameSettingsJSONBody1, error) {
	var body PatchHooksNameSettingsJSONBody1
	err := t.decodePatch(&body)
	return body, err
}

// FromPatchHooksNameSettingsJSONBody1 replaces the arm and preserves extensions.
func (t *PatchHooksNameSettingsJSONBody) FromPatchHooksNameSettingsJSONBody1(v PatchHooksNameSettingsJSONBody1) error {
	return t.replacePatchArm(v)
}

// MergePatchHooksNameSettingsJSONBody1 merges the edit arm into the current object.
func (t *PatchHooksNameSettingsJSONBody) MergePatchHooksNameSettingsJSONBody1(v PatchHooksNameSettingsJSONBody1) error {
	return t.mergePatch(v)
}

func (t PatchHooksNameSettingsJSONBody) decodePatch(output any) error {
	if t.AdditionalProperties == nil {
		// Preserve the distinction between a zero-value union and decoded null.
		return unmarshalJSONExact(t.union, output)
	}
	fields := make(map[string]any, 2)
	for key, field := range t.AdditionalProperties {
		if strings.EqualFold(key, "settings") || strings.EqualFold(key, "edit") {
			fields[key] = field
		}
	}
	b, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	return unmarshalJSONExact(b, output)
}

func (t *PatchHooksNameSettingsJSONBody) replacePatchArm(value any) error {
	fields, err := hookPatchFields(value)
	if err != nil {
		return err
	}
	for name, field := range t.AdditionalProperties {
		if name != "settings" && name != "edit" {
			fields[name] = field
		}
	}
	t.AdditionalProperties = fields
	t.union = nil
	return nil
}

func hookPatchFields(value any) (map[string]any, error) {
	b, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var fields map[string]any
	err = unmarshalJSONExact(b, &fields)
	return fields, err
}

func (t *PatchHooksNameSettingsJSONBody) mergePatch(value any) error {
	patch, err := hookPatchFields(value)
	if err != nil {
		return err
	}
	fields, err := hookPatchFields(t)
	if err != nil {
		return err
	}
	if fields == nil {
		fields = make(map[string]any)
	}
	// An edit changes only the named settings. Each value in set is a
	// complete JSON value, including objects, arrays and null.
	currentEdit, _ := fields["edit"].(map[string]any)
	patchEdit, _ := patch["edit"].(map[string]any)
	if currentEdit != nil && patchEdit != nil {
		currentSet, _ := currentEdit["set"].(map[string]any)
		patchSet, _ := patchEdit["set"].(map[string]any)
		if currentSet != nil && patchSet != nil {
			maps.Copy(currentSet, patchSet)
			patchEdit["set"] = currentSet
		}
		maps.Copy(currentEdit, patchEdit)
		patch["edit"] = currentEdit
	}
	maps.Copy(fields, patch)
	t.AdditionalProperties = fields
	t.union = nil
	return nil
}
