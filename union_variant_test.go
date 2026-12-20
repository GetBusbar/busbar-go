package busbar

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

const (
	samplePayload    = `{"labels":{"a":"b"},"value":1}`
	histogramPayload = `{"buckets":[{"count":1,"le":"+Inf"}],"count":1,"labels":{},"sum":2}`
	appliedPayload   = `{"credential_recoverable":false,"effect":"applied","error":{"code":"mutation_applied","message":"cache refresh failed"},"operation":"key.rotate","recovery":"rotate_with_new_action","resource":"key:k1"}`
	refusedPayload   = `{"code":"BUSBAR-1000","error":{"code":"conflict","details":{},"message":"exists","reason":null,"request_id":"r","retryable":false}}`
	documentPayload  = `{"applied":true,"config_version":2,"configuration":{},"persisted":true}`
	settingsPayload  = `{"applied":true,"config_version":1,"settings":{}}`
	stampPayload     = `{"kind":"live","node":1}`
	breakPayload     = `{"kind":"break","node":1}`
)

func decodeVariant[T any](t *testing.T, input string) T {
	t.Helper()
	var value T
	if err := unmarshalJSONExact([]byte(input), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

const configInputLimitVariants = 68

// limitMethod returns a generated ConfigInputLimit method for one variant.
func limitMethod(t *testing.T, limit *ConfigInputLimit, prefix string, variant int) reflect.Value {
	t.Helper()
	method := reflect.ValueOf(limit).MethodByName(fmt.Sprintf("%sConfigInputLimit%d", prefix, variant))
	if !method.IsValid() {
		t.Fatalf("missing %sConfigInputLimit%d", prefix, variant)
	}
	return method
}

func callError(method reflect.Value, args ...reflect.Value) error {
	results := method.Call(args)
	err, _ := results[len(results)-1].Interface().(error)
	return err
}

func TestConfigInputLimitVariantsMergeAndProjectIndependently(t *testing.T) {
	if method := reflect.ValueOf(&ConfigInputLimit{}).MethodByName(fmt.Sprintf("AsConfigInputLimit%d", configInputLimitVariants)); method.IsValid() {
		t.Fatal("schema gained limit variants; update configInputLimitVariants")
	}
	for variant := range configInputLimitVariants {
		var limit ConfigInputLimit
		merge := limitMethod(t, &limit, "Merge", variant)
		value := reflect.New(merge.Type().In(0)).Elem()
		for pass, amount := range []uint64{10, 20} {
			for i := range value.NumField() {
				if field := value.Field(i); field.Kind() == reflect.Uint64 {
					field.SetUint(amount)
				}
			}
			// The first pass merges into an empty union, the second into the same variant.
			if err := callError(merge, value); err != nil {
				t.Fatalf("variant %d pass %d: %v", variant, pass, err)
			}
			projected := limitMethod(t, &limit, "As", variant).Call(nil)
			if err, _ := projected[1].Interface().(error); err != nil {
				t.Fatalf("variant %d pass %d: %v", variant, pass, err)
			}
			if !reflect.DeepEqual(projected[0].Interface(), value.Interface()) {
				t.Fatalf("variant %d pass %d: got %+v, want %+v", variant, pass, projected[0], value)
			}
		}
		before := string(limit.union)
		for other := range configInputLimitVariants {
			if other == variant {
				continue
			}
			if callError(limitMethod(t, &limit, "As", other)) == nil {
				t.Errorf("variant %d projected as variant %d", variant, other)
			}
			mergeOther := limitMethod(t, &limit, "Merge", other)
			if callError(mergeOther, reflect.Zero(mergeOther.Type().In(0))) == nil {
				t.Errorf("variant %d merged into variant %d", other, variant)
			}
		}
		if string(limit.union) != before {
			t.Fatalf("rejected merges changed variant %d to %s", variant, limit.union)
		}
	}
}

func TestConfigInputLimitMergePreservesCompanionFields(t *testing.T) {
	pool, downgrade := "p1", "small"
	var limit ConfigInputLimit
	if err := json.Unmarshal([]byte(`{}`), &limit); err != nil {
		t.Fatal(err)
	}
	if err := limit.MergeConfigInputLimit66(ConfigInputLimit66{Budget: 5, Per: "day", Pool: &pool}); err != nil {
		t.Fatal(err)
	}
	if err := limit.MergeConfigInputLimit66(ConfigInputLimit66{Budget: 9, Per: "day", DowngradeTo: &downgrade}); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, limit, `{"budget":9,"downgrade_to":"small","per":"day","pool":"p1"}`)
}

func TestConfigInputLimitMergeRejectsNullRequiredFields(t *testing.T) {
	for _, input := range []string{
		`{"requests":null,"requests":1,"per":"day"}`,
		`{"requests":1,"per":null,"per":"day"}`,
	} {
		limit := decodeVariant[ConfigInputLimit](t, input)
		if err := limit.MergeConfigInputLimit0(ConfigInputLimit0{Requests: 2, Per: "day"}); err == nil {
			t.Errorf("merge accepted %s", input)
		}
		if string(limit.union) != input {
			t.Errorf("failed merge changed %s to %s", input, limit.union)
		}
	}
}

func TestConfigInputLimitMergeRejectsMalformedCompanionFields(t *testing.T) {
	for _, fields := range []string{
		`"pool":42`, `"pool":42,"pool":"ok"`, `"downgrade_to":[]`, `"of":false`,
	} {
		input := `{"budget":1,"per":"day",` + fields + `}`
		limit := decodeVariant[ConfigInputLimit](t, input)
		if err := limit.MergeConfigInputLimit66(ConfigInputLimit66{Budget: 2, Per: "day"}); err == nil {
			t.Errorf("merge accepted %s", input)
		}
		if string(limit.union) != input {
			t.Errorf("failed merge changed %s to %s", input, limit.union)
		}
	}
}

func TestConfigRootMergeRejectsInvalidFields(t *testing.T) {
	for _, input := range []string{
		`{"Listen":"localhost"}`, `{"unknown":null}`, `{"admin_require_mtls":"true"}`,
		`{"tls":42}`, `{"tls":false,"tls":{}}`, `{"admin_tls":"bad"}`, `{"store":true}`,
		`{"advanced":1}`, `{"health":1}`, `{"limits":1}`, `{"routing":1}`, `{"security":1}`,
	} {
		body := decodeVariant[PutConfigSettingsJSONBody](t, input)
		if err := body.MergePutConfigSettingsJSONBody0(PutConfigSettingsJSONBody0{}); err == nil {
			t.Errorf("root merge accepted %s", input)
		}
		if string(body.union) != input {
			t.Errorf("failed merge changed %s to %s", input, body.union)
		}
	}
}

func TestConfigRootMergeRejectsInvalidSectionUpdate(t *testing.T) {
	const input = `{"tls":{"cert":"old"}}`
	body := decodeVariant[PutConfigSettingsJSONBody](t, input)
	update := decodeVariant[PutConfigSettingsJSONBody0](t, `{"tls":42}`)
	if err := body.MergePutConfigSettingsJSONBody0(update); err == nil {
		t.Error("merged a scalar TLS section")
	}
	requireUnionJSON(t, body, input)
}

func TestAuditEvidenceMergeChecksEveryNodeSeq(t *testing.T) {
	for _, kind := range []string{"live", "break"} {
		for _, seq := range []string{`"bad"`, `-1`, `1.5`, `18446744073709551616`, `"bad","node_seq":1`, `null`, `18446744073709551615`} {
			input := `{"kind":"` + kind + `","node_seq":` + seq + `}`
			view := decodeVariant[AuditEvidenceView](t, input)
			var err error
			if kind == "break" {
				err = view.MergeAuditBreakView(AuditBreakView{Kind: kind})
			} else {
				err = view.MergeAuditStampView(AuditStampView{Kind: kind})
			}
			if seq == "null" || seq == "18446744073709551615" {
				if err != nil || !strings.Contains(string(view.union), `"node_seq":`+seq) {
					t.Errorf("merge did not preserve %s: %s, %v", input, view.union, err)
				}
			} else if err == nil || string(view.union) != input {
				t.Errorf("expected atomic rejection of %s, got %s, %v", input, view.union, err)
			}
		}
	}
}

func TestConfigInputLimitAccessorRejectsMalformedVariant(t *testing.T) {
	for _, input := range []string{
		`null`, `{}`, `{"per":"day"}`, `{"requests":1}`, `{"requests":null,"per":"day"}`,
		`{"tokens":20,"per":"day"}`, `{"requests":1,"tokens":2,"per":"day"}`, `{"Requests":1,"per":"day"}`,
	} {
		limit := decodeVariant[ConfigInputLimit](t, input)
		if got, err := limit.AsConfigInputLimit0(); err == nil {
			t.Errorf("%s projected as a requests limit: %+v", input, got)
		}
	}
}

func TestConfigSettingsAccessorsRejectOtherModes(t *testing.T) {
	accessors := []func(PutConfigSettingsJSONBody) error{
		func(b PutConfigSettingsJSONBody) error { _, err := b.AsPutConfigSettingsJSONBody0(); return err },
		func(b PutConfigSettingsJSONBody) error { _, err := b.AsPutConfigSettingsJSONBody1(); return err },
		func(b PutConfigSettingsJSONBody) error { _, err := b.AsPutConfigSettingsJSONBody2(); return err },
	}
	for _, tc := range []struct {
		input string
		mode  int // -1 when no accessor may accept the payload
	}{
		{`{"listen":"127.0.0.1:8080","limits":null}`, 0},
		{`{"document_patch":{"set":{"/a":1}},"reset_document_paths":["/b"]}`, 1},
		{`{"instance_edit":{"kind":"plane","id":"routing","target_revision":"7","edit":{}}}`, 2},
		{`{"document_patch":{},"listen":"127.0.0.1:8080"}`, -1},
		{`{"document_patch":null}`, -1},
		{`null`, -1},
	} {
		body := decodeVariant[PutConfigSettingsJSONBody](t, tc.input)
		for mode, access := range accessors {
			if err := access(body); (err == nil) != (mode == tc.mode) {
				t.Errorf("%s as mode %d: %v", tc.input, mode, err)
			}
		}
	}
}

func TestConfigMutationAccessorsUseCompleteRequiredSets(t *testing.T) {
	for _, tc := range []struct {
		input              string
		settings, document bool
	}{
		{settingsPayload, true, false},
		{documentPayload, false, true},
		{`{"applied":true,"config_version":1,"settings":{},"persisted":true}`, true, false},
		{`{"applied":true,"config_version":1,"settings":{},"configuration":{}}`, true, false},
		{`{"applied":true,"config_version":1,"settings":{},"configuration":{},"persisted":"pending"}`, true, false},
		{`{"applied":true,"config_version":1,"settings":{},"configuration":{},"persisted":true}`, false, true},
		{`{"applied":true,"config_version":1,"settings":{},"configuration":{},"persisted":true,"note":null}`, true, false},
		{`{"applied":true,"config_version":1,"settings":{},"configuration":{},"persisted":true,"note":""}`, false, true},
		{`{"applied":true,"config_version":1,"configuration":{},"persisted":true,"note":null}`, false, false},
		{`{"applied":true,"config_version":1,"persisted":true}`, false, false},
	} {
		view := decodeVariant[ConfigSettingsMutationView](t, tc.input)
		if _, err := view.AsConfigSettingsView(); (err == nil) != tc.settings {
			t.Errorf("%s as settings: %v", tc.input, err)
		}
		if _, err := view.AsConfigDocumentMutationView(); (err == nil) != tc.document {
			t.Errorf("%s as document: %v", tc.input, err)
		}
	}
}

func TestMetricSeriesAccessorsAcceptNonFiniteValues(t *testing.T) {
	sample := decodeVariant[MetricFamily_Series_Item](t, `{"labels":{},"value":null}`)
	if got, err := sample.AsMetricSample(); err != nil || got.Value != nil {
		t.Errorf("null sample value = (%+v, %v)", got, err)
	}
	if _, err := sample.AsMetricHistogram(); err == nil {
		t.Error("sample projected as a histogram")
	}
	for _, input := range []string{
		`{"labels":{},"buckets":[{"le":"+Inf","count":null}],"sum":null,"count":3}`,
		`{"labels":{},"buckets":[],"sum":1,"count":null}`,
		`{"labels":{},"buckets":[],"sum":1,"count":1,"value":1,"name":null}`,
	} {
		histogram := decodeVariant[MetricFamily_Series_Item](t, input)
		if _, err := histogram.AsMetricHistogram(); err != nil {
			t.Errorf("%s: %v", input, err)
		}
		if _, err := histogram.AsMetricSample(); err == nil {
			t.Errorf("%s projected as a sample", input)
		}
	}
	for _, input := range []string{
		`{"labels":{}}`, `{"labels":{},"buckets":null,"sum":1,"count":1}`,
		`{"labels":{},"buckets":[],"count":1}`, `{"labels":{},"buckets":[],"sum":1}`,
		`{"value":1}`, `{"labels":null,"value":1}`,
		`{"buckets":[],"sum":1,"count":1}`, `{"labels":null,"buckets":[],"sum":1,"count":1}`,
	} {
		series := decodeVariant[MetricFamily_Series_Item](t, input)
		if _, err := series.AsMetricSample(); err == nil {
			t.Errorf("%s projected as a sample", input)
		}
		if _, err := series.AsMetricHistogram(); err == nil {
			t.Errorf("%s projected as a histogram", input)
		}
	}
}

func TestMetricSeriesAccessorsAcceptOverlappingVariants(t *testing.T) {
	for _, input := range []string{
		`{"labels":{},"buckets":[],"sum":1,"count":1,"value":1}`,
		`{"labels":{},"buckets":[],"sum":1,"count":1,"value":null}`,
	} {
		series := decodeVariant[MetricFamily_Series_Item](t, input)
		if _, err := series.AsMetricHistogram(); err != nil {
			t.Errorf("%s as histogram: %v", input, err)
		}
		if _, err := series.AsMetricSample(); err != nil {
			t.Errorf("%s as sample: %v", input, err)
		}
	}
}

func TestResponseUnionMergesStayWithinOneVariant(t *testing.T) {
	type union interface {
		json.Marshaler
		json.Unmarshaler
	}
	type arm struct {
		payload string
		merge   func(union) error
	}
	sample := arm{samplePayload, func(u union) error {
		return u.(*MetricFamily_Series_Item).MergeMetricSample(decodeVariant[MetricSample](t, samplePayload))
	}}
	histogram := arm{histogramPayload, func(u union) error {
		return u.(*MetricFamily_Series_Item).MergeMetricHistogram(decodeVariant[MetricHistogram](t, histogramPayload))
	}}
	stamp := arm{stampPayload, func(u union) error {
		return u.(*AuditEvidenceView).MergeAuditStampView(decodeVariant[AuditStampView](t, stampPayload))
	}}
	notice := arm{breakPayload, func(u union) error {
		return u.(*AuditEvidenceView).MergeAuditBreakView(decodeVariant[AuditBreakView](t, breakPayload))
	}}
	settings := arm{settingsPayload, func(u union) error {
		return u.(*ConfigSettingsMutationView).MergeConfigSettingsView(decodeVariant[ConfigSettingsView](t, settingsPayload))
	}}
	document := arm{documentPayload, func(u union) error {
		return u.(*ConfigSettingsMutationView).MergeConfigDocumentMutationView(decodeVariant[ConfigDocumentMutationView](t, documentPayload))
	}}
	none := arm{`{"binding":"none"}`, func(u union) error {
		return u.(*LibraryCredentialView).MergeLibraryCredentialView0(LibraryCredentialView0{Binding: "none"})
	}}
	inline := arm{`{"binding":"inline"}`, func(u union) error {
		return u.(*LibraryCredentialView).MergeLibraryCredentialView1(LibraryCredentialView1{Binding: "inline"})
	}}
	instance := arm{`{"binding":"instance","instance":"oidc"}`, func(u union) error {
		return u.(*LibraryCredentialView).MergeLibraryCredentialView2(LibraryCredentialView2{Binding: "instance", Instance: "oidc"})
	}}
	applied, refused := decodeVariant[MutationAppliedError](t, appliedPayload), decodeVariant[Error](t, refusedPayload)

	for _, tc := range []struct {
		name  string
		fresh func() union
		arms  []arm
	}{
		{"metric series", func() union { return new(MetricFamily_Series_Item) }, []arm{sample, histogram}},
		{"audit evidence", func() union { return new(AuditEvidenceView) }, []arm{stamp, notice}},
		{"config mutation", func() union { return new(ConfigSettingsMutationView) }, []arm{settings, document}},
		{"library credential", func() union { return new(LibraryCredentialView) }, []arm{none, inline, instance}},
		{"delete key", func() union { return new(DeleteKeysId409JSONResponseBody) }, []arm{
			{appliedPayload, func(u union) error {
				return u.(*DeleteKeysId409JSONResponseBody).MergeMutationAppliedError(applied)
			}},
			{refusedPayload, func(u union) error { return u.(*DeleteKeysId409JSONResponseBody).MergeError(refused) }},
		}},
		{"patch key", func() union { return new(PatchKeysId409JSONResponseBody) }, []arm{
			{appliedPayload, func(u union) error { return u.(*PatchKeysId409JSONResponseBody).MergeMutationAppliedError(applied) }},
			{refusedPayload, func(u union) error { return u.(*PatchKeysId409JSONResponseBody).MergeError(refused) }},
		}},
		{"rotate key", func() union { return new(PostKeysIdRotate409JSONResponseBody) }, []arm{
			{appliedPayload, func(u union) error {
				return u.(*PostKeysIdRotate409JSONResponseBody).MergeMutationAppliedError(applied)
			}},
			{refusedPayload, func(u union) error { return u.(*PostKeysIdRotate409JSONResponseBody).MergeError(refused) }},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for i, base := range tc.arms {
				for _, initial := range []string{"", "{}", "null", base.payload} {
					value := tc.fresh()
					if initial != "" {
						if err := json.Unmarshal([]byte(initial), value); err != nil {
							t.Fatal(err)
						}
					}
					if err := base.merge(value); err != nil {
						t.Errorf("arm %d into %q: %v", i, initial, err)
					}
				}
				for j, other := range tc.arms {
					if i == j {
						continue
					}
					value := tc.fresh()
					if err := json.Unmarshal([]byte(base.payload), value); err != nil {
						t.Fatal(err)
					}
					if err := other.merge(value); err == nil || !strings.Contains(err.Error(), "use From to switch variants") {
						t.Errorf("arm %d merged into arm %d: %v", j, i, err)
					}
					requireUnionJSON(t, value, base.payload)
				}
			}
		})
	}
}

func TestUnionMergeRejectsInvalidResult(t *testing.T) {
	value := decodeVariant[AuditEvidenceView](t, stampPayload)
	if err := value.MergeAuditStampView(AuditStampView{Kind: "break"}); err == nil {
		t.Fatal("merge turned a stamp into a break notice")
	}
	requireUnionJSON(t, value, stampPayload)
}

func TestMutationAppliedAccessorRejectsContradictions(t *testing.T) {
	var recoverable bool = decodeVariant[MutationAppliedError](t, appliedPayload).CredentialRecoverable
	if recoverable {
		t.Fatal("credential_recoverable decoded as true")
	}
	for _, tc := range []struct{ name, old, replacement string }{
		{"recoverable", `"credential_recoverable":false`, `"credential_recoverable":true`},
		{"recoverable string", `"credential_recoverable":false`, `"credential_recoverable":"false"`},
		{"recoverable null", `"credential_recoverable":false`, `"credential_recoverable":null`},
		{"effect", `"effect":"applied"`, `"effect":"rejected"`},
		{"error code", `"code":"mutation_applied"`, `"code":"conflict"`},
		{"error code null", `"code":"mutation_applied"`, `"code":null`},
		{"missing message", `,"message":"cache refresh failed"`, ``},
		{"null message", `"message":"cache refresh failed"`, `"message":null`},
		{"error shape", `{"code":"mutation_applied","message":"cache refresh failed"}`, `"mutation_applied"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := strings.Replace(appliedPayload, tc.old, tc.replacement, 1)
			if payload == appliedPayload {
				t.Fatal("fixture was not changed")
			}
			rotate := decodeVariant[PostKeysIdRotate409JSONResponseBody](t, payload)
			if got, err := rotate.AsMutationAppliedError(); err == nil {
				t.Errorf("accepted %s: %+v", payload, got)
			}
		})
	}
}

func TestUnionDiscriminatorsRejectNullAndEmpty(t *testing.T) {
	for _, kind := range []string{`null`, `""`, `7`} {
		evidence := decodeVariant[AuditEvidenceView](t, `{"kind":`+kind+`}`)
		if _, err := evidence.AsAuditStampView(); err == nil {
			t.Errorf("kind %s projected as a stamp", kind)
		}
		if _, err := evidence.AsAuditBreakView(); err == nil {
			t.Errorf("kind %s projected as a break notice", kind)
		}
	}
}

func TestHookPositionAccessorsValidateValue(t *testing.T) {
	for _, tc := range []struct {
		input           string
		word, placement bool
	}{
		{`"last"`, true, false},
		{`0`, false, true},
		{`3`, false, true},
		{`null`, false, false},
		{`"first"`, false, false},
		{`""`, false, false},
		{`-1`, false, false},
	} {
		position := decodeVariant[HookPosition](t, tc.input)
		if word, err := position.AsHookPositionWord(); (err == nil) != tc.word || tc.word && word != "last" {
			t.Errorf("%s as a word = (%q, %v)", tc.input, word, err)
		}
		if place, err := position.AsHookPosition1(); (err == nil) != tc.placement {
			t.Errorf("%s as a place = (%d, %v)", tc.input, place, err)
		}
	}
	if _, err := (HookPosition{}).AsHookPosition1(); err == nil {
		t.Error("zero-value position projected as place 0")
	}
}

func TestHookPositionMergeValidatesWordBeforeReplacingPosition(t *testing.T) {
	position := decodeVariant[HookPosition](t, `3`)
	for _, word := range []HookPositionWord{"first", ""} {
		if err := position.MergeHookPositionWord(word); err == nil {
			t.Errorf("merged invalid position word %q", word)
		}
		requireUnionJSON(t, position, `3`)
	}
	if err := position.MergeHookPositionWord(Last); err != nil {
		t.Fatal(err)
	}
	if got, err := position.AsHookPositionWord(); err != nil || got != Last {
		t.Fatalf("merged position = %q, %v", got, err)
	}
}

func TestVariantCheckFailsClosedWithoutRule(t *testing.T) {
	for _, tc := range [][2]string{{"UnknownUnion", "Arm"}, {"MetricFamily_Series_Item", "UnknownArm"}} {
		if err := validateUnionVariant(json.RawMessage(samplePayload), tc[0], tc[1]); err == nil {
			t.Errorf("%s.%s passed without a check", tc[0], tc[1])
		}
	}
}

func TestRootSettingsNullMembersFollowSectionSemantics(t *testing.T) {
	const staged = `{"member":"old","nested":{"member":"old"}}`
	const cleared = `{"member":null,"nested":{"member":null}}`
	for _, tc := range []struct {
		section string
		want    string
		direct  func() (json.Marshaler, error)
	}{
		{"advanced", staged, func() (json.Marshaler, error) {
			s := decodeVariant[PutConfigSettingsJSONBody_0_Advanced](t, staged)
			return &s, s.MergePutConfigSettingsJSONBody0Advanced0(decodeVariant[PutConfigSettingsJSONBody0Advanced0](t, cleared))
		}},
		{"health", staged, func() (json.Marshaler, error) {
			s := decodeVariant[PutConfigSettingsJSONBody_0_Health](t, staged)
			return &s, s.MergePutConfigSettingsJSONBody0Health0(decodeVariant[PutConfigSettingsJSONBody0Health0](t, cleared))
		}},
		{"limits", staged, func() (json.Marshaler, error) {
			s := decodeVariant[PutConfigSettingsJSONBody_0_Limits](t, staged)
			return &s, s.MergePutConfigSettingsJSONBody0Limits0(decodeVariant[PutConfigSettingsJSONBody0Limits0](t, cleared))
		}},
		{"routing", staged, func() (json.Marshaler, error) {
			s := decodeVariant[PutConfigSettingsJSONBody_0_Routing](t, staged)
			return &s, s.MergePutConfigSettingsJSONBody0Routing0(decodeVariant[PutConfigSettingsJSONBody0Routing0](t, cleared))
		}},
		{"security", staged, func() (json.Marshaler, error) {
			s := decodeVariant[PutConfigSettingsJSONBody_0_Security](t, staged)
			return &s, s.MergePutConfigSettingsJSONBody0Security0(decodeVariant[PutConfigSettingsJSONBody0Security0](t, cleared))
		}},
		{"admin_tls", cleared, func() (json.Marshaler, error) {
			s := decodeVariant[PutConfigSettingsJSONBody_0_AdminTls](t, staged)
			return &s, s.MergePutConfigSettingsJSONBody0AdminTls0(decodeVariant[PutConfigSettingsJSONBody0AdminTls0](t, cleared))
		}},
		{"store", cleared, func() (json.Marshaler, error) {
			s := decodeVariant[PutConfigSettingsJSONBody_0_Store](t, staged)
			return &s, s.MergePutConfigSettingsJSONBody0Store0(decodeVariant[PutConfigSettingsJSONBody0Store0](t, cleared))
		}},
		{"tls", cleared, func() (json.Marshaler, error) {
			s := decodeVariant[PutConfigSettingsJSONBody_0_Tls](t, staged)
			return &s, s.MergePutConfigSettingsJSONBody0Tls0(decodeVariant[PutConfigSettingsJSONBody0Tls0](t, cleared))
		}},
	} {
		t.Run(tc.section, func(t *testing.T) {
			section, err := tc.direct()
			if err != nil {
				t.Fatal(err)
			}
			requireUnionJSON(t, section, tc.want)

			wrap := func(value string) string { return `{"` + tc.section + `":` + value + `}` }
			body := decodeVariant[PutConfigSettingsJSONBody](t, wrap(staged))
			if err := body.MergePutConfigSettingsJSONBody0(decodeVariant[PutConfigSettingsJSONBody0](t, wrap(cleared))); err != nil {
				t.Fatal(err)
			}
			requireUnionJSON(t, body, wrap(tc.want))
		})
	}
}

func TestRootSettingsNullMergeRejectsStoredScalar(t *testing.T) {
	tls := decodeVariant[PutConfigSettingsJSONBody_0_Tls](t, `42`)
	if err := tls.MergePutConfigSettingsJSONBody0Tls0(nil); err == nil {
		t.Error("null merge preserved a scalar TLS section")
	}
	requireUnionJSON(t, tls, `42`)
}

func TestRootSettingsSectionMergePreservesNullSection(t *testing.T) {
	limits := decodeVariant[PutConfigSettingsJSONBody_0_Limits](t, `{"request_body_max_bytes":5000123}`)
	if err := limits.MergePutConfigSettingsJSONBody0Limits0(nil); err != nil {
		t.Fatal(err)
	}
	if err := limits.MergePutConfigSettingsJSONBody0Limits1(nil); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, limits, `{"request_body_max_bytes":5000123}`)

	tls := decodeVariant[PutConfigSettingsJSONBody_0_Tls](t, `["cert","key"]`)
	if err := tls.MergePutConfigSettingsJSONBody0Tls0(nil); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, tls, `["cert","key"]`)

	var empty PutConfigSettingsJSONBody_0_Limits
	if err := empty.MergePutConfigSettingsJSONBody0Limits0(nil); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, empty, `null`)
	if err := empty.MergePutConfigSettingsJSONBody0Limits0(PutConfigSettingsJSONBody0Limits0{"a": 1}); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, empty, `{"a":1}`)
}

type countingMarshaler struct {
	calls  *int
	output string
}

func (m countingMarshaler) MarshalJSON() ([]byte, error) {
	*m.calls++
	return []byte(m.output), nil
}

func TestRootSettingsSectionMergeEncodesOnce(t *testing.T) {
	for _, tc := range []struct{ base, patch, want string }{
		{"", `{"a":1}`, `{"a":1}`},
		{`{"a":1}`, `["b"]`, `["b"]`},
		{`["a"]`, `{"0":"b"}`, `["b"]`},
		{`{"a":1}`, `{"b":2}`, `{"a":1,"b":2}`},
	} {
		var section PutConfigSettingsJSONBody_0_Limits
		if tc.base != "" {
			section.union = json.RawMessage(tc.base)
		}
		// The array arm aliases []any, so one element carries the marshaler.
		calls := 0
		var err error
		if tc.patch[0] == '[' {
			err = section.MergePutConfigSettingsJSONBody0Limits1([]any{countingMarshaler{&calls, strings.Trim(tc.patch, "[]")}})
		} else {
			key, value, _ := strings.Cut(strings.Trim(tc.patch, "{}"), ":")
			err = section.MergePutConfigSettingsJSONBody0Limits0(PutConfigSettingsJSONBody0Limits0{
				strings.Trim(key, `"`): countingMarshaler{&calls, value},
			})
		}
		if err != nil {
			t.Fatal(err)
		}
		if calls != 1 {
			t.Errorf("merging %s into %q encoded the update %d times", tc.patch, tc.base, calls)
		}
		requireUnionJSON(t, section, tc.want)
	}
}

