package busbar

import "testing"

// This fixture follows the wire response emitted by Admin::info in Engine
// 1.6.0 at 9e99db22c8c1e9d02b099f3660a2f9749e42fe30.
const engineInfoBody = `{"version":"1.6.0","api_revision":1,"build":{"auth_modules":["keys"],"hook_plugins":[],"weighted_floor":true},"incarnation":"0123456789abcdef0123456789abcdef","started_at_ms":1793836800123,"config_generation":42,"config_digest":null,"warnings":[{"code":"overlay_ignored","message":"booted with --config-only: the persisted config overlay was not merged; a later reload or apply re-merges it","since_ms":1793836800123}],"readiness":{"ready":true,"reasons":[]},"crypto":{"validated_mode":false,"validation":null}}`

func TestEngine160InfoResponse(t *testing.T) {
	response, err := ParseGetInfoResponse(finalSchemaResponse(engineInfoBody))
	if err != nil || response.JSON200 == nil {
		t.Fatalf("decode Engine info: %v", err)
	}
	var info *InfoView = response.JSON200
	if info.Version != "1.6.0" || info.ApiRevision != 1 ||
		info.ConfigGeneration != 42 || info.ConfigDigest != nil ||
		info.Incarnation == nil || *info.Incarnation != "0123456789abcdef0123456789abcdef" ||
		info.StartedAtMs == nil || *info.StartedAtMs != 1793836800123 {
		t.Fatalf("unexpected Engine identity: %+v", info)
	}
	if !info.Build.WeightedFloor || len(info.Build.AuthModules) != 1 || info.Build.AuthModules[0] != "keys" ||
		info.Build.HookPlugins == nil || len(info.Build.HookPlugins) != 0 {
		t.Fatalf("unexpected Engine build: %+v", info.Build)
	}
	if len(info.Warnings) != 1 || info.Warnings[0].Code != "overlay_ignored" ||
		info.Warnings[0].Message == "" || info.Warnings[0].SinceMs != *info.StartedAtMs ||
		!info.Readiness.Ready || info.Readiness.Reasons == nil || len(info.Readiness.Reasons) != 0 ||
		info.Crypto.ValidatedMode || info.Crypto.Validation != nil {
		t.Fatalf("unexpected Engine status: %+v", info)
	}
}
