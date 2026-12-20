package busbar

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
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

func TestHookSettingsPatchFromRejectsConflictingModes(t *testing.T) {
	var patch PatchHooksNameSettingsJSONBody
	const original = `{"settings":{"old":true},"x-extension":true}`
	decodeHookSettingsPatch(t, &patch, original)

	var edit PatchHooksNameSettingsJSONBody1
	edit.Edit.Remove = &[]string{"old"}
	settings := PatchHooksNameSettingsJSONBody0{Settings: map[string]any{"new": true}, Edit: &edit.Edit}
	if err := patch.FromPatchHooksNameSettingsJSONBody0(settings); err == nil {
		t.Fatal("accepted a settings replacement with an edit")
	}
	requireUnionJSON(t, patch, original)

	decodeHookSettingsPatch(t, &patch, `null`)
	edit.Settings = &settings.Settings
	if err := patch.FromPatchHooksNameSettingsJSONBody1(edit); err == nil {
		t.Fatal("accepted an edit with a settings replacement")
	}
	requireUnionJSON(t, patch, `null`)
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
	if err := patch.MergePatchHooksNameSettingsJSONBody1(edit); err == nil {
		t.Fatal("merged an edit into a settings replacement")
	}
	requireUnionJSON(t, patch, `{"settings":{"direct":true,"n":9007199254740993},"x-extension":true}`)

	settings.Settings = map[string]any{"n": nil}
	if err := patch.MergePatchHooksNameSettingsJSONBody0(settings); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, patch, `{"settings":{"n":null},"x-extension":true}`)
	if err := patch.FromPatchHooksNameSettingsJSONBody1(edit); err != nil {
		t.Fatal(err)
	}
	if err := patch.MergePatchHooksNameSettingsJSONBody0(settings); err == nil {
		t.Fatal("merged a settings replacement into an edit")
	}
	requireUnionJSON(t, patch, `{"edit":{"set":{"usable":true}},"x-extension":true}`)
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

func TestConfigSettingsUnionMergePreservesExactNumericTokens(t *testing.T) {
	var body PutConfigSettingsJSONBody
	var patch PutConfigSettingsJSONBody1
	patch.DocumentPatch.Set = &map[string]any{"/count": json.Number("9007199254.740993")}
	if err := body.MergePutConfigSettingsJSONBody1(patch); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, body, `{"document_patch":{"set":{"/count":9007199254.740993}}}`)
	patch.DocumentPatch.Set = &map[string]any{"/other": "2.5"}
	if err := body.MergePutConfigSettingsJSONBody1(patch); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, body, `{"document_patch":{"set":{"/count":9007199254.740993,"/other":"2.5"}}}`)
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

func TestAuditRecipeObjectMergeAfterNil(t *testing.T) {
	var element AuditRecipeElement
	if err := element.MergeAuditRecipeElement1(nil); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, element, `null`)
	if err := element.MergeAuditRecipeElement1(AuditRecipeElement1{"a": "ok"}); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, element, `{"a":"ok"}`)
}

