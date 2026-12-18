package busbar

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// marshalOwnedRawJSON returns an encoding that callers can modify independently.
func marshalOwnedRawJSON(raw json.RawMessage) ([]byte, error) {
	return slices.Clone(raw).MarshalJSON()
}

func sortedRawObjectKeys(object map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(object))
	for k := range object {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func setUnionJSON(dst *json.RawMessage, value any, stamp string) error {
	encoded, err := marshalUnionJSON(value, stamp)
	if err == nil {
		*dst = encoded
	}
	return err
}

func mergeUnionJSON(dst *json.RawMessage, value any, stamp string) error {
	patch, err := marshalUnionJSON(value, stamp)
	if err != nil {
		return err
	}
	merged, err := mergeUnionValues(*dst, patch)
	if err == nil {
		*dst = merged
	}
	return err
}

func marshalUnionJSON(value any, stamp string) (json.RawMessage, error) {
	encoded, err := json.Marshal(value)
	if err != nil || stamp == "" {
		return encoded, err
	}
	return mergeUnionDocuments(encoded, json.RawMessage(stamp))
}

// mergeUnionValues preserves root arm changes and the array-index overlay
// supported by object-or-array unions.
func mergeUnionValues(base, patch json.RawMessage) (json.RawMessage, error) {
	if base != nil && !json.Valid(base) {
		var raw json.RawMessage
		return nil, json.Unmarshal(base, &raw)
	}
	if patch[0] != '{' || base == nil {
		return patch, nil
	}
	switch bytes.TrimSpace(base)[0] {
	case '{':
		return mergeUnionDocuments(base, patch)
	case '[':
		var array []any
		if err := unmarshalJSONExact(base, &array); err != nil {
			return nil, err
		}
		object, err := decodeUnionObject(patch)
		if err != nil {
			return nil, err
		}
		// Reject any patch key that is not a canonical in-range array index so
		// callers never get a silent nil return after their patch was dropped.
		var badKeys []string
		for key := range object {
			idx, convErr := strconv.Atoi(key)
			if convErr != nil || idx < 0 || idx >= len(array) || strconv.Itoa(idx) != key {
				badKeys = append(badKeys, key)
			}
		}
		if len(badKeys) > 0 {
			slices.Sort(badKeys)
			return nil, fmt.Errorf("cannot merge key %q into array of length %d; use From to replace", badKeys[0], len(array))
		}
		for index, value := range array {
			if update, ok := object[strconv.Itoa(index)]; ok {
				array[index] = mergeUnionValue(value, update)
			}
		}
		return json.Marshal(array)
	default:
		return patch, nil
	}
}

func mergeUnionDocuments(base, patch json.RawMessage) (json.RawMessage, error) {
	object, err := decodeUnionObject(base)
	if err != nil {
		return nil, err
	}
	update, err := decodeUnionObject(patch)
	if err != nil {
		return nil, err
	}
	mergeUnionObjects(object, update)
	return json.Marshal(object)
}

func decodeUnionObject(raw json.RawMessage) (map[string]any, error) {
	var object map[string]any
	if err := unmarshalJSONExact(raw, &object); err != nil {
		return nil, err
	}
	if object == nil {
		return nil, fmt.Errorf("expected a JSON object, got null")
	}
	return object, nil
}

func mergeUnionObjects(base, patch map[string]any) {
	for key, value := range patch {
		base[key] = mergeUnionValue(base[key], value)
	}
}

func mergeUnionValue(base, patch any) any {
	if object, ok := base.(map[string]any); ok {
		if update, ok := patch.(map[string]any); ok {
			mergeUnionObjects(object, update)
			return object
		}
	}
	return patch
}

// maxInstanceEditSetProperties mirrors maxProperties on instance_edit.edit.set.
// The hook settings edit has no such bound.
const maxInstanceEditSetProperties = 256

func checkInstanceEditSetLen(count int) error {
	if count > maxInstanceEditSetProperties {
		return fmt.Errorf("instance edit set exceeds maximum of %d properties (got %d)", maxInstanceEditSetProperties, count)
	}
	return nil
}

func setInstanceEditUnion(dst *json.RawMessage, value PutConfigSettingsJSONBody2) error {
	if value.InstanceEdit.Edit.Set != nil {
		if err := checkInstanceEditSetLen(len(*value.InstanceEdit.Edit.Set)); err != nil {
			return err
		}
	}
	return setUnionJSON(dst, value, "")
}

type configSettingsMode string

const (
	configSettingsRoot     configSettingsMode = "root"
	configSettingsDocument configSettingsMode = "document"
	configSettingsInstance configSettingsMode = "instance"
)

func mergeConfigSettingsUnion(dst *json.RawMessage, value any, mode configSettingsMode) error {
	base := make(map[string]any)
	if *dst != nil {
		var err error
		base, err = decodeUnionObject(*dst)
		if err != nil {
			return err
		}
	}
	for key := range base {
		keyMode := configSettingsRoot
		switch key {
		case "document_patch", "providers_patch", "reset_document_paths", "reset_providers_paths":
			keyMode = configSettingsDocument
		case "instance_edit":
			keyMode = configSettingsInstance
		}
		if mode != keyMode {
			return fmt.Errorf("cannot merge %s config settings into %s settings; use From to switch modes", mode, keyMode)
		}
	}

	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	patch, err := decodeUnionObject(encoded)
	if err != nil {
		return err
	}
	if mode == configSettingsInstance {
		update := patch["instance_edit"].(map[string]any)
		var currentEdit map[string]any
		if previous, exists := base["instance_edit"]; exists {
			current, _ := previous.(map[string]any)
			for _, key := range []string{"kind", "id", "target_revision"} {
				if value, ok := current[key].(string); !ok || value != update[key] {
					return fmt.Errorf("cannot merge instance edits with different %s; use From to replace the edit", key)
				}
			}
			var ok bool
			currentEdit, ok = current["edit"].(map[string]any)
			if !ok {
				return fmt.Errorf("cannot merge instance edits: existing edit must be an object")
			}
		}
		edit, err := mergeSettingsEdit(currentEdit, update["edit"].(map[string]any))
		if err != nil {
			return err
		}
		if set, _ := edit["set"].(map[string]any); set != nil {
			if err := checkInstanceEditSetLen(len(set)); err != nil {
				return err
			}
		}
		update["edit"] = edit
		base = patch
	} else {
		if mode == configSettingsDocument {
			for _, field := range []string{"document_patch", "providers_patch"} {
				if v, exists := patch[field]; exists && v == nil {
					delete(patch, field)
					continue
				}
				current, _ := base[field].(map[string]any)
				update, _ := patch[field].(map[string]any)
				if update != nil {
					droppedNull := false
					for _, member := range []string{"set", "remove"} {
						if v, exists := update[member]; exists && v == nil {
							delete(update, member)
							droppedNull = true
						}
					}
					if droppedNull && len(update) == 0 {
						if field == "providers_patch" {
							delete(patch, field)
							continue
						}
					}
				}
				if err := mergeConfigPatchRemovals(field, current, update); err != nil {
					return err
				}
			}
			for _, field := range []string{"reset_document_paths", "reset_providers_paths"} {
				if err := mergeConfigResetPaths(field, base, patch); err != nil {
					return err
				}
			}
			mergeUnionObjects(base, patch)
		} else {
			mergeRootSettingsObjects(base, patch)
		}
	}
	merged, err := json.Marshal(base)
	if err == nil {
		*dst = merged
	}
	return err
}

// rootSectionNulls selects what a null member means inside a root section.
type rootSectionNulls bool

const (
	// The per-field patch sections define a null member as "preserve".
	rootSectionNullsPreserve rootSectionNulls = true
	// Other sections carry whole values, so a null member is ordinary data.
	rootSectionNullsReplace rootSectionNulls = false
)

func rootSectionNullsFor(section string) rootSectionNulls {
	switch section {
	case "advanced", "health", "limits", "routing", "security":
		return rootSectionNullsPreserve
	default:
		return rootSectionNullsReplace
	}
}

// storeModuleChanged reports whether patch switches the store module away
// from the one already staged in base (or introduces a module over orphaned settings).
func storeModuleChanged(base, patch map[string]any) bool {
	nextModule, hasNext := patch["module"]
	if !hasNext {
		return false
	}
	prevModule, hasPrev := base["module"]
	if !hasPrev {
		_, hasPrevSettings := base["settings"]
		return hasPrevSettings
	}
	return !reflect.DeepEqual(prevModule, nextModule)
}

// mergeRootSettingsObjects merges whole root settings updates. A null section
// always preserves the section already staged in base.
func mergeRootSettingsObjects(base, patch map[string]any) {
	for key, value := range patch {
		if value == nil && base[key] != nil {
			continue
		}
		baseSection, baseIsObject := base[key].(map[string]any)
		patchSection, patchIsObject := value.(map[string]any)
		if baseIsObject && patchIsObject {
			if key == "store" && storeModuleChanged(baseSection, patchSection) {
				base[key] = value
				continue
			}
			mergeRootSectionObjects(baseSection, patchSection, rootSectionNullsFor(key))
			continue
		}
		base[key] = value
	}
}

func mergeRootSectionObjects(base, patch map[string]any, nulls rootSectionNulls) {
	if nulls == rootSectionNullsReplace {
		mergeUnionObjects(base, patch)
		return
	}
	for key, value := range patch {
		if value == nil && base[key] != nil {
			continue
		}
		baseObject, baseIsObject := base[key].(map[string]any)
		patchObject, patchIsObject := value.(map[string]any)
		if baseIsObject && patchIsObject {
			mergeRootSectionObjects(baseObject, patchObject, nulls)
			continue
		}
		base[key] = value
	}
}

func mergeRootStoreSectionUnion(dst *json.RawMessage, value any) error {
	return mergeRootSettingsSectionUnionMode(dst, value, rootSectionNullsReplace, true)
}

func mergeRootSettingsSectionUnion(dst *json.RawMessage, value any, nulls rootSectionNulls) error {
	return mergeRootSettingsSectionUnionMode(dst, value, nulls, false)
}

func mergeRootSettingsSectionUnionMode(dst *json.RawMessage, value any, nulls rootSectionNulls, isStore bool) error {
	patch, err := json.Marshal(value)
	if err != nil {
		return err
	}
	base := bytes.TrimSpace(*dst)
	if isJSONNull(patch) && json.Valid(base) && !isJSONNull(base) {
		// A null section preserves the edit already staged.
		return nil
	}
	var merged json.RawMessage
	if patch[0] == '{' && len(base) > 0 && base[0] == '{' {
		var object, update map[string]any
		if object, err = decodeUnionObject(base); err != nil {
			return err
		}
		if update, err = decodeUnionObject(patch); err != nil {
			return err
		}
		if isStore && storeModuleChanged(object, update) {
			merged, err = json.Marshal(update)
		} else {
			mergeRootSectionObjects(object, update, nulls)
			merged, err = json.Marshal(object)
		}
	} else {
		merged, err = mergeUnionValues(*dst, patch)
	}
	if err == nil {
		*dst = merged
	}
	return err
}

func isJSONNull(raw []byte) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// validateAuditRecipe rejects a null audit recipe value, and a null member of
// an object element, which a string map would otherwise decode as "".
func validateAuditRecipe(raw json.RawMessage) error {
	if isJSONNull(raw) {
		return fmt.Errorf("expected an audit recipe value, got null")
	}
	if trimmed := bytes.TrimSpace(raw); len(trimmed) == 0 || trimmed[0] != '{' {
		return nil
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		return err
	}
	for _, name := range sortedRawObjectKeys(members) {
		if isJSONNull(members[name]) {
			return fmt.Errorf("audit recipe member %q must be a string, got null", name)
		}
	}
	return nil
}

// closedVariantFields maps each JSON field declared by a generated variant
// struct to whether the schema requires it. Required fields omit "omitempty".
func closedVariantFields(variant any) map[string]bool {
	t := reflect.TypeOf(variant)
	fields := make(map[string]bool, t.NumField())
	for i := range t.NumField() {
		name, options, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		fields[name] = options != "omitempty"
	}
	return fields
}

func mergeConfigInputLimitUnion(dst *json.RawMessage, value any) error {
	patch, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if *dst == nil {
		*dst = patch
		return nil
	}
	base, err := decodeUnionObject(*dst)
	if err != nil {
		return err
	}
	// Each variant requires its own metric, and a period for all but concurrent.
	// Fields the variant does not declare therefore belong to another metric.
	known := closedVariantFields(value)
	var metric string
	for name, required := range known {
		if required && name != "per" {
			metric = name
		}
	}
	for _, name := range slices.Sorted(maps.Keys(base)) {
		if _, ok := known[name]; !ok {
			return fmt.Errorf("cannot merge %q limit into a limit with %q; use From to switch variants", metric, name)
		}
	}
	merged, err := mergeUnionDocuments(*dst, patch)
	if err == nil {
		*dst = merged
	}
	return err
}

// mergeUnionVariant merges into an empty union or one that already holds the
// same variant, and commits the result only if it is still that variant.
func mergeUnionVariant(dst *json.RawMessage, value any, unionType, variant string) error {
	patchBytes, err := json.Marshal(value)
	if err != nil {
		return err
	}
	patchObj, err := decodeUnionObject(patchBytes)
	if err != nil {
		return err
	}
	resultObj := patchObj
	if *dst != nil && !isJSONNull(*dst) {
		baseObj, err := decodeUnionObject(*dst)
		if err != nil {
			return err
		}
		if len(baseObj) > 0 {
			if err := validateUnionVariantMap(baseObj, unionType, variant); err != nil {
				return fmt.Errorf("cannot merge %s into a different variant; use From to switch variants: %w", variant, err)
			}
		}
		mergeUnionObjects(baseObj, patchObj)
		resultObj = baseObj
	}
	if err := validateUnionVariantMap(resultObj, unionType, variant); err != nil {
		return fmt.Errorf("cannot merge %s: %w", variant, err)
	}
	merged, err := json.Marshal(resultObj)
	if err != nil {
		return err
	}
	*dst = merged
	return nil
}

func decodeValidatedUnionVariant(raw json.RawMessage, unionType, variant string, dst any) error {
	if err := validateUnionVariant(raw, unionType, variant); err != nil {
		return err
	}
	filtered, changed, err := filterExactStructJSON(raw, reflect.TypeOf(dst))
	if err == nil && changed {
		raw = filtered
	}
	return unmarshalJSONExact(raw, dst)
}

type exactStructMeta struct {
	fields        map[string]reflect.Type
	reachesStruct bool
}

var exactStructMetaByType sync.Map // reflect.Type -> *exactStructMeta

func getExactStructMeta(t reflect.Type) *exactStructMeta {
	if cached, ok := exactStructMetaByType.Load(t); ok {
		return cached.(*exactStructMeta)
	}
	meta := &exactStructMeta{fields: make(map[string]reflect.Type, t.NumField())}
	for i := range t.NumField() {
		sf := t.Field(i)
		if !sf.IsExported() && !sf.Anonymous {
			continue
		}
		tag := sf.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if name == "" {
			name = sf.Name
		}
		meta.fields[name] = sf.Type
		if typeHasStruct(sf.Type, map[reflect.Type]bool{}) {
			meta.reachesStruct = true
		}
	}
	exactStructMetaByType.Store(t, meta)
	return meta
}

func typeHasStruct(t reflect.Type, visiting map[reflect.Type]bool) bool {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Implements(unmarshalerType) || reflect.PointerTo(t).Implements(unmarshalerType) {
		return false
	}
	if visiting[t] {
		return false
	}
	visiting[t] = true
	defer delete(visiting, t)
	switch t.Kind() {
	case reflect.Struct:
		return true
	case reflect.Slice, reflect.Array, reflect.Map:
		return typeHasStruct(t.Elem(), visiting)
	default:
		return false
	}
}

// filterExactStructJSON strips case-distinct extension keys that case-fold to a
// declared Go struct JSON field name, preventing encoding/json's case-insensitive
// fallback from populating or overwriting exact fields.
func filterExactStructJSON(raw json.RawMessage, t reflect.Type) (json.RawMessage, bool, error) {
	if t == nil {
		return raw, false, nil
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if len(bytes.TrimSpace(raw)) == 0 || isJSONNull(raw) {
		return raw, false, nil
	}
	if t.Implements(unmarshalerType) || reflect.PointerTo(t).Implements(unmarshalerType) {
		return raw, false, nil
	}
	switch t.Kind() {
	case reflect.Struct:
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
			return raw, false, nil
		}
		meta := getExactStructMeta(t)
		changed := false
		for key, val := range obj {
			fieldType, exact := meta.fields[key]
			if !exact {
				for exactName := range meta.fields {
					if strings.EqualFold(key, exactName) {
						delete(obj, key)
						changed = true
						break
					}
				}
				continue
			}
			if typeHasStruct(fieldType, map[reflect.Type]bool{}) {
				filtered, subChanged, err := filterExactStructJSON(val, fieldType)
				if err == nil && subChanged {
					obj[key] = filtered
					changed = true
				}
			}
		}
		if !changed {
			return raw, false, nil
		}
		out, err := json.Marshal(obj)
		if err != nil {
			return raw, false, err
		}
		return out, true, nil
	case reflect.Slice, reflect.Array:
		if !typeHasStruct(t.Elem(), map[reflect.Type]bool{}) {
			return raw, false, nil
		}
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil || items == nil {
			return raw, false, nil
		}
		changed := false
		for i, item := range items {
			filtered, subChanged, err := filterExactStructJSON(item, t.Elem())
			if err == nil && subChanged {
				items[i] = filtered
				changed = true
			}
		}
		if !changed {
			return raw, false, nil
		}
		out, err := json.Marshal(items)
		if err != nil {
			return raw, false, err
		}
		return out, true, nil
	case reflect.Map:
		if !typeHasStruct(t.Elem(), map[reflect.Type]bool{}) {
			return raw, false, nil
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(raw, &m); err != nil || m == nil {
			return raw, false, nil
		}
		changed := false
		for k, item := range m {
			filtered, subChanged, err := filterExactStructJSON(item, t.Elem())
			if err == nil && subChanged {
				m[k] = filtered
				changed = true
			}
		}
		if !changed {
			return raw, false, nil
		}
		out, err := json.Marshal(m)
		if err != nil {
			return raw, false, err
		}
		return out, true, nil
	default:
		return raw, false, nil
	}
}

func decodeVariantFields(raw json.RawMessage, unionType, variant string) (map[string]json.RawMessage, error) {
	if len(bytes.TrimSpace(raw)) == 0 || isJSONNull(raw) {
		return nil, fmt.Errorf("%s.%s: expected JSON object, got empty or null", unionType, variant)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	return fields, nil
}

// validateClosedUnionVariant checks an object against a variant whose schema
// forbids additional properties: every field must be declared by the variant,
// and every required field must be present.
func validateClosedUnionVariant(raw json.RawMessage, unionType, variant string, body any) error {
	fields, err := decodeVariantFields(raw, unionType, variant)
	if err != nil {
		return err
	}
	known := closedVariantFields(body)
	for _, name := range sortedRawObjectKeys(fields) {
		if _, ok := known[name]; !ok {
			return fmt.Errorf("%s.%s: payload has undeclared field %q", unionType, variant, name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(known)) {
		if known[name] && (fields[name] == nil || isJSONNull(fields[name])) {
			return fmt.Errorf("%s.%s: missing required field %q", unionType, variant, name)
		}
	}
	return nil
}

func validateHookPosition(raw json.RawMessage, variant string) error {
	if len(bytes.TrimSpace(raw)) == 0 || isJSONNull(raw) {
		return fmt.Errorf("HookPosition.%s: expected a position, got empty or null", variant)
	}
	if variant == "HookPositionWord" {
		var word HookPositionWord
		if err := json.Unmarshal(raw, &word); err != nil {
			return err
		}
		if !word.Valid() {
			return fmt.Errorf("HookPosition.%s: unknown position word %q", variant, word)
		}
	}
	return nil
}

func validateUnionVariant(raw json.RawMessage, unionType, variant string) error {
	if len(bytes.TrimSpace(raw)) == 0 || isJSONNull(raw) {
		return fmt.Errorf("%s.%s: expected JSON object, got empty or null", unionType, variant)
	}
	fields, err := decodeUnionObject(raw)
	if err != nil {
		return fmt.Errorf("%s.%s: %w", unionType, variant, err)
	}
	return validateUnionVariantMap(fields, unionType, variant)
}

func isJSONNumberOrNull(v any) bool {
	if v == nil {
		return true
	}
	_, ok := v.(json.Number)
	return ok
}

func isMutationAppliedVariant(fields map[string]any, unionType, variant string) error {
	for _, req := range []string{"operation", "resource", "effect", "recovery", "credential_recoverable", "error"} {
		v, ok := fields[req]
		if !ok || v == nil {
			return fmt.Errorf("%s.%s: missing required field %q", unionType, variant, req)
		}
	}
	for _, reqStr := range []string{"operation", "resource", "recovery"} {
		s, ok := fields[reqStr].(string)
		if !ok || s == "" {
			return fmt.Errorf("%s.%s: field %q must be a non-empty string", unionType, variant, reqStr)
		}
	}
	if eff, ok := fields["effect"].(string); !ok || eff != string(Applied) {
		return fmt.Errorf("%s.%s: effect must be %q", unionType, variant, Applied)
	}
	if rec, ok := fields["credential_recoverable"].(bool); !ok || rec {
		return fmt.Errorf("%s.%s: credential_recoverable must be false", unionType, variant)
	}
	nested, ok := fields["error"].(map[string]any)
	if !ok || nested == nil {
		return fmt.Errorf("%s.%s: error must be an object", unionType, variant)
	}
	if code, ok := nested["code"].(string); !ok || code != string(MutationApplied) {
		return fmt.Errorf("%s.%s: error code must be %q", unionType, variant, MutationApplied)
	}
	if msg, ok := nested["message"].(string); !ok || nested["message"] == nil {
		return fmt.Errorf("%s.%s: error message must be a string", unionType, variant)
	} else {
		_ = msg
	}
	return nil
}

func isMetricSampleVariant(fields map[string]any) bool {
	labels, ok := fields["labels"].(map[string]any)
	if !ok || labels == nil {
		return false
	}
	for _, v := range labels {
		if _, ok := v.(string); !ok {
			return false
		}
	}
	if name, hasName := fields["name"]; hasName && name != nil {
		if _, ok := name.(string); !ok {
			return false
		}
	}
	value, hasValue := fields["value"]
	return hasValue && isJSONNumberOrNull(value)
}

func isMetricHistogramVariant(fields map[string]any) bool {
	labels, ok := fields["labels"].(map[string]any)
	if !ok || labels == nil {
		return false
	}
	for _, v := range labels {
		if _, ok := v.(string); !ok {
			return false
		}
	}
	buckets, ok := fields["buckets"].([]any)
	if !ok || buckets == nil {
		return false
	}
	for _, item := range buckets {
		bucket, ok := item.(map[string]any)
		if !ok || bucket == nil {
			return false
		}
		if _, ok := bucket["le"].(string); !ok {
			return false
		}
		count, hasCount := bucket["count"]
		if !hasCount || !isJSONNumberOrNull(count) {
			return false
		}
	}
	sumVal, hasSum := fields["sum"]
	countVal, hasCount := fields["count"]
	return hasSum && isJSONNumberOrNull(sumVal) && hasCount && isJSONNumberOrNull(countVal)
}

func validateUnionVariantMap(fields map[string]any, unionType, variant string) error {
	present := func(key string) bool {
		_, ok := fields[key]
		return ok
	}
	has := func(key string) bool {
		v, ok := fields[key]
		return ok && v != nil
	}
	// Discriminators are non-empty strings. Decoding null into a string would
	// succeed and leave it empty.
	stringVal := func(key string) (string, bool) {
		s, ok := fields[key].(string)
		if !ok {
			return "", false
		}
		return s, s != ""
	}
	switch unionType {
	case "DeleteKeysId409JSONResponseBody", "PatchKeysId409JSONResponseBody", "PostKeysIdRotate409JSONResponseBody":
		switch variant {
		case "MutationAppliedError":
			return isMutationAppliedVariant(fields, unionType, variant)
		case "Error":
			if code, ok := stringVal("code"); !ok || code == "" {
				return fmt.Errorf("%s.%s: missing required string field %q", unionType, variant, "code")
			}
			nested, ok := fields["error"].(map[string]any)
			if !ok || nested == nil {
				return fmt.Errorf("%s.%s: missing required object field %q", unionType, variant, "error")
			}
			if isMutationAppliedVariant(fields, unionType, variant) == nil {
				return fmt.Errorf("%s.%s: payload is a MutationAppliedError", unionType, variant)
			}
			return nil
		}
	case "ConfigSettingsMutationView":
		switch variant {
		case "ConfigDocumentMutationView":
			for _, req := range []string{"applied", "persisted", "config_version", "configuration"} {
				if !has(req) {
					return fmt.Errorf("%s.%s: missing required field %q", unionType, variant, req)
				}
			}
			return nil
		case "ConfigSettingsView":
			for _, req := range []string{"applied", "config_version", "settings"} {
				if !has(req) {
					return fmt.Errorf("%s.%s: missing required field %q", unionType, variant, req)
				}
			}
			// Only a payload that also satisfies every document field is the
			// document variant; settings views may carry configuration alone.
			if has("persisted") && has("configuration") {
				return fmt.Errorf("%s.%s: payload is a ConfigDocumentMutationView", unionType, variant)
			}
			return nil
		}
	case "AuditEvidenceView":
		kind, ok := stringVal("kind")
		if !ok {
			return fmt.Errorf("%s.%s: missing string discriminator %q", unionType, variant, "kind")
		}
		switch variant {
		case "AuditBreakView":
			if kind != "break" {
				return fmt.Errorf("%s.%s: expected kind %q, got %q", unionType, variant, "break", kind)
			}
			return nil
		case "AuditStampView":
			if kind == "break" {
				return fmt.Errorf("%s.%s: payload is an AuditBreakView", unionType, variant)
			}
			return nil
		}
	case "MetricFamily_Series_Item":
		switch variant {
		case "MetricSample":
			if !isMetricSampleVariant(fields) || isMetricHistogramVariant(fields) {
				return fmt.Errorf("%s.%s: payload is not a MetricSample", unionType, variant)
			}
			return nil
		case "MetricHistogram":
			if !isMetricHistogramVariant(fields) || isMetricSampleVariant(fields) {
				return fmt.Errorf("%s.%s: payload is not a MetricHistogram", unionType, variant)
			}
			return nil
		}
	case "LibraryCredentialView":
		binding, ok := stringVal("binding")
		if !ok {
			return fmt.Errorf("%s.%s: missing string discriminator %q", unionType, variant, "binding")
		}
		switch variant {
		case "LibraryCredentialView0":
			if binding != "none" {
				return fmt.Errorf("%s.%s: expected binding %q, got %q", unionType, variant, "none", binding)
			}
			return nil
		case "LibraryCredentialView1":
			if binding != "inline" {
				return fmt.Errorf("%s.%s: expected binding %q, got %q", unionType, variant, "inline", binding)
			}
			return nil
		case "LibraryCredentialView2":
			if binding != "instance" || !has("instance") {
				return fmt.Errorf("%s.%s: expected binding %q with instance", unionType, variant, "instance")
			}
			return nil
		}
	}
	_ = present
	// A template guard without a matching case must not pass unchecked.
	return fmt.Errorf("%s.%s: no variant check defined", unionType, variant)
}

// Check both inputs before the object merge can overwrite duplicate set keys.
func mergeConfigPatchRemovals(field string, current, update map[string]any) error {
	var paths []string
	var removals []any
	for _, edit := range []map[string]any{current, update} {
		set, _ := edit["set"].(map[string]any)
		for path := range set {
			paths = append(paths, path)
		}
		remove, _ := edit["remove"].([]any)
		for _, value := range remove {
			path, ok := value.(string)
			if !ok {
				return fmt.Errorf("%s: remove path must be a string", field)
			}
			paths = append(paths, path)
		}
		removals = append(removals, remove...)
	}

	slices.Sort(paths)
	seen := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		if _, ok := seen[path]; ok {
			return fmt.Errorf("%s: overlapping path %q", field, path)
		}
		// In RFC 6901, literal slashes separate tokens. Escaped slashes
		// are written as ~1, so they do not introduce ancestor boundaries.
		for i := range len(path) {
			if path[i] == '/' {
				if _, ok := seen[path[:i]]; ok {
					return fmt.Errorf("%s: overlapping paths %q and %q", field, path[:i], path)
				}
			}
		}
		seen[path] = struct{}{}
	}
	if update != nil && len(removals) > 0 {
		update["remove"] = removals
	}
	return nil
}

// Preserve earlier reset paths across merged document-mode updates.
func mergeConfigResetPaths(field string, base, patch map[string]any) error {
	baseVal, hasBase := base[field]
	patchVal, hasPatch := patch[field]
	if hasPatch && patchVal == nil {
		delete(patch, field)
		return nil
	}
	if !hasBase && !hasPatch {
		return nil
	}
	var merged []any
	seen := make(map[string]struct{})
	for _, raw := range []struct {
		present bool
		val     any
	}{{hasBase, baseVal}, {hasPatch, patchVal}} {
		if !raw.present || raw.val == nil {
			continue
		}
		items, ok := raw.val.([]any)
		if !ok {
			return fmt.Errorf("%s: reset paths must be an array of strings", field)
		}
		for _, item := range items {
			path, ok := item.(string)
			if !ok {
				return fmt.Errorf("%s: reset path must be a string", field)
			}
			if _, exists := seen[path]; exists {
				continue
			}
			seen[path] = struct{}{}
			merged = append(merged, path)
		}
	}
	if hasPatch && len(merged) > 0 {
		patch[field] = merged
	}
	return nil
}

// Decode a present field into fresh storage so a failed decode cannot mutate
// pointers, maps, or slices shared with the original receiver.
func decodeReplacementField[T any](raw []byte, field *T) error {
	var decoded T
	if err := unmarshalJSONExact(raw, &decoded); err != nil {
		return err
	}
	*field = decoded
	return nil
}

// unmarshalJSONResponse decodes a non-nullable top-level JSON response body,
// rejecting JSON `null` before delegating to unmarshalJSONExact.
func unmarshalJSONResponse(input []byte, output any) error {
	if bytes.Equal(bytes.TrimSpace(input), []byte("null")) {
		return fmt.Errorf("unexpected JSON null response body")
	}
	return unmarshalJSONExact(input, output)
}

// unmarshalJSONExact preserves number tokens in generic JSON values. Check
// syntax first to retain json.Unmarshal's single-document and invalid-input
// errors, including for union types with their own UnmarshalJSON methods.
func unmarshalJSONExact(input []byte, output any) error {
	if page, ok := output.(*AuditPageView); ok && page != nil {
		return unmarshalAuditPage(input, page, 0)
	}
	// encoding/json accepts quoted decimals and null into json.Number. A union
	// accessor must distinguish those tokens from its numeric arm.
	if _, numeric := output.(*json.Number); numeric {
		raw := bytes.Trim(input, " \t\r\n")
		if len(raw) != 0 && (raw[0] == '"' || raw[0] == 'n') && json.Valid(raw) {
			kind := "string"
			if raw[0] == 'n' {
				kind = "null"
			}
			return &json.UnmarshalTypeError{Value: kind, Type: reflect.TypeFor[json.Number]()}
		}
	}
	// UseNumber changes only how numbers decode into interface values. A
	// destination that cannot reach one decodes identically through
	// json.Unmarshal, which validates in place instead of copying the whole
	// document into a Decoder buffer first. Leading whitespace keeps the
	// Decoder path so error offsets stay relative to the same first byte.
	if len(input) > 0 && !isJSONSpace(input[0]) && !reachesGenericNumber(reflect.TypeOf(output)) {
		return json.Unmarshal(input, output)
	}
	if !json.Valid(input) {
		return json.Unmarshal(input, output)
	}
	decoder := json.NewDecoder(bytes.NewReader(input))
	decoder.UseNumber()
	return decoder.Decode(output)
}

func isJSONSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

var (
	unmarshalerType     = reflect.TypeFor[json.Unmarshaler]()
	genericNumberByType sync.Map // reflect.Type -> bool
)

// reachesGenericNumber reports whether decoding into a value of type t (a
// pointer, as every caller passes) could store a number in an interface
// value, the only place Decoder.UseNumber has any effect. Types with their own
// UnmarshalJSON receive raw bytes and choose their own decoding, so they do
// not propagate the setting. Unknown shapes answer true, keeping the Decoder.
func reachesGenericNumber(t reflect.Type) bool {
	if t == nil || t.Kind() != reflect.Pointer {
		return true
	}
	if cached, ok := genericNumberByType.Load(t); ok {
		return cached.(bool)
	}
	result := typeReachesGenericNumber(t.Elem(), map[reflect.Type]bool{})
	genericNumberByType.Store(t, result)
	return result
}

func typeReachesGenericNumber(t reflect.Type, visiting map[reflect.Type]bool) bool {
	if t.Implements(unmarshalerType) || reflect.PointerTo(t).Implements(unmarshalerType) {
		return false
	}
	if visiting[t] {
		// A recursive type reaches an interface only through some other
		// field, which the outer walk still visits.
		return false
	}
	visiting[t] = true
	defer delete(visiting, t)
	switch t.Kind() {
	case reflect.Interface:
		return true
	case reflect.Pointer, reflect.Slice, reflect.Array:
		return typeReachesGenericNumber(t.Elem(), visiting)
	case reflect.Map:
		return typeReachesGenericNumber(t.Key(), visiting) || typeReachesGenericNumber(t.Elem(), visiting)
	case reflect.Struct:
		for i := range t.NumField() {
			if typeReachesGenericNumber(t.Field(i).Type, visiting) {
				return true
			}
		}
		return false
	default:
		return false
	}
}