func TestConfigSettingsProjectionsRejectNullRemovalEntriesAndCaseCollisions(t *testing.T) {
	// Document mode (PutConfigSettingsJSONBody1).
	for _, input := range []string{
		`{"document_patch":{"remove":[null]}}`,
		`{"document_patch":{"remove":["/a",null]}}`,
		`{"document_patch":{"Remove":[null]}}`,
		`{"document_patch":{"remove":[null]},"document_patch":{}}`,
		`{"document_patch":{"Remove":[null]},"document_patch":{}}`,
		`{"document_patch":{"unknown":1},"document_patch":{}}`,
		`{"document_patch":{},"document_patch":null}`,
		`{"document_patch":null,"document_patch":{}}`,
		`{"document_patch":{},"providers_patch":{"remove":[null]}}`,
		`{"document_patch":{},"providers_patch":{"remove":[null]},"providers_patch":{}}`,
		`{"document_patch":{},"providers_patch":{"Remove":[null]}}`,
		`{"document_patch":{},"reset_document_paths":[null]}`,
		`{"document_patch":{},"reset_document_paths":[null],"reset_document_paths":[]}`,
		`{"document_patch":{},"reset_providers_paths":[null]}`,
		`{"document_patch":{},"reset_providers_paths":[null],"reset_providers_paths":[]}`,
	} {
		body := decodeVariant[PutConfigSettingsJSONBody](t, input)
		if _, err := body.AsPutConfigSettingsJSONBody1(); err == nil {
			t.Errorf("AsPutConfigSettingsJSONBody1 accepted %s", input)
		}
	}

	// Instance-edit mode (PutConfigSettingsJSONBody2).
	for _, input := range []string{
		`{"instance_edit":{"kind":"hook","id":"h1","target_revision":"r1","edit":{"remove":[null]}}}`,
		`{"instance_edit":{"kind":"hook","id":"h1","target_revision":"r1","edit":{"remove":["k",null]}}}`,
		`{"instance_edit":{"kind":"hook","id":"h1","target_revision":"r1","edit":{"Remove":[null]}}}`,
		`{"instance_edit":{"kind":"hook","id":"h1","target_revision":"r1","edit":{"remove":[null]},"edit":{}}}`,
		`{"instance_edit":{"kind":"hook","id":"h1","target_revision":"r1","edit":{"Remove":[null]},"edit":{}}}`,
		`{"instance_edit":{"kind":"hook","id":"h1","target_revision":"r1","edit":{"remove":[null]}},"instance_edit":{"kind":"hook","id":"h1","target_revision":"r1","edit":{}}}`,
		`{"instance_edit":{"kind":"hook","id":"h1","target_revision":"r1","Edit":{"remove":["k"]}}}`,
	} {
		body := decodeVariant[PutConfigSettingsJSONBody](t, input)
		if _, err := body.AsPutConfigSettingsJSONBody2(); err == nil {
			t.Errorf("AsPutConfigSettingsJSONBody2 accepted %s", input)
		}
	}

	// Valid empty arrays, null remove/providers_patch, and null values inside set remain accepted.
	for _, input := range []string{
		`{"document_patch":{"remove":[],"set":{"/a":null}}}`,
		`{"document_patch":{"remove":null},"providers_patch":null,"reset_document_paths":null,"reset_providers_paths":null}`,
	} {
		body := decodeVariant[PutConfigSettingsJSONBody](t, input)
		if _, err := body.AsPutConfigSettingsJSONBody1(); err != nil {
			t.Errorf("AsPutConfigSettingsJSONBody1 rejected valid %s: %v", input, err)
		}
	}
	for _, input := range []string{
		`{"instance_edit":{"kind":"hook","id":"h1","target_revision":"r1","edit":{"remove":[],"set":{"a":null}}}}`,
		`{"instance_edit":{"kind":"hook","id":"h1","target_revision":"r1","edit":{"remove":null}}}`,
	} {
		body := decodeVariant[PutConfigSettingsJSONBody](t, input)
		if _, err := body.AsPutConfigSettingsJSONBody2(); err != nil {
			t.Errorf("AsPutConfigSettingsJSONBody2 rejected valid %s: %v", input, err)
		}
	}
}

