package busbar

import (
	"encoding/json"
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
