package busbar

import (
	"encoding/json"
	"fmt"
	"maps"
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
	for _, key := range []string{"settings", "edit"} {
		if field, ok := t.AdditionalProperties[key]; ok {
			fields[key] = field
		}
	}
	b, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	return unmarshalJSONExact(b, output)
}

func decodeSettingsUnion(raw json.RawMessage, output any) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	if fields == nil {
		return unmarshalJSONExact(raw, output)
	}
	projected := make(map[string]json.RawMessage, 2)
	for _, key := range []string{"settings", "edit"} {
		if value, ok := fields[key]; ok {
			projected[key] = value
		}
	}
	data, err := json.Marshal(projected)
	if err != nil {
		return err
	}
	return unmarshalJSONExact(data, output)
}

func (t *PatchHooksNameSettingsJSONBody) replacePatchArm(value any) error {
	fields, err := encodeSettingsFields(value)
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

func encodeSettingsFields(value any) (map[string]any, error) {
	b, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var fields map[string]any
	err = unmarshalJSONExact(b, &fields)
	return fields, err
}

func (t *PatchHooksNameSettingsJSONBody) mergePatch(value any) error {
	patch, err := encodeSettingsFields(value)
	if err != nil {
		return err
	}
	var fields map[string]any
	if t.AdditionalProperties != nil {
		fields = t.AdditionalProperties
	} else if t.union != nil {
		if err := unmarshalJSONExact(t.union, &fields); err != nil {
			return err
		}
	}
	fields, err = mergeSettingsFields(fields, patch)
	if err != nil {
		return err
	}
	t.AdditionalProperties = fields
	t.union = nil
	return nil
}

// mergeSettingsUnion updates the raw representation used by module settings.
func mergeSettingsUnion(dst *json.RawMessage, value any) error {
	patch, err := encodeSettingsFields(value)
	if err != nil {
		return err
	}
	var fields map[string]any
	if *dst != nil {
		if err := unmarshalJSONExact(*dst, &fields); err != nil {
			return err
		}
	}
	fields, err = mergeSettingsFields(fields, patch)
	if err != nil {
		return err
	}
	return setUnionJSON(dst, fields, "")
}

func mergeSettingsFields(fields, patch map[string]any) (map[string]any, error) {
	_, hasSettings := fields["settings"]
	_, hasEdit := fields["edit"]
	_, addsSettings := patch["settings"]
	_, addsEdit := patch["edit"]
	if (hasSettings || addsSettings) && (hasEdit || addsEdit) {
		return nil, fmt.Errorf("cannot merge settings replacement and edit modes")
	}

	patchEdit, _ := patch["edit"].(map[string]any)
	patchSet, _ := patchEdit["set"].(map[string]any)
	patchRemove, _ := patchEdit["remove"].([]any)
	removeNames := make([]string, 0, len(patchRemove))
	for _, key := range patchRemove {
		name := key.(string) // The generated edit arms encode remove as []string.
		if _, overlaps := patchSet[name]; overlaps {
			return nil, fmt.Errorf("settings edit cannot both set and remove %q", name)
		}
		removeNames = append(removeNames, name)
	}

	// Copy the maps we update so copies of a union keep their previous values.
	merged := make(map[string]any, len(fields))
	maps.Copy(merged, fields)
	maps.Copy(merged, patch)
	if patchEdit == nil {
		return merged, nil
	}
	currentEdit, err := settingsObject(fields["edit"])
	if err != nil {
		return nil, err
	}
	edit := make(map[string]any, len(currentEdit))
	maps.Copy(edit, currentEdit)
	maps.Copy(edit, patchEdit)
	if patchSet != nil || len(patchRemove) > 0 {
		setValue := edit["set"]
		if patchSet != nil {
			setValue = currentEdit["set"]
		}
		currentSet, err := settingsObject(setValue)
		if err != nil {
			return nil, err
		}
		set := make(map[string]any, len(currentSet)+len(patchSet))
		maps.Copy(set, currentSet)
		maps.Copy(set, patchSet)
		for _, name := range removeNames {
			delete(set, name)
		}
		if len(set) > 0 || patchSet != nil {
			edit["set"] = set
		} else {
			delete(edit, "set")
		}
	}
	if patchSet != nil || patchRemove != nil {
		var currentRemove []string
		if value := currentEdit["remove"]; value != nil {
			data, err := json.Marshal(value)
			if err != nil {
				return nil, err
			}
			if err := json.Unmarshal(data, &currentRemove); err != nil {
				return nil, err
			}
		}
		remove := make([]string, 0, len(currentRemove)+len(patchRemove))
		seen := make(map[string]bool, cap(remove))
		for name := range patchSet {
			seen[name] = true
		}
		for _, name := range append(currentRemove, removeNames...) {
			if !seen[name] {
				remove = append(remove, name)
				seen[name] = true
			}
		}
		if len(remove) > 0 || (patchRemove != nil && len(currentRemove) == 0) {
			edit["remove"] = remove
		} else if len(currentRemove) > 0 {
			delete(edit, "remove")
		}
	}
	merged["edit"] = edit
	return merged, nil
}

// The public hook map can also hold typed values or custom JSON marshalers.
func settingsObject(value any) (map[string]any, error) {
	switch value := value.(type) {
	case nil:
		return nil, nil
	case map[string]any:
		return value, nil
	default:
		return encodeSettingsFields(value)
	}
}