func TestAuditRecipeObjectMergeValidatesStoredMembers(t *testing.T) {
	for _, input := range []string{`{"a":null}`, `{"a":null,"a":"ok"}`, `{"a":42}`} {
		element := decodeVariant[AuditRecipeElement](t, input)
		if err := element.MergeAuditRecipeElement1(AuditRecipeElement1{"b": "ok"}); err == nil {
			t.Errorf("merged into invalid recipe %s", input)
		}
		requireUnionJSON(t, element, input)
	}
	element := decodeVariant[AuditRecipeElement](t, `{"a":""}`)
	if err := element.MergeAuditRecipeElement1(AuditRecipeElement1{"b": "ok"}); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, element, `{"a":"","b":"ok"}`)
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

	// Out-of-range, non-numeric, and non-canonical index keys must fail rather than drop silently.
	for _, key := range []string{"2", "-1", "b", "01", "-"} {
		if err := store.MergePutConfigSettingsJSONBody0Store0(PutConfigSettingsJSONBody0Store0{key: true}); err == nil {
			t.Errorf("expected error merging invalid array overlay key %q, got nil", key)
		}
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

func TestAuditRecipeAccessorsRejectNull(t *testing.T) {
	var value AuditRecipeValue
	if err := json.Unmarshal([]byte("null"), &value); err != nil {
		t.Fatal(err)
	}
	if _, err := value.AsAuditRecipeScalar(); err == nil {
		t.Fatal("decoded null as a scalar")
	}
	if _, err := value.AsAuditRecipeValue1(); err == nil {
		t.Fatal("decoded null as an array")
	}
	var element AuditRecipeElement
	if err := json.Unmarshal([]byte("null"), &element); err != nil {
		t.Fatal(err)
	}
	if _, err := element.AsAuditRecipeScalar(); err == nil {
		t.Fatal("decoded a null element as a scalar")
	}
	if _, err := element.AsAuditRecipeElement1(); err == nil {
		t.Fatal("decoded a null element as an object")
	}
}

func TestAuditRecipeObjectRejectsNullMembers(t *testing.T) {
	var element AuditRecipeElement
	if err := json.Unmarshal([]byte(`{"name":"a","amount":null}`), &element); err != nil {
		t.Fatal(err)
	}
	if got, err := element.AsAuditRecipeElement1(); err == nil {
		t.Fatalf("decoded a null member as %q", got["amount"])
	}
	if err := json.Unmarshal([]byte(`{"name":"a","amount":""}`), &element); err != nil {
		t.Fatal(err)
	}
	if got, err := element.AsAuditRecipeElement1(); err != nil || got["amount"] != "" || got["name"] != "a" {
		t.Fatalf("empty member = (%v, %v)", got, err)
	}
}

func TestModuleSettingsMergeUsesWireModes(t *testing.T) {
	var patch PatchHooksNameSettingsJSONBody
	checkModuleSettingsMerge(t, &patch, patch.MergePatchHooksNameSettingsJSONBody0, patch.MergePatchHooksNameSettingsJSONBody1)
}

func checkModuleSettingsMerge[Replacement, Edit any](t *testing.T, patch json.Unmarshaler, replace func(Replacement) error, edit func(Edit) error) {
	t.Helper()
	var replacement Replacement
	if err := json.Unmarshal([]byte(`{"settings":{"other":true}}`), &replacement); err != nil {
		t.Fatal(err)
	}
	var edits Edit
	if err := json.Unmarshal([]byte(`{"edit":{"set":{"array":[1],"object":{"fresh":true},"options":null,"scalar":false}}}`), &edits); err != nil {
		t.Fatal(err)
	}

	const initial = `{"Settings":"extension","edit":{"remove":["obsolete"],"set":{"array":{},"keep":9007199254740993,"object":{"stale":true},"options":{"a":1},"scalar":{}}}}`
	if err := json.Unmarshal([]byte(initial), patch); err != nil {
		t.Fatal(err)
	}
	if err := replace(replacement); err == nil {
		t.Fatal("merged a replacement into an edit")
	}
	requireUnionJSON(t, patch, initial)
	if err := edit(edits); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, patch, `{"Settings":"extension","edit":{"remove":["obsolete"],"set":{"array":[1],"keep":9007199254740993,"object":{"fresh":true},"options":null,"scalar":false}}}`)

	const settings = `{"Edit":"extension","settings":{"existing":true}}`
	if err := json.Unmarshal([]byte(settings), patch); err != nil {
		t.Fatal(err)
	}
	if err := edit(edits); err == nil {
		t.Fatal("merged an edit into a replacement")
	}
	requireUnionJSON(t, patch, settings)

	checkSettingsEditMerge(t, patch, edit)
}

