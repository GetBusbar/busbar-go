package busbar

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestHookSettingsProjectionsKeepCaseAliases(t *testing.T) {
	var patch PatchHooksNameSettingsJSONBody
	decodeHookSettingsPatch(t, &patch, `{"Settings":"metadata","settings":{"shared":"lower"},"EDIT":{"set":{"limit":9007199254740993}}}`)
	patch.Set("x-extension", make(chan int))

	settings, err := patch.AsPatchHooksNameSettingsJSONBody0()
	if err != nil || settings.Settings["shared"] != "lower" {
		t.Fatalf("projecting case variants: %#v, %v", settings, err)
	}
	edit, err := patch.AsPatchHooksNameSettingsJSONBody1()
	if err != nil || edit.Edit.Set != nil {
		t.Fatalf("projecting EDIT: %#v, %v", edit, err)
	}
	delete(patch.AdditionalProperties, "x-extension")
	requireUnionJSON(t, patch, `{"EDIT":{"set":{"limit":9007199254740993}},"Settings":"metadata","settings":{"shared":"lower"}}`)
}

func TestHookSettingsMergeCopiesUpdatedMaps(t *testing.T) {
	var patch PatchHooksNameSettingsJSONBody
	decodeHookSettingsPatch(t, &patch, `{"edit":{"set":{"keep":true,"replace":{"old":1}}}}`)
	before := patch
	// An existing extension is passed through without encoding it during merge.
	patch.Set("extension", make(chan int))
	var edit PatchHooksNameSettingsJSONBody1
	edit.Edit.Set = &map[string]any{"replace": nil}
	if err := patch.MergePatchHooksNameSettingsJSONBody1(edit); err != nil {
		t.Fatal(err)
	}
	delete(before.AdditionalProperties, "extension")
	delete(patch.AdditionalProperties, "extension")
	requireUnionJSON(t, before, `{"edit":{"set":{"keep":true,"replace":{"old":1}}}}`)
	requireUnionJSON(t, patch, `{"edit":{"set":{"keep":true,"replace":null}}}`)
	edit.Edit.Set = &map[string]any{"replace": json.Number("invalid")}
	if err := patch.MergePatchHooksNameSettingsJSONBody1(edit); err == nil {
		t.Fatal("invalid new value was accepted")
	}
	requireUnionJSON(t, patch, `{"edit":{"set":{"keep":true,"replace":null}}}`)
}

func TestHookSettingsMergeReconcilesSetAndRemove(t *testing.T) {
	var patch PatchHooksNameSettingsJSONBody
	checkSettingsEditMerge(t, &patch, patch.MergePatchHooksNameSettingsJSONBody1)
}

func TestHookSettingsMergeRejectsNullRemoveEntry(t *testing.T) {
	var patch PatchHooksNameSettingsJSONBody
	decodeHookSettingsPatch(t, &patch, `{"edit":{"remove":[null]}}`)
	var edit PatchHooksNameSettingsJSONBody1
	edit.Edit.Set = &map[string]any{"timeout": 30}
	if err := patch.MergePatchHooksNameSettingsJSONBody1(edit); err == nil {
		t.Fatal("expected error merging edit over null remove entry")
	}
	requireUnionJSON(t, patch, `{"edit":{"remove":[null]}}`)
}