func TestUnionAccessorsRejectInvalidDuplicateKeys(t *testing.T) {
	// MetricSample must reject earlier invalid duplicate labels/name/value entries,
	// including when a case-colliding extension key like "Labels" is also present.
	for _, input := range []string{
		`{"labels":{"bad":null},"labels":{},"Labels":{},"value":1}`,
		`{"labels":{"bad":null},"labels":{},"value":1}`,
		`{"labels":{"bad":null,"bad":"ok"},"value":1}`,
		`{"labels":null,"labels":{},"value":1}`,
		`{"labels":{},"name":null,"name":"x","value":1}`,
		`{"labels":{},"value":"bad","value":1}`,
	} {
		series := decodeVariant[MetricFamily_Series_Item](t, input)
		if got, err := series.AsMetricSample(); err == nil {
			t.Errorf("AsMetricSample accepted %s: %+v", input, got)
		}
	}

	// Merging into a malformed duplicate-labels sample must also fail.
	badMerge := decodeVariant[MetricFamily_Series_Item](t, `{"labels":{"bad":null},"labels":{},"value":1}`)
	if err := badMerge.MergeMetricSample(decodeVariant[MetricSample](t, samplePayload)); err == nil {
		t.Error("MergeMetricSample accepted malformed duplicate-labels base")
	}

	// MetricHistogram must reject earlier invalid duplicate labels or buckets.
	for _, input := range []string{
		`{"labels":{"bad":null},"labels":{},"Labels":{},"buckets":[],"sum":1,"count":1}`,
		`{"labels":{"bad":null},"labels":{},"buckets":[],"sum":1,"count":1}`,
		`{"labels":{"bad":null,"bad":"ok"},"buckets":[],"sum":1,"count":1}`,
		`{"labels":{},"buckets":[{"le":null,"count":1}],"buckets":[],"sum":1,"count":1}`,
		`{"labels":{},"buckets":[{"le":null,"le":"+Inf","count":1}],"sum":1,"count":1}`,
	} {
		series := decodeVariant[MetricFamily_Series_Item](t, input)
		if got, err := series.AsMetricHistogram(); err == nil {
			t.Errorf("AsMetricHistogram accepted %s: %+v", input, got)
		}
	}

	// Valid MetricSample with a case-colliding extension key ignores the extension key.
	validExt := decodeVariant[MetricFamily_Series_Item](t, `{"labels":{"a":"b"},"Labels":{"bad":null},"value":1}`)
	sample, err := validExt.AsMetricSample()
	if err != nil {
		t.Fatalf("AsMetricSample rejected valid case-colliding extension: %v", err)
	}
	if len(sample.Labels) != 1 || sample.Labels["a"] != "b" {
		t.Fatalf("case-colliding Labels polluted sample.Labels: %+v", sample.Labels)
	}

	// 409 conflict unions reject duplicate invalid MutationAppliedError fields and
	// reject Error payloads whose merged duplicate error objects form MutationAppliedError.
	for _, input := range []string{
		`{"credential_recoverable":false,"effect":"applied","error":{"code":"mutation_applied","message":null},"error":{"code":"mutation_applied","message":"ok"},"operation":"key.rotate","recovery":"rec","resource":"key:k1"}`,
		`{"credential_recoverable":false,"effect":"applied","error":{"code":"conflict","message":"m1"},"error":{"code":"mutation_applied","message":"ok"},"operation":"key.rotate","recovery":"rec","resource":"key:k1"}`,
	} {
		conflict := decodeVariant[PostKeysIdRotate409JSONResponseBody](t, input)
		if got, err := conflict.AsMutationAppliedError(); err == nil {
			t.Errorf("AsMutationAppliedError accepted %s: %+v", input, got)
		}
	}
	mergedAppliedAsErr := decodeVariant[PostKeysIdRotate409JSONResponseBody](t, `{"code":"BUSBAR-4090","credential_recoverable":false,"effect":"applied","operation":"key.rotate","recovery":"rec","resource":"key:k1","error":{"code":"mutation_applied","message":"m1"},"error":{"message":"m2"}}`)
	if got, err := mergedAppliedAsErr.AsError(); err == nil {
		t.Errorf("AsError accepted merged MutationAppliedError: %+v", got)
	}

	// ConfigSettingsMutationView rejects earlier invalid duplicate note / reload_to_apply entries.
	dupDoc := decodeVariant[ConfigSettingsMutationView](t, `{"applied":true,"config_version":1,"persisted":true,"configuration":{},"note":null,"note":"ok"}`)
	if got, err := dupDoc.AsConfigDocumentMutationView(); err == nil {
		t.Errorf("AsConfigDocumentMutationView accepted duplicate null note: %+v", got)
	}
	dupSettings := decodeVariant[ConfigSettingsMutationView](t, `{"applied":true,"config_version":1,"settings":{},"reload_to_apply":[null],"reload_to_apply":[]}`)
	if got, err := dupSettings.AsConfigSettingsView(); err == nil {
		t.Errorf("AsConfigSettingsView accepted duplicate null reload_to_apply: %+v", got)
	}

	// AuditEvidenceView and LibraryCredentialView reject earlier invalid duplicate discriminators.
	dupBreak := decodeVariant[AuditEvidenceView](t, `{"kind":null,"kind":"break"}`)
	if _, err := dupBreak.AsAuditBreakView(); err == nil {
		t.Error("AsAuditBreakView accepted duplicate null kind")
	}
	dupStamp := decodeVariant[AuditEvidenceView](t, `{"kind":"break","kind":"live"}`)
	if _, err := dupStamp.AsAuditStampView(); err == nil {
		t.Error("AsAuditStampView accepted earlier break kind")
	}
	dupCredBinding := decodeVariant[LibraryCredentialView](t, `{"binding":"none","binding":"instance","instance":"oidc"}`)
	if _, err := dupCredBinding.AsLibraryCredentialView2(); err == nil {
		t.Error("AsLibraryCredentialView2 accepted conflicting earlier binding")
	}
	dupCredInst := decodeVariant[LibraryCredentialView](t, `{"binding":"instance","instance":null,"instance":"oidc"}`)
	if _, err := dupCredInst.AsLibraryCredentialView2(); err == nil {
		t.Error("AsLibraryCredentialView2 accepted earlier null instance")
	}

	// AuditRecipeElement rejects duplicate null map entries.
	dupRecipe := decodeVariant[AuditRecipeElement](t, `{"a":null,"a":"ok"}`)
	if got, err := dupRecipe.AsAuditRecipeElement1(); err == nil {
		t.Errorf("AsAuditRecipeElement1 accepted duplicate null entry: %+v", got)
	}
}

