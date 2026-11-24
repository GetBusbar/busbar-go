package busbar

import (
	"encoding/json"
	"testing"
)

func TestHookSettingsPatchUsesCurrentAdditionalProperties(t *testing.T) {
	var patch PatchHooksNameSettingsJSONBody
	requireUnionJSON(t, patch, `{}`)
	if _, err := patch.AsPatchHooksNameSettingsJSONBody0(); err == nil {
		t.Fatal("zero value unexpectedly projected as a decoded object")
	}

	decodeHookSettingsPatch(t, &patch, `{"settings":{"old":true},"x-extension":18446744073709551615}`)
	n, _ := patch.Get("x-extension")
	requireExactGenericNumber(t, n, "18446744073709551615")
	patch.AdditionalProperties["settings"] = map[string]any{"n": json.Number("9007199254740993")}
	patch.Set("edit", map[string]any{"set": map[string]any{"n": json.Number("18446744073709551615")}})
	settings, err := patch.AsPatchHooksNameSettingsJSONBody0()
	if err != nil {
		t.Fatal(err)
	}
	requireExactGenericNumber(t, settings.Settings["n"], "9007199254740993")
	edit, err := patch.AsPatchHooksNameSettingsJSONBody1()
	if err != nil || edit.Edit.Set == nil {
		t.Fatalf("projecting current edit: %#v, %v", edit, err)
	}
	requireExactGenericNumber(t, (*edit.Edit.Set)["n"], "18446744073709551615")

	delete(patch.AdditionalProperties, "settings")
	delete(patch.AdditionalProperties, "edit")
	delete(patch.AdditionalProperties, "x-extension")
	settings, err = patch.AsPatchHooksNameSettingsJSONBody0()
	if err != nil || settings.Settings != nil || settings.Edit != nil {
		t.Fatalf("deleted fields reappeared in projection: %#v, %v", settings, err)
	}
	requireUnionJSON(t, patch, `{}`)
}

func TestHookSettingsProjectionsIgnoreUnrelatedExtensions(t *testing.T) {
	var patch PatchHooksNameSettingsJSONBody
	decodeHookSettingsPatch(t, &patch, `{"edit":{"set":{"limit":18446744073709551615}},"settings":{"mode":"old"}}`)
	patch.Set("x-extension", make(chan int))
	settings, err := patch.AsPatchHooksNameSettingsJSONBody0()
	if err != nil || settings.Edit == nil || settings.Edit.Set == nil {
		t.Fatalf("projecting settings: %#v, %v", settings, err)
	}
	requireExactGenericNumber(t, (*settings.Edit.Set)["limit"], "18446744073709551615")
	settings.Settings["mode"] = "changed"
	edit, err := patch.AsPatchHooksNameSettingsJSONBody1()
	if err != nil || edit.Settings == nil || (*edit.Settings)["mode"] != "old" {
		t.Fatalf("projecting edit: %#v, %v", edit, err)
	}
	patch.Set("settings", make(chan int))
	if _, err := patch.AsPatchHooksNameSettingsJSONBody1(); err == nil {
		t.Fatal("invalid declared settings unexpectedly projected")
	}
}

func TestHookSettingsPatchDecodeReplacesObject(t *testing.T) {
	var patch PatchHooksNameSettingsJSONBody
	decodeHookSettingsPatch(t, &patch, `{"settings":{"old":true}}`)
	decodeHookSettingsPatch(t, &patch, `{}`)
	if patch.AdditionalProperties == nil || len(patch.AdditionalProperties) != 0 {
		t.Fatalf("empty object stored as %#v", patch.AdditionalProperties)
	}
	if _, err := patch.AsPatchHooksNameSettingsJSONBody0(); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, patch, `{}`)

	decodeHookSettingsPatch(t, &patch, `{"edit":{}}`)
	decodeHookSettingsPatch(t, &patch, `null`)
	if patch.AdditionalProperties != nil {
		t.Fatalf("null retained object fields: %#v", patch.AdditionalProperties)
	}
	requireUnionJSON(t, patch, `null`)
	if _, err := patch.AsPatchHooksNameSettingsJSONBody1(); err != nil {
		t.Fatal(err)
	}
	patch.Set("x-extension", true)
	requireUnionJSON(t, patch, `{"x-extension":true}`)

	decodeHookSettingsPatch(t, &patch, `{"settings":{}}`)
	if err := json.Unmarshal([]byte(`[]`), &patch); err == nil {
		t.Fatal("array decoded as a hook settings object")
	}
	requireUnionJSON(t, patch, `{"settings":{}}`)
}