func TestHookSettingsProjectionsRejectNullRemoveEntry(t *testing.T) {
	for _, input := range []string{
		`{"edit":{"remove":[null]}}`,
		`{"edit":{"remove":["ok",null]}}`,
		`{"edit":{"remove":[123]}}`,
	} {
		var patch PatchHooksNameSettingsJSONBody
		decodeHookSettingsPatch(t, &patch, input)
		if _, err := patch.AsPatchHooksNameSettingsJSONBody1(); err == nil {
			t.Errorf("AsPatchHooksNameSettingsJSONBody1 accepted %s", input)
		}
		if _, err := patch.AsPatchHooksNameSettingsJSONBody0(); err == nil {
			t.Errorf("AsPatchHooksNameSettingsJSONBody0 accepted %s", input)
		}
	}

	// Raw union storage (without AdditionalProperties) must enforce the same validation.
	rawPatch := PatchHooksNameSettingsJSONBody{union: json.RawMessage(`{"edit":{"remove":[null]}}`)}
	if _, err := rawPatch.AsPatchHooksNameSettingsJSONBody1(); err == nil {
		t.Fatal("AsPatchHooksNameSettingsJSONBody1 accepted raw union with null remove entry")
	}
	if _, err := rawPatch.AsPatchHooksNameSettingsJSONBody0(); err == nil {
		t.Fatal("AsPatchHooksNameSettingsJSONBody0 accepted raw union with null remove entry")
	}

	// Valid remove arrays, empty remove arrays, and null remove remain accepted.
	for _, input := range []string{
		`{"edit":{"remove":["timeout"]}}`,
		`{"edit":{"remove":[]}}`,
		`{"edit":{"remove":null}}`,
	} {
		var patch PatchHooksNameSettingsJSONBody
		decodeHookSettingsPatch(t, &patch, input)
		if _, err := patch.AsPatchHooksNameSettingsJSONBody1(); err != nil {
			t.Errorf("AsPatchHooksNameSettingsJSONBody1 rejected valid %s: %v", input, err)
		}
		if _, err := patch.AsPatchHooksNameSettingsJSONBody0(); err != nil {
			t.Errorf("AsPatchHooksNameSettingsJSONBody0 rejected valid %s: %v", input, err)
		}
	}
}

func TestHookSettingsProjectionsIgnoreNestedCaseCollidingEditFields(t *testing.T) {
	// Case-colliding "Remove" or "SET" inside edit must never populate declared Edit fields.
	for _, input := range []string{
		`{"edit":{"Remove":[null]}}`,
		`{"edit":{"REMOVE":["timeout"]}}`,
		`{"edit":{"SET":{"timeout":30}}}`,
	} {
		var patch PatchHooksNameSettingsJSONBody
		decodeHookSettingsPatch(t, &patch, input)
		arm1, err := patch.AsPatchHooksNameSettingsJSONBody1()
		if err != nil {
			t.Fatalf("AsPatchHooksNameSettingsJSONBody1(%s) error: %v", input, err)
		}
		if arm1.Edit.Remove != nil || arm1.Edit.Set != nil {
			t.Fatalf("AsPatchHooksNameSettingsJSONBody1(%s) populated Edit from case-colliding key: %+v", input, arm1.Edit)
		}
		arm0, err := patch.AsPatchHooksNameSettingsJSONBody0()
		if err != nil {
			t.Fatalf("AsPatchHooksNameSettingsJSONBody0(%s) error: %v", input, err)
		}
		if arm0.Edit != nil && (arm0.Edit.Remove != nil || arm0.Edit.Set != nil) {
			t.Fatalf("AsPatchHooksNameSettingsJSONBody0(%s) populated Edit from case-colliding key: %+v", input, arm0.Edit)
		}

		// Raw union storage (without AdditionalProperties) must ignore them too.
		rawPatch := PatchHooksNameSettingsJSONBody{union: json.RawMessage(input)}
		raw1, err := rawPatch.AsPatchHooksNameSettingsJSONBody1()
		if err != nil {
			t.Fatalf("raw AsPatchHooksNameSettingsJSONBody1(%s) error: %v", input, err)
		}
		if raw1.Edit.Remove != nil || raw1.Edit.Set != nil {
			t.Fatalf("raw AsPatchHooksNameSettingsJSONBody1(%s) populated Edit: %+v", input, raw1.Edit)
		}
		raw0, err := rawPatch.AsPatchHooksNameSettingsJSONBody0()
		if err != nil {
			t.Fatalf("raw AsPatchHooksNameSettingsJSONBody0(%s) error: %v", input, err)
		}
		if raw0.Edit != nil && (raw0.Edit.Remove != nil || raw0.Edit.Set != nil) {
			t.Fatalf("raw AsPatchHooksNameSettingsJSONBody0(%s) populated Edit: %+v", input, raw0.Edit)
		}
	}

	// Raw union top-level case-colliding "Edit" must also be ignored.
	rawUpperEdit := PatchHooksNameSettingsJSONBody{union: json.RawMessage(`{"Edit":{"remove":["x"]}}`)}
	arm1, err := rawUpperEdit.AsPatchHooksNameSettingsJSONBody1()
	if err != nil || arm1.Edit.Remove != nil {
		t.Fatalf("raw upper Edit populated Edit: (%+v, %v)", arm1, err)
	}

	// Exact "remove" and arbitrary keys inside "set" are preserved.
	var valid PatchHooksNameSettingsJSONBody
	decodeHookSettingsPatch(t, &valid, `{"edit":{"remove":["ok"],"Remove":[null],"set":{"Remove":"keep","SET":"keep"}}}`)
	got, err := valid.AsPatchHooksNameSettingsJSONBody1()
	if err != nil {
		t.Fatalf("AsPatchHooksNameSettingsJSONBody1 valid mixed error: %v", err)
	}
	if got.Edit.Remove == nil || len(*got.Edit.Remove) != 1 || (*got.Edit.Remove)[0] != "ok" {
		t.Fatalf("Edit.Remove = %v, want [ok]", got.Edit.Remove)
	}
	if got.Edit.Set == nil || (*got.Edit.Set)["Remove"] != "keep" || (*got.Edit.Set)["SET"] != "keep" {
		t.Fatalf("Edit.Set lost arbitrary keys: %#v", got.Edit.Set)
	}
}