func TestConflictRejectsAppliedFieldsFollowedByNull(t *testing.T) {
	const prefix = `{"code":"BUSBAR-4090",`
	for _, key := range []string{"code", "message", "effect", "operation", "resource", "recovery", "credential_recoverable"} {
		t.Run(key, func(t *testing.T) {
			payload := appliedPayload
			if key == "code" || key == "message" {
				payload = strings.Replace(payload, `},"operation"`, `,"`+key+`":null},"operation"`, 1)
			} else {
				payload = strings.TrimSuffix(payload, "}") + `,"` + key + `":null}`
			}
			checkAppliedConflict(t, prefix+strings.TrimPrefix(payload, "{"))
		})
	}
}

func checkAppliedConflict(t *testing.T, input string) {
	t.Helper()
	for _, conflict := range []interface {
		json.Unmarshaler
		AsError() (Error, error)
		MergeError(Error) error
	}{
		new(DeleteKeysId409JSONResponseBody),
		new(PatchKeysId409JSONResponseBody),
		new(PostKeysIdRotate409JSONResponseBody),
	} {
		if err := json.Unmarshal([]byte(input), conflict); err != nil {
			t.Fatal(err)
		}
		if got, err := conflict.AsError(); err == nil {
			t.Errorf("%T projected applied mutation as refusal: %+v", conflict, got)
		}
		if err := conflict.MergeError(decodeVariant[Error](t, refusedPayload)); err == nil {
			t.Errorf("%T merged refusal into applied mutation", conflict)
		}
	}
}

