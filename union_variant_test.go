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
		{`{"applied":true,"config_version":1,"settings":{},"configuration":{},"persisted":true}`, false, true},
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
		`{"labels":{},"buckets":[],"sum":1,"count":1,"value":null}`,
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
