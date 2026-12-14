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