func TestMutationMergesRejectMalformedDuplicateConfigVersion(t *testing.T) {
	for _, payload := range []string{documentPayload, settingsPayload} {
		input := strings.Replace(payload, `"config_version":`, `"config_version":"bad","config_version":`, 1)
		body := decodeVariant[ConfigSettingsMutationView](t, input)
		var err error
		if payload == documentPayload {
			err = body.MergeConfigDocumentMutationView(decodeVariant[ConfigDocumentMutationView](t, payload))
		} else {
			err = body.MergeConfigSettingsView(decodeVariant[ConfigSettingsView](t, payload))
		}
		if err == nil {
			t.Errorf("merge accepted %s", input)
		}
		if string(body.union) != input {
			t.Errorf("failed merge changed %s to %s", input, body.union)
		}
	}
}

func TestDocumentMutationMergePreservesRepeatedConfiguration(t *testing.T) {
	const input = `{"applied":true,"config_version":2,"persisted":true,"configuration":{"a":9007199254740993,"shared":{"old":1}},"configuration":{"b":null,"shared":{"new":2}},"Configuration":{"ignored":true}}`
	body := decodeVariant[ConfigSettingsMutationView](t, input)
	before, err := body.AsConfigDocumentMutationView()
	if err != nil {
		t.Fatal(err)
	}
	update := decodeVariant[ConfigDocumentMutationView](t, documentPayload)
	update.Configuration["c"] = true
	if err := body.MergeConfigDocumentMutationView(update); err != nil {
		t.Fatal(err)
	}
	before.Configuration["c"] = true
	got, err := body.AsConfigDocumentMutationView()
	if err != nil || !reflect.DeepEqual(got.Configuration, before.Configuration) {
		t.Fatalf("configuration = %#v, %v, want %#v", got.Configuration, err, before.Configuration)
	}
}