func TestSettingsMergeTreatsNullSetAndRemoveAsAbsent(t *testing.T) {
	var nilMap map[string]any
	var nilSlice []string

	// Hook edit mode: pointer to nil map/slice must preserve staged set/remove and never emit null.
	var hook PatchHooksNameSettingsJSONBody
	var h1 PatchHooksNameSettingsJSONBody1
	h1.Edit.Set = &map[string]any{"a": 1}
	h1.Edit.Remove = &[]string{"old"}
	if err := hook.MergePatchHooksNameSettingsJSONBody1(h1); err != nil {
		t.Fatal(err)
	}
	var h2 PatchHooksNameSettingsJSONBody1
	h2.Edit.Set = &nilMap
	h2.Edit.Remove = &[]string{"b"}
	if err := hook.MergePatchHooksNameSettingsJSONBody1(h2); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, hook, `{"edit":{"remove":["old","b"],"set":{"a":1}}}`)

	var h3 PatchHooksNameSettingsJSONBody1
	h3.Edit.Set = &nilMap
	h3.Edit.Remove = &nilSlice
	if err := hook.MergePatchHooksNameSettingsJSONBody1(h3); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, hook, `{"edit":{"remove":["old","b"],"set":{"a":1}}}`)

	var emptyHook PatchHooksNameSettingsJSONBody
	if err := emptyHook.MergePatchHooksNameSettingsJSONBody1(h3); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, emptyHook, `{"edit":{}}`)

	// Instance edit mode (PutConfigSettingsJSONBody2).
	var inst PutConfigSettingsJSONBody
	var i1 PutConfigSettingsJSONBody2
	i1.InstanceEdit.Kind = "hook"
	i1.InstanceEdit.Id = "h1"
	i1.InstanceEdit.TargetRevision = "rev-1"
	i1.InstanceEdit.Edit.Set = &map[string]any{"a": 1}
	if err := inst.MergePutConfigSettingsJSONBody2(i1); err != nil {
		t.Fatal(err)
	}
	var i2 PutConfigSettingsJSONBody2
	i2.InstanceEdit.Kind = "hook"
	i2.InstanceEdit.Id = "h1"
	i2.InstanceEdit.TargetRevision = "rev-1"
	i2.InstanceEdit.Edit.Set = &nilMap
	i2.InstanceEdit.Edit.Remove = &[]string{"b"}
	if err := inst.MergePutConfigSettingsJSONBody2(i2); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, inst, `{"instance_edit":{"edit":{"remove":["b"],"set":{"a":1}},"id":"h1","kind":"hook","target_revision":"rev-1"}}`)

	// Document mode (PutConfigSettingsJSONBody1): document_patch & providers_patch.
	var doc PutConfigSettingsJSONBody
	var d1 PutConfigSettingsJSONBody1
	d1.DocumentPatch.Set = &map[string]any{"a": 1}
	d1.ProvidersPatch = &struct {
		Remove *[]string       `json:"remove,omitempty"`
		Set    *map[string]any `json:"set,omitempty"`
	}{Set: &map[string]any{"p": 2}}
	if err := doc.MergePutConfigSettingsJSONBody1(d1); err != nil {
		t.Fatal(err)
	}
	var d2 PutConfigSettingsJSONBody1
	d2.DocumentPatch.Set = &nilMap
	d2.DocumentPatch.Remove = &[]string{"b"}
	d2.ProvidersPatch = &struct {
		Remove *[]string       `json:"remove,omitempty"`
		Set    *map[string]any `json:"set,omitempty"`
	}{Set: &nilMap, Remove: &nilSlice}
	if err := doc.MergePutConfigSettingsJSONBody1(d2); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, doc, `{"document_patch":{"remove":["b"],"set":{"a":1}},"providers_patch":{"set":{"p":2}}}`)

	// Merging null document_patch members into an empty union must retain required "document_patch":{}.
	var emptyWithProviders PutConfigSettingsJSONBody
	var d3 PutConfigSettingsJSONBody1
	d3.DocumentPatch.Set = &nilMap
	d3.ProvidersPatch = &struct {
		Remove *[]string       `json:"remove,omitempty"`
		Set    *map[string]any `json:"set,omitempty"`
	}{Set: &map[string]any{"/p": 2}}
	if err := emptyWithProviders.MergePutConfigSettingsJSONBody1(d3); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, emptyWithProviders, `{"document_patch":{},"providers_patch":{"set":{"/p":2}}}`)
	if _, err := emptyWithProviders.AsPutConfigSettingsJSONBody1(); err != nil {
		t.Fatalf("AsPutConfigSettingsJSONBody1 failed after null document_patch merge: %v", err)
	}

	var emptyDocOnly PutConfigSettingsJSONBody
	var d4 PutConfigSettingsJSONBody1
	d4.DocumentPatch.Set = &nilMap
	d4.DocumentPatch.Remove = &nilSlice
	if err := emptyDocOnly.MergePutConfigSettingsJSONBody1(d4); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, emptyDocOnly, `{"document_patch":{}}`)
	if err := emptyDocOnly.MergePutConfigSettingsJSONBody0(PutConfigSettingsJSONBody0{}); err == nil {
		t.Fatalf("expected cross-mode merge guard to reject root settings after document_patch merge")
	}

	var emptyWithReset PutConfigSettingsJSONBody
	var d5 PutConfigSettingsJSONBody1
	d5.DocumentPatch.Set = &nilMap
	reset := []string{"/a"}
	d5.ResetDocumentPaths = &reset
	if err := emptyWithReset.MergePutConfigSettingsJSONBody1(d5); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, emptyWithReset, `{"document_patch":{},"reset_document_paths":["/a"]}`)

	// Null reset_document_paths and reset_providers_paths must be stripped on empty and staged unions.
	var emptyNullReset PutConfigSettingsJSONBody
	var d6 PutConfigSettingsJSONBody1
	d6.ResetDocumentPaths = &nilSlice
	d6.ResetProvidersPaths = &nilSlice
	if err := emptyNullReset.MergePutConfigSettingsJSONBody1(d6); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, emptyNullReset, `{"document_patch":{}}`)

	var stagedReset PutConfigSettingsJSONBody
	var d7 PutConfigSettingsJSONBody1
	docPaths := []string{"/a"}
	provPaths := []string{"/p"}
	d7.ResetDocumentPaths = &docPaths
	d7.ResetProvidersPaths = &provPaths
	if err := stagedReset.MergePutConfigSettingsJSONBody1(d7); err != nil {
		t.Fatal(err)
	}
	if err := stagedReset.MergePutConfigSettingsJSONBody1(d6); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, stagedReset, `{"document_patch":{},"reset_document_paths":["/a"],"reset_providers_paths":["/p"]}`)
}

