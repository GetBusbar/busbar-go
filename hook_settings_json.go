package busbar

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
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
	fields, err := decodeHookPatchFields(b, true)
	if err != nil {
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
	var raw json.RawMessage
	if t.AdditionalProperties == nil {
		// Preserve the distinction between a zero-value union and decoded null.
		raw = t.union
	} else {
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
		raw = b
	}
	if filtered, changed, err := filterExactStructJSON(raw, reflect.TypeOf(output)); err != nil {
		return err
	} else if changed {
		raw = filtered
	}
	if err := projectHookPatch(raw, nil, false); err != nil {
		return err
	}
	return unmarshalJSONExact(raw, output)
}

func decodeHookPatchFields(raw []byte, allowRepair bool) (map[string]any, error) {
	var fields map[string]any
	if err := unmarshalJSONExact(raw, &fields); err != nil {
		return nil, err
	}
	return fields, projectHookPatch(raw, fields, allowRepair)
}

// Both settings and edit.set accumulate keys across objects until a null.
// A malformed value can remain visible for repair only if it neither hides
// an earlier map nor gets hidden by a later occurrence.
type hookPatchMap struct {
	values map[string]any
	err    error
}

func (m *hookPatchMap) add(raw json.RawMessage, allowRepair bool) error {
	if m.err != nil {
		return m.err
	}
	hadMap := m.values != nil
	m.err = unmarshalJSONExact(raw, &m.values)
	if !allowRepair || hadMap {
		return m.err
	}
	return nil
}

// Repeated edits accumulate set keys and replace remove lists independently.
// Only UnmarshalJSON may retain visible malformed fields for repair.
func projectHookPatch(raw []byte, fields map[string]any, allowRepair bool) error {
	if len(trimJSONSpace(raw)) == 0 || isJSONNull(raw) {
		return nil
	}
	var settings, set hookPatchMap
	var remove []string
	var editErr, removeErr error
	err := visitJSONObject(raw, func(key string, edit json.RawMessage) error {
		// Accessors decode maps directly into the typed arm.
		if key == "settings" && fields != nil {
			return settings.add(edit, allowRepair)
		}
		if key != "edit" {
			return nil
		}
		if editErr != nil {
			return editErr
		}
		if set.err != nil {
			return set.err
		}
		if removeErr != nil {
			return removeErr
		}
		if isJSONNull(edit) {
			// The edit arm is a value struct. Only null on its pointer
			// members (set or remove) clears an accumulated operation.
			return nil
		}
		if trimJSONSpace(edit)[0] != '{' {
			editErr = fmt.Errorf("settings edit must be an object or null")
			if !allowRepair || set.values != nil || remove != nil {
				return editErr
			}
			return nil
		}
		return visitJSONObject(edit, func(name string, value json.RawMessage) error {
			switch name {
			case "remove":
				if removeErr != nil {
					return removeErr
				}
				remove, removeErr = decodeSettingsEditRemoveJSON(value)
				if !allowRepair {
					return removeErr
				}
			case "set":
				if fields != nil {
					return set.add(value, allowRepair)
				}
			}
			return nil
		})
	})
	if err != nil || fields == nil {
		return err
	}
	if settings.values != nil {
		fields["settings"] = settings.values
	}
	dst, _ := fields["edit"].(map[string]any)
	if dst == nil {
		if set.values == nil && remove == nil {
			return nil
		}
		// A trailing null replaced the public map, but not the typed edit.
		dst = make(map[string]any)
		fields["edit"] = dst
	}
	if set.values != nil {
		dst["set"] = set.values
	}
	// Keep the public map's usual []any representation for carried lists.
	if _, present := dst["remove"]; !present && remove != nil {
		names := make([]any, len(remove))
		for i, name := range remove {
			names[i] = name
		}
		dst["remove"] = names
	}
	return nil
}

func decodeSettingsEditRemoveJSON(data []byte) ([]string, error) {
	var value any
	if err := unmarshalJSONExact(data, &value); err != nil {
		return nil, err
	}
	return decodeSettingsEditRemove(value)
}