func checkSettingsEditMerge[Edit any](t *testing.T, patch json.Unmarshaler, merge func(Edit) error) {
	t.Helper()
	for _, tc := range []struct {
		name, initial, update, want string
		wantError                   bool
	}{
		{
			name:    "set cancels removal",
			initial: `{"edit":{"remove":["timeout"]}}`,
			update:  `{"edit":{"set":{"timeout":30}}}`,
			want:    `{"edit":{"set":{"timeout":30}}}`,
		},
		{
			name:    "remove cancels set",
			initial: `{"edit":{"set":{"timeout":30}}}`,
			update:  `{"edit":{"remove":["timeout"]}}`,
			want:    `{"edit":{"remove":["timeout"]}}`,
		},
		{
			name:    "removals stay ordered and unique",
			initial: `{"edit":{"remove":["first","timeout","second","first"],"set":{"keep":true,"drop":false}}}`,
			update:  `{"edit":{"set":{"timeout":30},"remove":["second","drop","last","drop"]}}`,
			want:    `{"edit":{"remove":["first","second","drop","last"],"set":{"keep":true,"timeout":30}}}`,
		},
		{
			name:      "overlap leaves prior edit unchanged",
			initial:   `{"edit":{"set":{"keep":true}}}`,
			update:    `{"edit":{"set":{"timeout":30},"remove":["timeout"]}}`,
			want:      `{"edit":{"set":{"keep":true}}}`,
			wantError: true,
		},
		{
			name:      "overlap rejected without prior edit",
			initial:   `{"extension":true}`,
			update:    `{"edit":{"set":{"timeout":30},"remove":["timeout"]}}`,
			want:      `{"extension":true}`,
			wantError: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := json.Unmarshal([]byte(tc.initial), patch); err != nil {
				t.Fatal(err)
			}
			var update Edit
			if err := json.Unmarshal([]byte(tc.update), &update); err != nil {
				t.Fatal(err)
			}
			err := merge(update)
			if tc.wantError {
				if err == nil || !strings.Contains(err.Error(), `cannot both set and remove "timeout"`) {
					t.Fatalf("expected settings overlap error, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			requireUnionJSON(t, patch, tc.want)
		})
	}
}

func TestModuleSettingsProjectionIgnoresCaseDistinctKeys(t *testing.T) {
	var patch PatchHooksNameSettingsJSONBody
	const input = `{"Edit":"metadata","Settings":"extension","settings":{"threshold":9007199254740993}}`
	if err := json.Unmarshal([]byte(input), &patch); err != nil {
		t.Fatal(err)
	}
	arm, err := patch.AsPatchHooksNameSettingsJSONBody0()
	if err != nil {
		t.Fatal(err)
	}
	requireExactGenericNumber(t, arm.Settings["threshold"], "9007199254740993")
	requireUnionJSON(t, patch, input)
}

func TestConfigSettingsMergePreservesValuesAndAddsNull(t *testing.T) {
	var body PutConfigSettingsJSONBody
	const initial = `{"document_patch":{"set":{"/keep":18446744073709551615,"/decimal":0.1234567890123456789,"/nested":{"old":true}}}}`
	if err := json.Unmarshal([]byte(initial), &body); err != nil {
		t.Fatal(err)
	}
	var patch PutConfigSettingsJSONBody1
	patch.DocumentPatch.Set = &map[string]any{"/a": nil, "/other": map[string]any{"new": false}}
	if err := body.MergePutConfigSettingsJSONBody1(patch); err != nil {
		t.Fatal(err)
	}
	const merged = `{"document_patch":{"set":{"/a":null,"/decimal":0.1234567890123456789,"/keep":18446744073709551615,"/nested":{"old":true},"/other":{"new":false}}}}`
	requireUnionJSON(t, body, merged)

	patch.DocumentPatch.Set = &map[string]any{"/bad": json.Number("invalid")}
	if err := body.MergePutConfigSettingsJSONBody1(patch); err == nil {
		t.Fatal("merged a patch with an invalid number")
	}
	if string(body.union) != merged {
		t.Fatalf("failed merge changed the union to %s", body.union)
	}
}

func TestConfigSettingsMergeRejectsOverlappingPaths(t *testing.T) {
	for _, tc := range []struct {
		name, initial, update, field, path string
	}{
		{"exact set and remove", `{"document_patch":{"set":{"/limits/max_inbound_concurrent":5}}}`, `{"document_patch":{"remove":["/limits/max_inbound_concurrent"]}}`, "document_patch", "/limits/max_inbound_concurrent"},
		{"ancestor and descendant sets", `{"document_patch":{"set":{"/limits/max_inbound_concurrent":5}}}`, `{"document_patch":{"set":{"/limits":{}}}}`, "document_patch", "/limits"},
		{"exact sets", `{"document_patch":{"set":{"/limits":{}}}}`, `{"document_patch":{"set":{"/limits":null}}}`, "document_patch", "/limits"},
		{"exact removals", `{"document_patch":{"remove":["/limits"]}}`, `{"document_patch":{"remove":["/limits"]}}`, "document_patch", "/limits"},
		{"overlap within set", "", `{"document_patch":{"set":{"/limits":{},"/limits/max_inbound_concurrent":5}}}`, "document_patch", "/limits"},
		{"overlap within remove", "", `{"document_patch":{"remove":["/limits/max_inbound_concurrent","/limits"]}}`, "document_patch", "/limits"},
		{"overlap within existing patch", `{"document_patch":{"set":{"/limits":{}},"remove":["/limits"]}}`, `{"document_patch":{}}`, "document_patch", "/limits"},
		{"providers overlap", `{"document_patch":{"remove":["/old"]},"providers_patch":{"set":{"/catalog~1entry":{}}}}`, `{"document_patch":{"remove":["/retired"]},"providers_patch":{"remove":["/catalog~1entry/key"]}}`, "providers_patch", "/catalog~1entry"},
		{"root overlaps descendants", `{"document_patch":{"remove":[""]}}`, `{"document_patch":{"set":{"/limits":{}}}}`, "document_patch", "/limits"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body PutConfigSettingsJSONBody
			if tc.initial != "" {
				if err := body.UnmarshalJSON([]byte(tc.initial)); err != nil {
					t.Fatal(err)
				}
			}
			var update PutConfigSettingsJSONBody1
			if err := json.Unmarshal([]byte(tc.update), &update); err != nil {
				t.Fatal(err)
			}
			err := body.MergePutConfigSettingsJSONBody1(update)
			if err == nil || !strings.Contains(err.Error(), "overlapping") ||
				!strings.Contains(err.Error(), tc.field) || !strings.Contains(err.Error(), tc.path) {
				t.Fatalf("expected overlap error for %s at %q, got %v", tc.field, tc.path, err)
			}
			if string(body.union) != tc.initial {
				t.Fatalf("failed merge changed the union to %s", body.union)
			}
		})
	}
}

func TestConfigSettingsMergeKeepsDisjointPatchOperations(t *testing.T) {
	var body PutConfigSettingsJSONBody
	const initial = `{"document_patch":{"set":{"/limits":{}},"remove":["/old"]},"providers_patch":{"remove":["/catalog~1entry"]}}`
	if err := body.UnmarshalJSON([]byte(initial)); err != nil {
		t.Fatal(err)
	}
	var update PutConfigSettingsJSONBody1
	const incoming = `{"document_patch":{"set":{"/limits_extra":5},"remove":["/retired"]},"providers_patch":{"set":{"/catalog/entry":true},"remove":["/unused"]}}`
	if err := json.Unmarshal([]byte(incoming), &update); err != nil {
		t.Fatal(err)
	}
	if err := body.MergePutConfigSettingsJSONBody1(update); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, body, `{"document_patch":{"remove":["/old","/retired"],"set":{"/limits":{},"/limits_extra":5}},"providers_patch":{"remove":["/catalog~1entry","/unused"],"set":{"/catalog/entry":true}}}`)
}