func TestHookSettingsProjectionsCheckRepeatedRemove(t *testing.T) {
	var patch PatchHooksNameSettingsJSONBody
	patch.Set("edit", json.RawMessage(`{"remove":[null],"remove":[]}`))
	if _, err := patch.AsPatchHooksNameSettingsJSONBody0(); err == nil {
		t.Error("settings projection accepted invalid first remove")
	}
	if _, err := patch.AsPatchHooksNameSettingsJSONBody1(); err == nil {
		t.Error("edit projection accepted invalid first remove")
	}
}

func TestHookSettingsDecodeRejectsMaskedInvalidOperations(t *testing.T) {
	const original = `{"settings":{"keep":true}}`
	for _, input := range []string{
		`{"edit":42,"edit":{}}`,
		`{"edit":{"set":{"a":1},"set":[1]}}`,
		`{"edit":{"set":{"a":1}},"edit":{"set":"bad"}}`,
		`{"settings":42,"settings":{}}`,
		`{"settings":{"a":1},"settings":"bad"}`,
		`{"edit":{"remove":[null],"remove":[]}}`,
		`{"edit":{"remove":[1]},"edit":{}}`,
		`{"edit":{"remove":"bad","remove":null}}`,
		`{"edit":{"set":[1],"set":{},"remove":[null]}}`,
		`{"edit":{"remove":[null],"remove":[],"set":"bad"}}`,
	} {
		t.Run(input, func(t *testing.T) {
			patch := decodeVariant[PatchHooksNameSettingsJSONBody](t, original)
			if err := json.Unmarshal([]byte(input), &patch); err == nil {
				t.Errorf("decoded a patch that hides invalid operations: %s", input)
			}
			requireUnionJSON(t, patch, original)
		})
	}
	var patch PatchHooksNameSettingsJSONBody
	decodeHookSettingsPatch(t, &patch, `{"edit":{"remove":["old"],"remove":[]}}`)
	edit, err := patch.AsPatchHooksNameSettingsJSONBody1()
	if err != nil || edit.Edit.Remove == nil || len(*edit.Edit.Remove) != 0 {
		t.Fatalf("valid repeated remove = %+v, %v", edit, err)
	}
}