func decodeSettingsEditRemove(value any) ([]string, error) {
	if value == nil {
		return nil, nil
	}
	items, ok := value.([]any)
	if !ok {
		return nil, fmt.Errorf("settings edit remove must be an array or null")
	}
	names := make([]string, len(items))
	for i, item := range items {
		name, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("settings edit remove entry must be a string")
		}
		names[i] = name
	}
	return names, nil
}

func (t *PatchHooksNameSettingsJSONBody) replacePatchArm(value any) error {
	fields, err := encodeSettingsFields(value)
	if err != nil {
		return err
	}
	_, hasSettings := fields["settings"]
	_, hasEdit := fields["edit"]
	if hasSettings && hasEdit {
		return fmt.Errorf("cannot combine settings replacement and edit modes")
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
		fields, err = decodeHookPatchFields(t.union, false)
		if err != nil {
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

func mergeSettingsFields(fields, patch map[string]any) (map[string]any, error) {
	_, hasSettings := fields["settings"]
	_, hasEdit := fields["edit"]
	_, addsSettings := patch["settings"]
	_, addsEdit := patch["edit"]
	if (hasSettings || addsSettings) && (hasEdit || addsEdit) {
		return nil, fmt.Errorf("cannot merge settings replacement and edit modes")
	}

	// Copy the maps we update so copies of a union keep their previous values.
	merged := make(map[string]any, len(fields))
	maps.Copy(merged, fields)
	maps.Copy(merged, patch)
	patchEdit, _ := patch["edit"].(map[string]any)
	if patchEdit == nil {
		return merged, nil
	}
	currentEdit, err := settingsEditObject(fields["edit"])
	if err != nil {
		return nil, err
	}
	edit, err := mergeSettingsEdit(currentEdit, patchEdit)
	if err != nil {
		return nil, err
	}
	merged["edit"] = edit
	return merged, nil
}

// Snapshot the edit once, even for public maps. Validation and merging must
// see the same output from custom marshalers. Leave other extensions untouched.
func settingsEditObject(value any) (map[string]any, error) {
	if value == nil {
		return nil, nil
	}
	raw, err := json.Marshal(map[string]any{"edit": value})
	if err != nil {
		return nil, err
	}
	fields, err := decodeHookPatchFields(raw, false)
	if err != nil {
		return nil, err
	}
	edit, _ := fields["edit"].(map[string]any) // decodeHookPatchFields checked object or null.
	return edit, nil
}

func settingsEditOperations(edit map[string]any) (map[string]any, []string, error) {
	set, ok := edit["set"].(map[string]any)
	if !ok && edit["set"] != nil {
		return nil, nil, fmt.Errorf("settings edit set must be an object or null")
	}
	remove, err := decodeSettingsEditRemove(edit["remove"])
	if err != nil {
		return nil, nil, err
	}
	for _, name := range remove {
		if _, overlaps := set[name]; overlaps {
			return nil, nil, fmt.Errorf("settings edit cannot both set and remove %q", name)
		}
	}
	return set, remove, nil
}

func mergeSettingsEdit(currentEdit, patchEdit map[string]any) (map[string]any, error) {
	// Each edit must be valid on its own, even when the update is empty.
	// Only operations from different edits can supersede one another.
	currentSet, currentRemove, err := settingsEditOperations(currentEdit)
	if err != nil {
		return nil, err
	}
	patchSet, patchRemove, err := settingsEditOperations(patchEdit)
	if err != nil {
		return nil, err
	}

	edit := make(map[string]any, len(currentEdit))
	maps.Copy(edit, currentEdit)
	for key, value := range patchEdit {
		if (key == "set" || key == "remove") && value == nil {
			continue
		}
		edit[key] = value
	}
	if patchSet != nil || len(patchRemove) > 0 {
		set := make(map[string]any, len(currentSet)+len(patchSet))
		maps.Copy(set, currentSet)
		maps.Copy(set, patchSet)
		for _, name := range patchRemove {
			delete(set, name)
		}
		if len(set) > 0 || patchSet != nil {
			edit["set"] = set
		} else {
			delete(edit, "set")
		}
	}
	if patchSet != nil || patchRemove != nil {
		remove := make([]string, 0, len(currentRemove)+len(patchRemove))
		seen := make(map[string]bool, cap(remove))
		for name := range patchSet {
			seen[name] = true
		}
		for _, name := range append(currentRemove, patchRemove...) {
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
	return edit, nil
}