func TestHookSettingsPatchFromReplacesArm(t *testing.T) {
	var patch PatchHooksNameSettingsJSONBody
	decodeHookSettingsPatch(t, &patch, `{"edit":{"remove":["old"]},"x-extension":18446744073709551615}`)
	settings := PatchHooksNameSettingsJSONBody0{Settings: map[string]any{"n": json.Number("9007199254740993")}}
	if err := patch.FromPatchHooksNameSettingsJSONBody0(settings); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, patch, `{"settings":{"n":9007199254740993},"x-extension":18446744073709551615}`)

	var edit PatchHooksNameSettingsJSONBody1
	edit.Edit.Remove = &[]string{"obsolete"}
	if err := patch.FromPatchHooksNameSettingsJSONBody1(edit); err != nil {
		t.Fatal(err)
	}
	const expected = `{"edit":{"remove":["obsolete"]},"x-extension":18446744073709551615}`
	requireUnionJSON(t, patch, expected)

	settings.Settings["n"] = json.Number("invalid")
	if err := patch.FromPatchHooksNameSettingsJSONBody0(settings); err == nil {
		t.Fatal("expected invalid number error")
	}
	requireUnionJSON(t, patch, expected)
}

func TestHookSettingsPatchMergeUsesCurrentObject(t *testing.T) {
	var patch PatchHooksNameSettingsJSONBody
	decodeHookSettingsPatch(t, &patch, `null`)
	settings := PatchHooksNameSettingsJSONBody0{Settings: map[string]any{"n": json.Number("9007199254740993")}}
	if err := patch.MergePatchHooksNameSettingsJSONBody0(settings); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, patch, `{"settings":{"n":9007199254740993}}`)

	patch.AdditionalProperties["settings"].(map[string]any)["direct"] = true
	patch.Set("x-extension", true)
	var edit PatchHooksNameSettingsJSONBody1
	edit.Edit.Set = &map[string]any{"usable": true}
	if err := patch.MergePatchHooksNameSettingsJSONBody1(edit); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, patch, `{"edit":{"set":{"usable":true}},"settings":{"direct":true,"n":9007199254740993},"x-extension":true}`)

	settings.Settings = map[string]any{"n": nil}
	if err := patch.MergePatchHooksNameSettingsJSONBody0(settings); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, patch, `{"edit":{"set":{"usable":true}},"settings":{"n":null},"x-extension":true}`)
}

func TestHookSettingsPatchMergeReplacesSetValues(t *testing.T) {
	var patch PatchHooksNameSettingsJSONBody
	decodeHookSettingsPatch(t, &patch, `{"edit":{"remove":["retired"],"set":{"array":{},"keep":18446744073709551615,"nil":{},"object":{"stale":true},"scalar":{}}}}`)
	var edit PatchHooksNameSettingsJSONBody1
	edit.Edit.Set = &map[string]any{
		"array":  []any{json.Number("9007199254740993")},
		"nil":    nil,
		"object": map[string]any{"fresh": true},
		"scalar": false,
	}
	if err := patch.MergePatchHooksNameSettingsJSONBody1(edit); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, patch, `{"edit":{"remove":["retired"],"set":{"array":[9007199254740993],"keep":18446744073709551615,"nil":null,"object":{"fresh":true},"scalar":false}}}`)
}

func TestExactAdjustmentDeltaMergeReplacesScalar(t *testing.T) {
	var delta ExactAdjustReq_Delta_AdditionalProperties
	const number = "18446744073709551615"
	if err := delta.MergeExactAdjustReqDelta1(json.Number(number)); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, delta, number)
	if err := delta.FromExactAdjustReqDelta1(json.Number("invalid")); err == nil {
		t.Fatal("expected invalid number error")
	}
	requireUnionJSON(t, delta, number)
	if err := delta.MergeExactAdjustReqDelta0("2.5"); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, delta, `"2.5"`)
	if err := delta.MergeExactAdjustReqDelta1(json.Number(number)); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, delta, number)
}