func TestMetricMergePreservesDuplicateLabelObjects(t *testing.T) {
	const labels = `"labels":{"a":"first","shared":"old"},"labels":{"b":"second","shared":"new"},"Labels":{"ignored":"extension"}`
	want := map[string]string{"a": "first", "b": "second", "shared": "new"}
	sample := decodeVariant[MetricFamily_Series_Item](t, `{`+labels+`,"value":1}`)
	if err := sample.MergeMetricSample(MetricSample{Labels: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	if got, err := sample.AsMetricSample(); err != nil || !reflect.DeepEqual(got.Labels, want) {
		t.Errorf("sample labels = %v, %v, want %v", got.Labels, err, want)
	}
	histogram := decodeVariant[MetricFamily_Series_Item](t, `{`+labels+`,"buckets":[],"sum":1,"count":1}`)
	if err := histogram.MergeMetricHistogram(decodeVariant[MetricHistogram](t, histogramPayload)); err != nil {
		t.Fatal(err)
	}
	if got, err := histogram.AsMetricHistogram(); err != nil || !reflect.DeepEqual(got.Labels, want) {
		t.Errorf("histogram labels = %v, %v, want %v", got.Labels, err, want)
	}
}

func TestSettingsMergeValidatesOptionalStrings(t *testing.T) {
	update := decodeVariant[ConfigSettingsView](t, settingsPayload)
	for _, field := range []string{"note", "desired_revision", "desired_status", "settings_source"} {
		prefix := `{"applied":true,"config_version":1,"settings":{},"` + field + `":`
		for _, value := range []string{`42`, `false,"` + field + `":"ok"`} {
			input := prefix + value + `}`
			body := decodeVariant[ConfigSettingsMutationView](t, input)
			if err := body.MergeConfigSettingsView(update); err == nil {
				t.Errorf("merge accepted %s", input)
			}
			if string(body.union) != input {
				t.Errorf("failed merge changed %s to %s", input, body.union)
			}
		}
		for _, value := range []string{`null`, `""`, `"ok"`} {
			input := prefix + value + `}`
			body := decodeVariant[ConfigSettingsMutationView](t, input)
			if err := body.MergeConfigSettingsView(update); err != nil {
				t.Fatalf("merge into %s: %v", input, err)
			}
			if _, err := body.AsConfigSettingsView(); err != nil {
				t.Fatalf("projection after merge into %s: %v", input, err)
			}
		}
	}
}

func TestSettingsMergePreservesRepeatedConfiguration(t *testing.T) {
	for _, fields := range []string{
		`"configuration":{"a":9007199254740993,"shared":{"old":1}},"configuration":{"b":null,"shared":{"new":2}}`,
		`"configuration":{"old":true},"configuration":null,"configuration":{"b":2}`,
		`"configuration":{"old":true},"configuration":null`,
	} {
		body := decodeVariant[ConfigSettingsMutationView](t, `{"applied":true,"config_version":1,"settings":{},`+fields+`}`)
		before, err := body.AsConfigSettingsView()
		if err != nil {
			t.Fatal(err)
		}
		if err := body.MergeConfigSettingsView(ConfigSettingsView{Applied: true, ConfigVersion: 2, Settings: map[string]any{}}); err != nil {
			t.Fatal(err)
		}
		got, err := body.AsConfigSettingsView()
		if err != nil || !reflect.DeepEqual(got.Configuration, before.Configuration) {
			t.Errorf("merge changed configuration for %s to %s (err %v)", fields, body.union, err)
		}
	}
}

func TestConflictMergePreservesRepeatedErrorDetails(t *testing.T) {
	for _, fields := range []string{
		`"error":{"details":{"a":9007199254740993,"shared":{"old":1}}},"error":{"details":{"b":null,"shared":{"new":2}},"extra":true}`,
		`"error":{"details":{"a":1},"details":{"b":2},"extra":true}`,
		`"error":{"details":{"old":1}},"error":{"details":null,"details":{"b":2},"extra":true}`,
		`"error":{"details":{"a":1}},"error":{"extra":true}`,
	} {
		body := decodeVariant[DeleteKeysId409JSONResponseBody](t, `{"code":"BUSBAR-1000",`+fields+`}`)
		before, err := body.AsError()
		if err != nil {
			t.Fatal(err)
		}
		if err := body.MergeError(decodeVariant[Error](t, refusedPayload)); err != nil {
			t.Fatal(err)
		}
		got, err := body.AsError()
		if err != nil || !reflect.DeepEqual(got.Error.Details, before.Error.Details) || !strings.Contains(string(body.union), `"extra":true`) {
			t.Errorf("merge changed details or dropped extension for %s: %s (err %v)", fields, body.union, err)
		}
	}
}

// Check the original wire data before a valid update can replace the bad field.
func checkRejectedMerge[U json.Marshaler, V any](t *testing.T, input, patch string, as func(U) (V, error), merge func(*U, V) error) {
	t.Helper()
	body := decodeVariant[U](t, input)
	if _, err := as(body); err == nil {
		t.Errorf("%T accessor accepted %s", body, input)
	}
	if err := merge(&body, decodeVariant[V](t, patch)); err == nil {
		t.Errorf("%T merge accepted %s", body, input)
		return
	}
	requireUnionJSON(t, body, input)
}

func TestSettingsMergeRejectsMalformedApplied(t *testing.T) {
	for _, input := range []string{
		`{"applied":"bad","applied":true,"config_version":1,"settings":{}}`,
		`{"applied":1,"config_version":1,"settings":{}}`,
	} {
		checkRejectedMerge(t, input, settingsPayload, ConfigSettingsMutationView.AsConfigSettingsView, (*ConfigSettingsMutationView).MergeConfigSettingsView)
	}
}

func TestAuditMergesRejectMalformedDuplicateFields(t *testing.T) {
	for _, members := range []string{
		`"node":-1,"node":1`, `"sealer":18446744073709551616,"sealer":0`, `"host":false,"host":"ok"`,
		`"node":null,"node":1`, `"host":"ok","host":null`,
	} {
		checkRejectedMerge(t, `{"kind":"live",`+members+`}`, stampPayload, AuditEvidenceView.AsAuditStampView, (*AuditEvidenceView).MergeAuditStampView)
		checkRejectedMerge(t, `{"kind":"break",`+members+`}`, breakPayload, AuditEvidenceView.AsAuditBreakView, (*AuditEvidenceView).MergeAuditBreakView)
	}
	checkRejectedMerge(t, `{"kind":"live","every":1.5,"every":1}`, stampPayload, AuditEvidenceView.AsAuditStampView, (*AuditEvidenceView).MergeAuditStampView)
	checkRejectedMerge(t, `{"kind":"break","reason":[],"reason":"ok"}`, breakPayload, AuditEvidenceView.AsAuditBreakView, (*AuditEvidenceView).MergeAuditBreakView)
	checkRejectedMerge(t, `{"kind":"live","every":null,"every":1}`, stampPayload, AuditEvidenceView.AsAuditStampView, (*AuditEvidenceView).MergeAuditStampView)
	checkRejectedMerge(t, `{"kind":"break","reason":null,"reason":"ok"}`, breakPayload, AuditEvidenceView.AsAuditBreakView, (*AuditEvidenceView).MergeAuditBreakView)
}

func TestAuditMergesAllowNullExtensionsFromOtherArm(t *testing.T) {
	stamp := decodeVariant[AuditEvidenceView](t, `{"kind":"live","reason":null,"Node":null}`)
	if err := stamp.MergeAuditStampView(AuditStampView{Kind: "live"}); err != nil {
		t.Fatal(err)
	}
	notice := decodeVariant[AuditEvidenceView](t, `{"kind":"break","every":null,"Node":null}`)
	if err := notice.MergeAuditBreakView(AuditBreakView{Kind: "break"}); err != nil {
		t.Fatal(err)
	}
}

func TestConflictMergesRejectMalformedDuplicateFields(t *testing.T) {
	for _, fields := range []string{
		`"error":{"retryable":"bad","retryable":false}`,
		`"error":{"retryable":null,"retryable":false}`,
		`"error":{"retryable":true},"error":{"retryable":null}`,
		`"error":{"request_id":null,"request_id":"ok"}`,
		`"error":{"code":null,"code":"conflict"}`,
		`"error":{"message":"exists","message":null}`,
		`"error":{"reason":42,"reason":null}`,
		`"error":{"request_id":false},"error":{"request_id":"ok"}`,
	} {
		input := `{"code":"BUSBAR-1000",` + fields + `}`
		checkRejectedMerge(t, input, refusedPayload, DeleteKeysId409JSONResponseBody.AsError, (*DeleteKeysId409JSONResponseBody).MergeError)
		checkRejectedMerge(t, input, refusedPayload, PatchKeysId409JSONResponseBody.AsError, (*PatchKeysId409JSONResponseBody).MergeError)
		checkRejectedMerge(t, input, refusedPayload, PostKeysIdRotate409JSONResponseBody.AsError, (*PostKeysIdRotate409JSONResponseBody).MergeError)
	}
}

func TestMetricMergesRejectFloat64Overflow(t *testing.T) {
	for _, input := range []string{
		`{"labels":{},"value":1e400}`,
		`{"labels":{},"value":-1e400,"value":null}`,
	} {
		checkRejectedMerge(t, input, samplePayload, MetricFamily_Series_Item.AsMetricSample, (*MetricFamily_Series_Item).MergeMetricSample)
	}
	for _, input := range []string{
		`{"labels":{},"buckets":[],"sum":1e400,"count":1}`,
		`{"labels":{},"buckets":[],"sum":1,"count":-1e400,"count":1}`,
		`{"labels":{},"buckets":[{"le":"1","count":1e400,"count":0}],"sum":1,"count":1}`,
		`{"labels":{},"buckets":[{"le":"1","count":1e400}],"buckets":[],"sum":1,"count":1}`,
	} {
		checkRejectedMerge(t, input, histogramPayload, MetricFamily_Series_Item.AsMetricHistogram, (*MetricFamily_Series_Item).MergeMetricHistogram)
	}
}

func TestVariantMergesRespectExactFieldsAndNumericTypes(t *testing.T) {
	const input = `{"labels":{},"value":1.7976931348623157e308,"value":null,"Value":1e400,"extra":1e400}`
	series := decodeVariant[MetricFamily_Series_Item](t, input)
	if err := series.MergeMetricSample(MetricSample{Labels: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, series, `{"Value":1e400,"extra":1e400,"labels":{},"value":null}`)

	settings := decodeVariant[ConfigSettingsMutationView](t, `{"applied":false,"applied":true,"config_version":1,"settings":{"huge":1e400}}`)
	if err := settings.MergeConfigSettingsView(decodeVariant[ConfigSettingsView](t, settingsPayload)); err != nil {
		t.Fatal(err)
	}
	requireUnionJSON(t, settings, `{"applied":true,"config_version":1,"settings":{"huge":1e400}}`)
}