func TestHookSettingsRepeatedSettingsMatchTypedMap(t *testing.T) {
	for _, input := range []string{
		`{"settings":{"a":9007199254740993,"shared":{"old":true}},"settings":{"b":2,"shared":{"new":true}}}`,
		`{"settings":{"old":1},"settings":null,"settings":{"new":2}}`,
		`{"settings":{"old":1},"settings":null}`,
	} {
		want := decodeVariant[PatchHooksNameSettingsJSONBody0](t, input)
		patch := decodeVariant[PatchHooksNameSettingsJSONBody](t, input)
		got, err := patch.AsPatchHooksNameSettingsJSONBody0()
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("settings projection for %s = %+v, %v, want %+v", input, got, err, want)
		}
		encoded, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		requireUnionJSON(t, patch, string(encoded))
	}
}

func TestHookSettingsMergeRejectsInvalidStoredOperations(t *testing.T) {
	for _, tc := range []struct{ input, update, original string }{
		{`{"edit":{"remove":["x"]},"edit":{"set":{"x":1}}}`, `{"edit":{"set":{"other":2}}}`, `{"edit":{"remove":["x"],"set":{"x":1}}}`},
		{`{"edit":{"set":{"x":1}},"edit":{"remove":["x"]}}`, `{"edit":{}}`, `{"edit":{"remove":["x"],"set":{"x":1}}}`},
		{`{"edit":{"set":[1]}}`, `{"edit":{}}`, `{"edit":{"set":[1]}}`},
		{`{"edit":{"remove":[null]}}`, `{"edit":{}}`, `{"edit":{"remove":[null]}}`},
		{`{"edit":{"remove":[null],"set":[1]}}`, `{"edit":{}}`, `{"edit":{"remove":[null],"set":[1]}}`},
	} {
		t.Run(tc.input, func(t *testing.T) {
			patch := decodeVariant[PatchHooksNameSettingsJSONBody](t, tc.input)
			update := decodeVariant[PatchHooksNameSettingsJSONBody1](t, tc.update)
			if err := patch.MergePatchHooksNameSettingsJSONBody1(update); err == nil {
				t.Errorf("merged %s into invalid edit %s", tc.update, tc.input)
			}
			requireUnionJSON(t, patch, tc.original)
		})
	}
}