func TestAuditRecipeMergeChangesRootValue(t *testing.T) {
	var value AuditRecipeValue
	if err := value.MergeAuditRecipeScalar("scalar"); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, value, `"scalar"`)

	var element AuditRecipeElement
	if err := element.FromAuditRecipeScalar("old"); err != nil {
		t.Fatal(err)
	}
	if err := element.MergeAuditRecipeElement1(AuditRecipeElement1{"new": "text"}); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, element, `{"new":"text"}`)
	if err := value.MergeAuditRecipeValue1([]AuditRecipeElement{element}); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, value, `[{"new":"text"}]`)
	if err := value.MergeAuditRecipeValue1([]AuditRecipeElement{}); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, value, `[]`)
	if err := value.MergeAuditRecipeValue1(nil); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, value, `null`)
}

func TestUnionMergePreservesArrayIndexOverlay(t *testing.T) {
	var store PutConfigSettingsJSONBody_0_Store
	if err := store.FromPutConfigSettingsJSONBody0Store1([]any{json.Number("18446744073709551615"), false}); err != nil {
		t.Fatal(err)
	}
	if err := store.MergePutConfigSettingsJSONBody0Store0(PutConfigSettingsJSONBody0Store0{"1": true}); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, store, `[18446744073709551615,true]`)
}

func TestUnionMergeFailurePreservesPreviousValue(t *testing.T) {
	for _, previous := range []string{`{"incomplete":`, `{} {}`, `"one" "two"`, `[] null`} {
		var value AuditRecipeElement
		if err := value.UnmarshalJSON([]byte(previous)); err != nil {
			t.Fatal(err)
		}
		if err := value.MergeAuditRecipeElement1(AuditRecipeElement1{"new": "text"}); err == nil {
			t.Errorf("object patch accepted invalid input %q", previous)
		}
		if err := value.MergeAuditRecipeScalar("new"); err == nil {
			t.Errorf("scalar patch accepted invalid input %q", previous)
		}
		if string(value.union) != previous {
			t.Errorf("failed merges changed %q to %q", previous, value.union)
		}
	}
}

func TestUnionUnmarshalKeepsOriginalCopy(t *testing.T) {
	const originalJSON = `"original"`
	const replacementJSON = `"new"`
	var original AuditRecipeElement
	if err := json.Unmarshal([]byte(originalJSON), &original); err != nil {
		t.Fatal(err)
	}
	updated := original
	if err := json.Unmarshal([]byte(replacementJSON), &updated); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, original, originalJSON)
	requireUnionJSON(t, updated, replacementJSON)
}

func TestUnionMarshalJSONReturnsOwnedBytes(t *testing.T) {
	const input = " 18446744073709551615 "
	var value AuditRecipeElement
	if err := value.UnmarshalJSON([]byte(input)); err != nil {
		t.Fatal(err)
	}
	encoded, err := value.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != input {
		t.Fatalf("direct marshal produced %q, want %q", encoded, input)
	}
	if &encoded[0] == &value.union[0] {
		t.Fatal("direct marshal shares the union's backing array")
	}
}

func TestHookSettingsPatchMarshalJSONReturnsOwnedNull(t *testing.T) {
	var patch PatchHooksNameSettingsJSONBody
	decodeHookSettingsPatch(t, &patch, "null")
	encoded, err := patch.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != "null" {
		t.Fatalf("direct marshal produced %q, want null", encoded)
	}
	if &encoded[0] == &patch.union[0] {
		t.Fatal("direct marshal shares the patch's backing array")
	}
}

func TestUnionDirectUnmarshalEmptyInput(t *testing.T) {
	for _, input := range [][]byte{nil, {}} {
		var zero AuditRecipeElement
		if err := zero.UnmarshalJSON(input); err != nil {
			t.Fatal(err)
		}
		requireUnionJSON(t, zero, `null`)

		var initialized AuditRecipeElement
		if err := json.Unmarshal([]byte(`"original"`), &initialized); err != nil {
			t.Fatal(err)
		}
		if err := initialized.UnmarshalJSON(input); err != nil {
			t.Fatal(err)
		}
		encoded, err := initialized.MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		if encoded == nil || len(encoded) != 0 {
			t.Fatalf("direct marshal produced %#v, want non-nil empty bytes", encoded)
		}
	}
}

func decodeHookSettingsPatch(t *testing.T, patch *PatchHooksNameSettingsJSONBody, input string) {
	t.Helper()
	if err := json.Unmarshal([]byte(input), patch); err != nil {
		t.Fatal(err)
	}
}

func requireUnionJSON(t *testing.T, value any, expected string) {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != expected {
		t.Fatalf("encoded JSON = %s, want %s", b, expected)
	}
}
