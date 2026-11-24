package busbar

import "testing"

func TestHookSettingsProjectionsKeepCaseAliases(t *testing.T) {
	var patch PatchHooksNameSettingsJSONBody
	decodeHookSettingsPatch(t, &patch, `{"Settings":{"case":"upper","shared":"upper"},"settings":{"shared":"lower"},"EDIT":{"set":{"limit":9007199254740993}}}`)
	patch.Set("x-extension", make(chan int))

	settings, err := patch.AsPatchHooksNameSettingsJSONBody0()
	if err != nil || settings.Settings["case"] != "upper" || settings.Settings["shared"] != "lower" {
		t.Fatalf("projecting case variants: %#v, %v", settings, err)
	}
	edit, err := patch.AsPatchHooksNameSettingsJSONBody1()
	if err != nil || edit.Edit.Set == nil {
		t.Fatalf("projecting EDIT: %#v, %v", edit, err)
	}
	requireExactGenericNumber(t, (*edit.Edit.Set)["limit"], "9007199254740993")
}