func TestConfigSettingsMergeCombinesResetPaths(t *testing.T) {
	var body PutConfigSettingsJSONBody
	const initial = `{"document_patch":{},"reset_document_paths":["/a"],"reset_providers_paths":["/p1"]}`
	if err := body.UnmarshalJSON([]byte(initial)); err != nil {
		t.Fatal(err)
	}
	var update PutConfigSettingsJSONBody1
	const incoming = `{"reset_document_paths":["/b","/a"],"reset_providers_paths":["/p2"]}`
	if err := json.Unmarshal([]byte(incoming), &update); err != nil {
		t.Fatal(err)
	}
	if err := body.MergePutConfigSettingsJSONBody1(update); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, body, `{"document_patch":{},"reset_document_paths":["/a","/b"],"reset_providers_paths":["/p1","/p2"]}`)
}

func TestConfigSettingsMergeRejectsCrossMode(t *testing.T) {
	var body PutConfigSettingsJSONBody
	for _, tc := range []struct {
		initial string
		merge   func() error
	}{
		{` { "document_patch": {} } `, func() error {
			return body.MergePutConfigSettingsJSONBody0(PutConfigSettingsJSONBody0{})
		}},
		{` { "listen": "127.0.0.1:8080" } `, func() error {
			return body.MergePutConfigSettingsJSONBody1(PutConfigSettingsJSONBody1{})
		}},
		{`{"document_patch":{},"listen":"127.0.0.1:8080"}`, func() error {
			return body.MergePutConfigSettingsJSONBody1(PutConfigSettingsJSONBody1{})
		}},
		{`{"instance_edit":{"kind":"plane","id":"routing","target_revision":"7","edit":{}}}`, func() error {
			return body.MergePutConfigSettingsJSONBody1(PutConfigSettingsJSONBody1{})
		}},
		{`{"document_patch":{}}`, func() error {
			return body.MergePutConfigSettingsJSONBody2(PutConfigSettingsJSONBody2{})
		}},
		{`null`, func() error {
			return body.MergePutConfigSettingsJSONBody1(PutConfigSettingsJSONBody1{})
		}},
	} {
		if err := body.UnmarshalJSON([]byte(tc.initial)); err != nil {
			t.Fatal(err)
		}
		if err := tc.merge(); err == nil {
			t.Errorf("merge unexpectedly accepted %s", tc.initial)
		}
		if string(body.union) != tc.initial {
			t.Errorf("failed merge changed %q to %q", tc.initial, body.union)
		}
	}
}