func TestHookSettingsRepeatedEditsPreserveOperations(t *testing.T) {
	for _, input := range []string{
		`{"edit":{"remove":["old"]},"edit":{"set":{"new":1}}}`,
		`{"edit":{"remove":["old"]},"edit":null,"edit":{"set":{"new":1}}}`,
		`{"edit":{"set":{"a":1}},"edit":null,"edit":{"remove":["old"]}}`,
		`{"edit":{"set":{"a":1},"remove":["old"]},"edit":null}`,
		`{"edit":{"set":{"a":1},"remove":["old"]},"edit":{"set":{"b":2}}}`,
		`{"edit":{"remove":["old"]},"edit":{"remove":[]},"edit":{}}`,
		`{"edit":{"remove":["old"]},"edit":{"remove":["last"]},"edit":{"set":{"a":1}}}`,
		`{"edit":{"remove":["old"]},"edit":{"remove":null},"edit":{"set":{"a":1}}}`,
	} {
		want := decodeVariant[PatchHooksNameSettingsJSONBody1](t, input)
		patch := decodeVariant[PatchHooksNameSettingsJSONBody](t, input)
		got, err := patch.AsPatchHooksNameSettingsJSONBody1()
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("edit projection for %s = %+v, %v, want %+v", input, got, err, want)
		}
		if err := patch.MergePatchHooksNameSettingsJSONBody1(PatchHooksNameSettingsJSONBody1{}); err != nil {
			t.Fatal(err)
		}
		expected, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		requireUnionJSON(t, patch, string(expected))
	}
}

type changingRemovalList struct{ calls int }

func (r *changingRemovalList) MarshalJSON() ([]byte, error) {
	r.calls++
	if r.calls == 1 {
		return []byte(`["old"]`), nil
	}
	return []byte(`[]`), nil
}

func TestHookSettingsMergeEncodesStoredRemoveOnce(t *testing.T) {
	for _, tc := range []struct{ update, want string }{
		{`{"edit":{"remove":["new"]}}`, `{"edit":{"remove":["old","new"]}}`},
		{`{"edit":{}}`, `{"edit":{"remove":["old"]}}`},
	} {
		var patch PatchHooksNameSettingsJSONBody
		remove := new(changingRemovalList)
		patch.Set("edit", map[string]any{"remove": remove})
		update := decodeVariant[PatchHooksNameSettingsJSONBody1](t, tc.update)
		if err := patch.MergePatchHooksNameSettingsJSONBody1(update); err != nil {
			t.Fatal(err)
		}
		if remove.calls != 1 {
			t.Errorf("merge of %s encoded remove %d times", tc.update, remove.calls)
		}
		requireUnionJSON(t, patch, tc.want)
	}
}

func TestHookSettingsMergeRejectsUnencodableEditExtension(t *testing.T) {
	var patch PatchHooksNameSettingsJSONBody
	extra := make(chan int)
	patch.Set("edit", map[string]any{"extra": extra})
	if err := patch.MergePatchHooksNameSettingsJSONBody1(PatchHooksNameSettingsJSONBody1{}); err == nil {
		t.Error("empty edit accepted an unencodable edit extension")
	}
	want := map[string]any{"edit": map[string]any{"extra": extra}}
	if !reflect.DeepEqual(patch.AdditionalProperties, want) {
		t.Errorf("failed merge changed patch to %#v", patch.AdditionalProperties)
	}
}