func TestLedgerRateHistoryPreservesExactDecimalStrings(t *testing.T) {
	const body = `{"class":"input","micro_per_unit":"18446744073709551615","nanos_per_unit":"18446744073709551615000.125"}`
	var rate RateHistoryRate
	if err := json.Unmarshal([]byte(body), &rate); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, rate, body)
}

func TestConfigSettingsMergeInstanceEdit(t *testing.T) {
	const target = `"id":"routing","kind":"plane","target_revision":"7"`
	wrap := func(target, edit string) string {
		return `{"instance_edit":{"edit":` + edit + `,` + target + `}}`
	}
	for _, tc := range []struct {
		name, initial, update, want string
	}{
		{"repeated sets", `{"set":{"a":9007199254740993,"shared":{"old":true}},"set":{"b":2,"shared":{"new":true}}}`, `{"set":{"c":3}}`, `{"set":{"a":9007199254740993,"b":2,"c":3,"shared":{"new":true}}}`},
		{"replace whole value", `{"set":{"key":{"old":true},"keep":9007199254740993}}`, `{"set":{"key":{"new":true}}}`, `{"set":{"keep":9007199254740993,"key":{"new":true}}}`},
		{"remove supersedes set", `{"set":{"key":true}}`, `{"remove":["key"]}`, `{"remove":["key"]}`},
		{"set supersedes remove", `{"remove":["key","other"]}`, `{"set":{"key":null}}`, `{"remove":["other"],"set":{"key":null}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body PutConfigSettingsJSONBody
			if err := json.Unmarshal([]byte(wrap(target, tc.initial)), &body); err != nil {
				t.Fatal(err)
			}
			var patch PutConfigSettingsJSONBody2
			if err := unmarshalJSONExact([]byte(wrap(target, tc.update)), &patch); err != nil {
				t.Fatal(err)
			}
			if err := body.MergePutConfigSettingsJSONBody2(patch); err != nil {
				t.Fatal(err)
			}
			requireUnionJSON(t, body, wrap(target, tc.want))
		})
	}

	for _, tc := range []struct{ field, before, after string }{
		{"kind", "plane", "hook"},
		{"id", "routing", "other"},
		{"target_revision", "7", "8"},
	} {
		t.Run("reject different "+tc.field, func(t *testing.T) {
			initial := wrap(target, `{"set":{"key":true}}`)
			var body PutConfigSettingsJSONBody
			if err := json.Unmarshal([]byte(initial), &body); err != nil {
				t.Fatal(err)
			}
			otherTarget := strings.Replace(target, strconv.Quote(tc.before), strconv.Quote(tc.after), 1)
			var patch PutConfigSettingsJSONBody2
			if err := json.Unmarshal([]byte(wrap(otherTarget, `{"remove":["key"]}`)), &patch); err != nil {
				t.Fatal(err)
			}
			if err := body.MergePutConfigSettingsJSONBody2(patch); err == nil || !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("expected mismatched %s error, got %v", tc.field, err)
			}
			requireUnionJSON(t, body, initial)
		})
	}
}

func TestConfigMergePreservesRepeatedPatchObjects(t *testing.T) {
	const initial = `{"document_patch":{"set":{"/x":1}},"document_patch":{"remove":["/y"]},"providers_patch":{"set":{"/p":9007199254740993}},"providers_patch":{"remove":["/q"]}}`
	body := decodeVariant[PutConfigSettingsJSONBody](t, initial)
	update := decodeVariant[PutConfigSettingsJSONBody1](t, `{"document_patch":{"set":{"/x":2}}}`)
	if err := body.MergePutConfigSettingsJSONBody1(update); err == nil || !strings.Contains(err.Error(), "overlapping") {
		t.Fatalf("expected overlap with first /x assignment, got %v", err)
	}
	if string(body.union) != initial {
		t.Fatalf("failed merge changed base: %s", body.union)
	}
	update = decodeVariant[PutConfigSettingsJSONBody1](t, `{"document_patch":{"set":{"/z":3}}}`)
	if err := body.MergePutConfigSettingsJSONBody1(update); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, body, `{"document_patch":{"remove":["/y"],"set":{"/x":1,"/z":3}},"providers_patch":{"remove":["/q"],"set":{"/p":9007199254740993}}}`)
}

func TestConfigMergeUsesProjectedDocumentOperations(t *testing.T) {
	for _, input := range []string{
		`{"document_patch":{"remove":["/a"],"remove":[]}}`,
		`{"document_patch":{"remove":["/a"]},"document_patch":{"remove":["/b"]},"providers_patch":{"remove":["/p"]},"providers_patch":{"remove":["/q"]}}`,
		`{"document_patch":{"set":{"/a":1},"set":null,"remove":["/b"],"remove":null},"providers_patch":{"set":{"/p":1},"remove":["/q"]},"providers_patch":{"set":null,"remove":null}}`,
		`{"document_patch":{"set":{"/a":1},"set":null,"set":{"/b":2},"set":{"/c":3}}}`,
	} {
		body := decodeVariant[PutConfigSettingsJSONBody](t, input)
		want, err := body.AsPutConfigSettingsJSONBody1()
		if err != nil {
			t.Fatal(err)
		}
		if err := body.MergePutConfigSettingsJSONBody1(PutConfigSettingsJSONBody1{}); err != nil {
			t.Fatalf("merge into %s: %v", input, err)
		}
		got, err := body.AsPutConfigSettingsJSONBody1()
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("empty merge changed projected operations for %s to %s (err %v)", input, body.union, err)
		}
	}
}

func TestInstanceMergeUsesProjectedEdit(t *testing.T) {
	const target = `"id":"routing","kind":"plane","target_revision":"7"`
	for _, input := range []string{
		`{"instance_edit":{` + target + `,"edit":{"set":{"a":1},"remove":["x"]},"edit":{"set":{"b":2},"remove":[]}}}`,
		`{"instance_edit":{` + target + `,"edit":{"set":{"a":1}}},"instance_edit":{` + target + `,"edit":{"set":{"b":2}}}}`,
	} {
		body := decodeVariant[PutConfigSettingsJSONBody](t, input)
		want, err := body.AsPutConfigSettingsJSONBody2()
		if err != nil {
			t.Fatal(err)
		}
		update := decodeVariant[PutConfigSettingsJSONBody2](t, `{"instance_edit":{`+target+`,"edit":{}}}`)
		if err := body.MergePutConfigSettingsJSONBody2(update); err != nil {
			t.Fatal(err)
		}
		got, err := body.AsPutConfigSettingsJSONBody2()
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("empty merge changed projected instance edit for %s to %s (err %v)", input, body.union, err)
		}
	}
}

func TestInstanceMergeRejectsConflictingTargets(t *testing.T) {
	const target = `"id":"routing","kind":"plane","target_revision":"7"`
	const last = `"instance_edit":{` + target + `,"edit":{}}`
	update := decodeVariant[PutConfigSettingsJSONBody2](t, `{`+last+`}`)
	for _, field := range []string{"id", "kind", "target_revision"} {
		other := strings.Replace(target, `"`+field+`":"`, `"`+field+`":"other-`, 1)
		for _, input := range []string{
			`{"instance_edit":{` + other + `,"edit":{"remove":["old"]}},` + last + `}`,
			`{"instance_edit":{"` + field + `":"other",` + target + `,"edit":{"remove":["old"]}}}`,
		} {
			body := decodeVariant[PutConfigSettingsJSONBody](t, input)
			if err := body.MergePutConfigSettingsJSONBody2(update); err == nil || !strings.Contains(err.Error(), field) {
				t.Errorf("expected conflicting %s error for %s, got %v", field, input, err)
			}
			if string(body.union) != input {
				t.Errorf("failed merge changed %s to %s", input, body.union)
			}
		}
	}
}

func TestDocumentMergeChecksStoredOverlapWithNullProviderOperations(t *testing.T) {
	const input = `{"document_patch":{},"providers_patch":{"set":{"/x":1},"remove":["/x"]}}`
	for _, member := range []string{"set", "remove"} {
		body := decodeVariant[PutConfigSettingsJSONBody](t, input)
		update := decodeVariant[PutConfigSettingsJSONBody1](t, `{"document_patch":{},"providers_patch":{}}`)
		if member == "set" {
			update.ProvidersPatch.Set = new(map[string]any)
		} else {
			update.ProvidersPatch.Remove = new([]string)
		}
		if err := body.MergePutConfigSettingsJSONBody1(update); err == nil || !strings.Contains(err.Error(), "overlapping") {
			t.Errorf("null %s update over stored overlap: %v", member, err)
		}
		requireUnionJSON(t, body, input)
	}
}

func TestDocumentMergeRejectsUndeclaredPatchMembers(t *testing.T) {
	for _, input := range []string{
		`{"document_patch":{"Remove":["/x"]}}`,
		`{"document_patch":{"unknown":null},"document_patch":{}}`,
		`{"document_patch":{},"providers_patch":{"SET":{}}}`,
		`{"document_patch":{},"providers_patch":{"extra":1},"providers_patch":null}`,
	} {
		body := decodeVariant[PutConfigSettingsJSONBody](t, input)
		if err := body.MergePutConfigSettingsJSONBody1(PutConfigSettingsJSONBody1{}); err == nil {
			t.Errorf("merge accepted %s", input)
		}
		if string(body.union) != input {
			t.Errorf("failed merge changed %s to %s", input, body.union)
		}
	}
}

func TestDocumentMergeValidatesEveryResetList(t *testing.T) {
	for _, field := range []string{"reset_document_paths", "reset_providers_paths"} {
		for _, invalid := range []string{`[null]`, `[1]`, `"bad"`} {
			input := `{"document_patch":{},"` + field + `":` + invalid + `,"` + field + `":[]}`
			body := decodeVariant[PutConfigSettingsJSONBody](t, input)
			if err := body.MergePutConfigSettingsJSONBody1(PutConfigSettingsJSONBody1{}); err == nil {
				t.Errorf("merge accepted %s", input)
			}
			if string(body.union) != input {
				t.Errorf("failed merge changed %s to %s", input, body.union)
			}
		}
	}
}