func TestHookSettingsMergeRejectsUnencodableStoredSet(t *testing.T) {
	for _, invalid := range []any{json.Number("invalid"), map[string]any{"nested": make(chan int)}} {
		var patch PatchHooksNameSettingsJSONBody
		set := map[string]any{"bad": invalid}
		patch.Set("edit", map[string]any{"set": set})
		before := map[string]any{"edit": map[string]any{"set": map[string]any{"bad": invalid}}}
		if err := patch.MergePatchHooksNameSettingsJSONBody1(PatchHooksNameSettingsJSONBody1{}); err == nil {
			t.Errorf("empty edit accepted unencodable set value %v", invalid)
		}
		if !reflect.DeepEqual(patch.AdditionalProperties, before) {
			t.Errorf("failed merge changed patch to %#v", patch.AdditionalProperties)
		}
	}
}

func TestHookSettingsRepairRemoveKeepsRepeatedSets(t *testing.T) {
	for _, input := range []string{
		`{"edit":{"set":{"a":1},"set":{"b":2},"remove":[null]}}`,
		`{"edit":{"remove":[null],"set":{"a":1},"set":{"b":2}}}`,
	} {
		patch := decodeVariant[PatchHooksNameSettingsJSONBody](t, input)
		if _, err := patch.AsPatchHooksNameSettingsJSONBody1(); err == nil {
			t.Fatal("projection accepted a null removal")
		}
		patch.AdditionalProperties["edit"].(map[string]any)["remove"] = []string{"old"}
		requireUnionJSON(t, patch, `{"edit":{"remove":["old"],"set":{"a":1,"b":2}}}`)
	}
}

func TestHookSettingsMalformedSetRemainsRepairable(t *testing.T) {
	for _, input := range []string{
		`{"edit":{"set":[1]}}`,
		`{"edit":{"remove":["old"],"set":"bad"}}`,
		`{"edit":{"remove":[null],"set":[1]}}`,
	} {
		patch := decodeVariant[PatchHooksNameSettingsJSONBody](t, input)
		requireUnionJSON(t, patch, input)
		edit := patch.AdditionalProperties["edit"].(map[string]any)
		delete(edit, "remove")
		if _, err := patch.AsPatchHooksNameSettingsJSONBody1(); err == nil {
			t.Fatal("projection accepted a malformed set")
		}
		edit["set"] = map[string]any{"fixed": true}
		got, err := patch.AsPatchHooksNameSettingsJSONBody1()
		if err != nil || got.Edit.Set == nil || (*got.Edit.Set)["fixed"] != true {
			t.Fatalf("projection after repair = %+v, %v", got, err)
		}
	}
}

func TestHookMergeValidatesRawEditBeforeCollapsingDuplicates(t *testing.T) {
	var patch PatchHooksNameSettingsJSONBody
	raw := json.RawMessage(`{"remove":[null],"remove":[]}`)
	patch.Set("edit", raw)
	var update PatchHooksNameSettingsJSONBody1
	update.Edit.Set = &map[string]any{"new": true}
	if err := patch.MergePatchHooksNameSettingsJSONBody1(update); err == nil {
		t.Fatal("merge accepted a masked null removal")
	}
	requireUnionJSON(t, patch, `{"edit":{"remove":[null],"remove":[]}}`)
}

func TestHookMergePreservesRepeatedRawSets(t *testing.T) {
	const edit = `{"set":{"old":1},"set":null,"set":{"a":9007199254740993,"shared":{"old":true}},"set":{"b":2,"shared":{"new":true}},"SET":{"ignored":1},"extra":true}`
	const input = `{"edit":` + edit + `}`
	var raw PatchHooksNameSettingsJSONBody
	raw.Set("edit", json.RawMessage(edit))
	for _, patch := range []PatchHooksNameSettingsJSONBody{
		raw,
		decodeVariant[PatchHooksNameSettingsJSONBody](t, input),
		{union: json.RawMessage(input)},
	} {
		var update PatchHooksNameSettingsJSONBody1
		update.Edit.Set = &map[string]any{"c": true}
		if err := patch.MergePatchHooksNameSettingsJSONBody1(update); err != nil {
			t.Fatal(err)
		}
		requireUnionJSON(t, patch, `{"edit":{"SET":{"ignored":1},"extra":true,"set":{"a":9007199254740993,"b":2,"c":true,"shared":{"new":true}}}}`)
	}
}
