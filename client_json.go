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
	switch trimJSONSpace(base)[0] {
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

// Match the typed patch projection before checking for overlaps. Repeated
// objects accumulate assignments, arrays replace, and null clears a pointer.
func decodeConfigDocumentBase(raw json.RawMessage) (map[string]any, error) {
	if isJSONNull(raw) {
		return nil, fmt.Errorf("expected a JSON object, got null")
	}
	base := make(map[string]any)
	err := visitJSONObject(raw, func(field string, value json.RawMessage) error {
		if field == "reset_document_paths" || field == "reset_providers_paths" {
			var paths *[]string
			if err := decodeNullableStringList(value, &paths); err != nil {
				return fmt.Errorf("%s: %w", field, err)
			}
		}
		if field != "document_patch" && field != "providers_patch" {
			var decoded any
			if err := unmarshalJSONExact(value, &decoded); err != nil {
				return err
			}
			base[field] = decoded
			return nil
		}
		if isJSONNull(value) {
			if field == "document_patch" {
				return fmt.Errorf("document_patch must be an object")
			}
			base[field] = nil
			return nil
		}
		edit, _ := base[field].(map[string]any)
		if edit == nil {
			edit = make(map[string]any)
			base[field] = edit
		}
		return visitJSONObject(value, func(member string, raw json.RawMessage) error {
			return addConfigPatchMember(edit, field, member, raw)
		})
	})
	return base, err
}

func addConfigPatchMember(edit map[string]any, field, member string, raw json.RawMessage) error {
	if member != "set" && member != "remove" {
		return fmt.Errorf("%s: undeclared field %q", field, member)
	}
	if isJSONNull(raw) {
		edit[member] = nil
		return nil
	}
	switch member {
	case "set":
		set, _ := edit[member].(map[string]any)
		if set == nil {
			set = make(map[string]any)
			edit[member] = set
		}
		return visitJSONObject(raw, func(path string, data json.RawMessage) error {
			if _, exists := set[path]; exists {
				return fmt.Errorf("%s: overlapping path %q", field, path)
			}
			var value any
			if err := unmarshalJSONExact(data, &value); err != nil {
				return err
			}
			set[path] = value
			return nil
		})
	case "remove":
		var paths []any
		if err := unmarshalJSONExact(raw, &paths); err != nil {
			return err
		}
		for _, path := range paths {
			if _, ok := path.(string); !ok {
				return fmt.Errorf("%s: remove path must be a string", field)
			}
		}
		edit[member] = paths
	}
	return nil
}

// The typed edit combines operations from every instance_edit object. Check
// every target member before allowing those operations into the same update.
func validateInstanceEditTargets(raw json.RawMessage, update map[string]any) error {
	return visitJSONObject(raw, func(field string, edit json.RawMessage) error {
		if field != "instance_edit" {
			return nil
		}
		return visitJSONObject(edit, func(key string, value json.RawMessage) error {
			switch key {
			case "kind", "id", "target_revision":
				if err := validateJSONStringEqualsRaw(value, update[key].(string)); err != nil {
					return fmt.Errorf("cannot merge instance edits with different %s; use From to replace the edit", key)
				}
			}
			return nil
		})
	})
}

func mergeConfigSettingsUnion(dst *json.RawMessage, value any, mode configSettingsMode) error {
	base := make(map[string]any)
	if *dst != nil {
		var err error
		if mode == configSettingsDocument {
			base, err = decodeConfigDocumentBase(*dst)
		} else {
			base, err = decodeUnionObject(*dst)
		}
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
	if mode == configSettingsRoot {
		// Both sides can contain raw section unions. Validate before
		// duplicate fields collapse or the update replaces a bad section.
		for _, raw := range []json.RawMessage{*dst, encoded} {
			if raw == nil {
				continue
			}
			if _, err := (PutConfigSettingsJSONBody{union: raw}).AsPutConfigSettingsJSONBody0(); err != nil {
				return err
			}
		}
	}
	patch, err := decodeUnionObject(encoded)
	if err != nil {
		return err
	}
	if mode == configSettingsInstance {
		update := patch["instance_edit"].(map[string]any)
		var currentEdit map[string]any
		if _, exists := base["instance_edit"]; exists {
			if err := validateInstanceEditTargets(*dst, update); err != nil {
				return err
			}
			// Decode the original wire data so repeated instance_edit, edit
			// and set objects contribute exactly what the accessor exposes.
			projected, err := (PutConfigSettingsJSONBody{union: *dst}).AsPutConfigSettingsJSONBody2()
			if err != nil {
				return err
			}
			currentEdit, err = encodeSettingsFields(projected.InstanceEdit.Edit)
			if err != nil {
				return err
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
				current, _ := base[field].(map[string]any)
				update, _ := patch[field].(map[string]any)
				hadOperations := len(update) > 0
				for _, member := range []string{"set", "remove"} {
					if update[member] == nil {
						delete(update, member)
					}
				}
				// Omit null-only provider updates, but still check stored paths.
				if update == nil || (field == "providers_patch" && hadOperations && len(update) == 0) {
					delete(patch, field)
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
	base := trimJSONSpace(*dst)
	if isJSONNull(patch) && json.Valid(base) && !isJSONNull(base) {
		// A null section preserves the edit already staged.
		if base[0] != '{' && base[0] != '[' {
			return fmt.Errorf("expected a root settings section to be an object or array")
		}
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

func trimJSONSpace(raw []byte) []byte {
	return bytes.Trim(raw, " \t\r\n")
}

func isJSONNull(raw []byte) bool {
	return bytes.Equal(trimJSONSpace(raw), []byte("null"))
}

func mergeAuditRecipeObject(dst *json.RawMessage, value AuditRecipeElement1) error {
	// Strings and null (from a nil map) are replaced outright. Validate
	// object members before a duplicate key or update can hide a bad value.
	if base := trimJSONSpace(*dst); len(base) > 0 && base[0] != '"' && !isJSONNull(base) {
		if _, err := (AuditRecipeElement{union: base}).AsAuditRecipeElement1(); err != nil {
			return err
		}
	}
	return mergeUnionJSON(dst, value, "")
}

// validateAuditRecipe rejects a null audit recipe value, and a null member of
// an object element (across every duplicate key), which a string map would
// otherwise decode as "".
func validateAuditRecipe(raw json.RawMessage) error {
	if isJSONNull(raw) {
		return fmt.Errorf("expected an audit recipe value, got null")
	}
	if trimmed := trimJSONSpace(raw); len(trimmed) == 0 || trimmed[0] != '{' {
		return nil
	}
	if !json.Valid(raw) {
		return json.Unmarshal(raw, new(map[string]json.RawMessage))
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if tok != json.Delim('{') {
		return nil
	}
	for dec.More() {
		kTok, err := dec.Token()
		if err != nil {
			return err
		}
		name, ok := kTok.(string)
		if !ok {
			return fmt.Errorf("expected JSON object key")
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return err
		}
		if isJSONNull(val) {
			return fmt.Errorf("audit recipe member %q must be a string, got null", name)
		}
	}
	_, err = dec.Token()
	return err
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

func mergeConfigInputLimitUnion[T any](dst *json.RawMessage, value T) error {
	patch, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if *dst == nil {
		*dst = patch
		return nil
	}
	entries, err := decodeVariantFieldEntries(*dst, "ConfigInputLimit", reflect.TypeOf(value).Name())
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
	for _, entry := range entries {
		required, ok := known[entry.key]
		if !ok {
			return fmt.Errorf("cannot merge %q limit into a limit with %q; use From to switch variants", metric, entry.key)
		}
		// A patch can supply an absent field, but decoding into a scalar
		// silently ignores an explicit null, even before a duplicate.
		if required && isJSONNull(entry.val) {
			return fmt.Errorf("required limit field %q cannot be null", entry.key)
		}
	}
	if err := unmarshalJSONExact(*dst, new(T)); err != nil {
		return err
	}
	merged, err := mergeUnionDocuments(*dst, patch)
	if err == nil {
		*dst = merged
	}
	return err
}

// mergeUnionVariant merges into an empty union or one that already holds the
// same variant, and commits the result only if it is still that variant.
func mergeUnionVariant[T any](dst *json.RawMessage, value T, unionType, variant string) error {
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
			if err := validateUnionVariantFields(*dst, baseObj, unionType, variant); err != nil {
				return fmt.Errorf("cannot merge %s into a different variant; use From to switch variants: %w", variant, err)
			}
			// Check the original bytes against the same generated type as As.
			// The map has already lost earlier duplicates, and the patch may
			// overwrite fields that aren't needed to identify the variant.
			if err := unmarshalJSONResponse(*dst, new(T)); err != nil {
				return fmt.Errorf("cannot merge %s: %w", variant, err)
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
	return unmarshalJSONResponse(raw, dst)
}

type exactStructField struct {
	typ       reflect.Type
	hasStruct bool
}

type exactStructMeta struct {
	fields map[string]exactStructField
	names  []string
}

func (m *exactStructMeta) foldsToDeclared(key string) bool {
	for _, exactName := range m.names {
		if strings.EqualFold(key, exactName) {
			return true
		}
	}
	return false
}

var exactStructMetaByType sync.Map // reflect.Type -> *exactStructMeta

func getExactStructMeta(t reflect.Type) *exactStructMeta {
	if cached, ok := exactStructMetaByType.Load(t); ok {
		return cached.(*exactStructMeta)
	}
	fields := make(map[string]exactStructField, t.NumField())
	collectExactStructFields(t, fields, map[reflect.Type]bool{})
	names := make([]string, 0, len(fields))
	for name := range fields {
		names = append(names, name)
	}
	slices.Sort(names)
	meta := &exactStructMeta{fields: fields, names: names}
	exactStructMetaByType.Store(t, meta)
	return meta
}

func collectExactStructFields(t reflect.Type, out map[string]exactStructField, visiting map[reflect.Type]bool) {
	if visiting[t] {
		return
	}
	visiting[t] = true
	defer delete(visiting, t)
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
		if sf.Anonymous && name == "" {
			ft := sf.Type
			if ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct && !ft.Implements(unmarshalerType) && !reflect.PointerTo(ft).Implements(unmarshalerType) {
				collectExactStructFields(ft, out, visiting)
				continue
			}
		}
		if !sf.IsExported() {
			continue
		}
		if name == "" {
			name = sf.Name
		}
		out[name] = exactStructField{
			typ:       sf.Type,
			hasStruct: typeHasStruct(sf.Type, map[reflect.Type]bool{}),
		}
	}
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
	if t == nil || len(trimJSONSpace(raw)) == 0 || isJSONNull(raw) || !json.Valid(raw) {
		return raw, false, nil
	}
	return filterExactStructJSONValid(raw, t)
}

func filterExactStructJSONValid(raw json.RawMessage, t reflect.Type) (json.RawMessage, bool, error) {
	if t == nil {
		return raw, false, nil
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if len(trimJSONSpace(raw)) == 0 || isJSONNull(raw) {
		return raw, false, nil
	}
	if t.Implements(unmarshalerType) || reflect.PointerTo(t).Implements(unmarshalerType) {
		return raw, false, nil
	}
	switch t.Kind() {
	case reflect.Struct:
		return filterExactStructObject(raw, getExactStructMeta(t))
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
			filtered, subChanged, err := filterExactStructJSONValid(item, t.Elem())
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
		return filterExactJSONMap(raw, t.Elem())
	default:
		return raw, false, nil
	}
}

func filterExactStructObject(raw json.RawMessage, meta *exactStructMeta) (json.RawMessage, bool, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return raw, false, nil
	}
	type pair struct {
		key string
		val json.RawMessage
	}
	var pairs []pair
	changed := false
	for dec.More() {
		kTok, err := dec.Token()
		if err != nil {
			return raw, false, nil
		}
		key, ok := kTok.(string)
		if !ok {
			return raw, false, nil
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return raw, false, nil
		}
		field, exact := meta.fields[key]
		if !exact {
			if meta.foldsToDeclared(key) {
				changed = true
				continue
			}
			pairs = append(pairs, pair{key: key, val: val})
			continue
		}
		if field.hasStruct {
			filtered, subChanged, err := filterExactStructJSONValid(val, field.typ)
			if err == nil && subChanged {
				val = filtered
				changed = true
			}
		}
		pairs = append(pairs, pair{key: key, val: val})
	}
	if _, err := dec.Token(); err != nil {
		return raw, false, nil
	}
	if len(trimJSONSpace(raw[dec.InputOffset():])) != 0 {
		return raw, false, nil
	}
	if !changed {
		return raw, false, nil
	}
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, p := range pairs {
		if i > 0 {
			buf.WriteByte(',')
		}
		encodedKey, err := json.Marshal(p.key)
		if err != nil {
			return raw, false, err
		}
		buf.Write(encodedKey)
		buf.WriteByte(':')
		buf.Write(p.val)
	}
	buf.WriteByte('}')
	return buf.Bytes(), true, nil
}

func filterExactJSONMap(raw json.RawMessage, elemType reflect.Type) (json.RawMessage, bool, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return raw, false, nil
	}
	type pair struct {
		key string
		val json.RawMessage
	}
	var pairs []pair
	changed := false
	for dec.More() {
		kTok, err := dec.Token()
		if err != nil {
			return raw, false, nil
		}
		key, ok := kTok.(string)
		if !ok {
			return raw, false, nil
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return raw, false, nil
		}
		filtered, subChanged, err := filterExactStructJSONValid(val, elemType)
		if err == nil && subChanged {
			val = filtered
			changed = true
		}
		pairs = append(pairs, pair{key: key, val: val})
	}
	if _, err := dec.Token(); err != nil {
		return raw, false, nil
	}
	if len(trimJSONSpace(raw[dec.InputOffset():])) != 0 {
		return raw, false, nil
	}
	if !changed {
		return raw, false, nil
	}
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, p := range pairs {
		if i > 0 {
			buf.WriteByte(',')
		}
		encodedKey, err := json.Marshal(p.key)
		if err != nil {
			return raw, false, err
		}
		buf.Write(encodedKey)
		buf.WriteByte(':')
		buf.Write(p.val)
	}
	buf.WriteByte('}')
	return buf.Bytes(), true, nil
}

type rawObjectEntry struct {
	key string
	val json.RawMessage
}

// encoding/json silently ignores null for scalar fields. Check each occurrence
// against the selected arm's exact JSON names, leaving pointers and extensions alone.
func (m *exactStructMeta) nullScalar(entry rawObjectEntry) bool {
	if !isJSONNull(entry.val) {
		return false
	}
	field, ok := m.fields[entry.key]
	if !ok {
		return false
	}
	switch field.typ.Kind() {
	case reflect.Bool, reflect.String, reflect.Uint64:
		return true
	}
	return false
}

func decodeVariantFieldEntries(raw json.RawMessage, unionType, variant string) ([]rawObjectEntry, error) {
	if len(trimJSONSpace(raw)) == 0 || isJSONNull(raw) {
		return nil, fmt.Errorf("%s.%s: expected JSON object, got empty or null", unionType, variant)
	}
	var entries []rawObjectEntry
	err := visitJSONObject(raw, func(key string, val json.RawMessage) error {
		entries = append(entries, rawObjectEntry{key: key, val: val})
		return nil
	})
	return entries, err
}

// visitJSONObject visits every member in wire order, including duplicate keys.
// Like unmarshaling into a map, null has no members.
func visitJSONObject(raw []byte, visit func(string, json.RawMessage) error) error {
	if isJSONNull(raw) {
		return nil
	}
	if !json.Valid(raw) {
		return json.Unmarshal(raw, new(json.RawMessage))
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if tok != json.Delim('{') {
		return json.Unmarshal(raw, new(map[string]json.RawMessage))
	}
	for dec.More() {
		kTok, err := dec.Token()
		if err != nil {
			return err
		}
		key, ok := kTok.(string)
		if !ok {
			return fmt.Errorf("expected JSON object key")
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return err
		}
		if err := visit(key, val); err != nil {
			return err
		}
	}
	_, err = dec.Token()
	return err
}

// validateClosedUnionVariant checks an object against a variant whose schema
// forbids additional properties: every field must be declared by the variant,
// every required field must be present, and nested closed objects and string
// lists enforce the same exact-key and non-null element rules across every
// occurrence of duplicate keys.
func validateClosedUnionVariant(raw json.RawMessage, unionType, variant string, body any) error {
	return validateClosedStructValue(raw, unionType, variant, reflect.TypeOf(body))
}

func validateClosedStructValue(raw json.RawMessage, unionType, variant string, t reflect.Type) error {
	if t == nil {
		return nil
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Implements(unmarshalerType) || reflect.PointerTo(t).Implements(unmarshalerType) {
		// Root sections store raw JSON. Their unmarshaler accepts scalars
		// even though the only section arms are objects and arrays.
		if variant == "PutConfigSettingsJSONBody0" {
			if section := trimJSONSpace(raw); len(section) == 0 || (section[0] != '{' && section[0] != '[') {
				return fmt.Errorf("%s.%s: expected an object or array for %s", unionType, variant, t)
			}
		}
		return nil
	}
	switch t.Kind() {
	case reflect.Slice:
		if t.Elem().Kind() == reflect.String {
			var parsed *[]string
			if err := decodeNullableStringList(raw, &parsed); err != nil {
				return fmt.Errorf("%s.%s: %w", unionType, variant, err)
			}
		}
		return nil
	case reflect.Map:
		if t.Elem().Kind() == reflect.String {
			var parsed *map[string]string
			if err := decodeNullableStringMap(raw, &parsed); err != nil {
				return fmt.Errorf("%s.%s: %w", unionType, variant, err)
			}
		}
		return nil
	case reflect.Struct:
		entries, err := decodeVariantFieldEntries(raw, unionType, variant)
		if err != nil {
			return err
		}
		type closedField struct {
			typ      reflect.Type
			required bool
		}
		known := make(map[string]closedField, t.NumField())
		for i := range t.NumField() {
			sf := t.Field(i)
			name, options, _ := strings.Cut(sf.Tag.Get("json"), ",")
			known[name] = closedField{
				typ:      sf.Type,
				required: options != "omitempty",
			}
		}
		for _, entry := range entries {
			if _, ok := known[entry.key]; !ok {
				return fmt.Errorf("%s.%s: payload has undeclared field %q", unionType, variant, entry.key)
			}
		}
		seen := make(map[string]json.RawMessage, len(entries))
		for _, entry := range entries {
			info := known[entry.key]
			seen[entry.key] = entry.val
			if info.required && isJSONNull(entry.val) {
				return fmt.Errorf("%s.%s: missing required field %q", unionType, variant, entry.key)
			}
			if !isJSONNull(entry.val) {
				if err := validateClosedStructValue(entry.val, unionType, variant, info.typ); err != nil {
					return err
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(known)) {
			info := known[name]
			val, present := seen[name]
			if info.required && (!present || isJSONNull(val)) {
				return fmt.Errorf("%s.%s: missing required field %q", unionType, variant, name)
			}
		}
		return nil
	default:
		return nil
	}
}

func validateHookPosition(raw json.RawMessage, variant string) error {
	if len(trimJSONSpace(raw)) == 0 || isJSONNull(raw) {
		return fmt.Errorf("HookPosition.%s: expected a position, got empty or null", variant)
	}
	if variant == "HookPositionWord" {
		var word HookPositionWord
		if err := json.Unmarshal(raw, &word); err != nil {
			return err
		}
		return validateHookPositionWord(word)
	}
	return nil
}

func validateHookPositionWord(word HookPositionWord) error {
	if !word.Valid() {
		return fmt.Errorf("HookPosition.HookPositionWord: unknown position word %q", word)
	}
	return nil
}

func validateUnionVariant(raw json.RawMessage, unionType, variant string) error {
	fields, err := decodeUnionObject(raw)
	if err != nil {
		return fmt.Errorf("%s.%s: %w", unionType, variant, err)
	}
	return validateUnionVariantFields(raw, fields, unionType, variant)
}

func validateUnionVariantFields(raw json.RawMessage, fields map[string]any, unionType, variant string) error {
	entries, err := decodeVariantFieldEntries(raw, unionType, variant)
	if err != nil {
		return fmt.Errorf("%s.%s: %w", unionType, variant, err)
	}
	projected, err := validateUnionVariantEntries(entries, unionType, variant)
	if err != nil {
		return err
	}
	if variant == "Error" {
		// Keep the projected details in the merge base alongside extensions.
		// Only classification needs the projected scalars.
		nested, _ := projected["error"].(map[string]any)
		if details, ok := nested["details"]; ok {
			fields["error"].(map[string]any)["details"] = details
		}
		fields = maps.Clone(fields)
	}
	maps.Copy(fields, projected)
	return validateUnionVariantMap(fields, unionType, variant)
}

func validateMetricFloatRaw(raw json.RawMessage) error {
	// Metric fields are nullable float64s. A valid JSON number can overflow.
	var value *float64
	return json.Unmarshal(raw, &value)
}

func validateJSONStringRaw(raw json.RawMessage, nonEmpty bool) error {
	if isJSONNull(raw) {
		return fmt.Errorf("expected a JSON string, got null")
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return err
	}
	if nonEmpty && s == "" {
		return fmt.Errorf("expected a non-empty JSON string")
	}
	return nil
}

func validateJSONStringEqualsRaw(raw json.RawMessage, want string) error {
	if isJSONNull(raw) {
		return fmt.Errorf("expected %q, got null", want)
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return err
	}
	if s != want {
		return fmt.Errorf("expected %q, got %q", want, s)
	}
	return nil
}

func validateJSONFalseRaw(raw json.RawMessage) error {
	if isJSONNull(raw) {
		return fmt.Errorf("expected false, got null")
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		return err
	}
	if b {
		return fmt.Errorf("expected false, got true")
	}
	return nil
}

func validateMetricBucketsRaw(raw json.RawMessage, unionType, variant string) error {
	if isJSONNull(raw) {
		return fmt.Errorf("buckets must be an array, got null")
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return err
	}
	for _, item := range items {
		entries, err := decodeVariantFieldEntries(item, unionType, variant)
		if err != nil {
			return err
		}
		var hasLe, hasCount bool
		for _, entry := range entries {
			switch entry.key {
			case "le":
				if err := validateJSONStringRaw(entry.val, false); err != nil {
					return err
				}
				hasLe = true
			case "count":
				if err := validateMetricFloatRaw(entry.val); err != nil {
					return err
				}
				hasCount = true
			}
		}
		if !hasLe || !hasCount {
			return fmt.Errorf("bucket requires le and count")
		}
	}
	return nil
}

func validateMutationAppliedErrorObjectRaw(raw json.RawMessage, unionType, variant string) error {
	entries, err := decodeVariantFieldEntries(raw, unionType, variant)
	if err != nil {
		return fmt.Errorf("%s.%s: error must be an object", unionType, variant)
	}
	var hasCode, hasMessage bool
	for _, entry := range entries {
		switch entry.key {
		case "code":
			if err := validateJSONStringEqualsRaw(entry.val, string(MutationApplied)); err != nil {
				return fmt.Errorf("%s.%s: error code must be %q", unionType, variant, MutationApplied)
			}
			hasCode = true
		case "message":
			if err := validateJSONStringRaw(entry.val, false); err != nil {
				return fmt.Errorf("%s.%s: error message must be a string", unionType, variant)
			}
			hasMessage = true
		}
	}
	if !hasCode {
		return fmt.Errorf("%s.%s: error code must be %q", unionType, variant, MutationApplied)
	}
	if !hasMessage {
		return fmt.Errorf("%s.%s: error message must be a string", unionType, variant)
	}
	return nil
}

// validateUnionVariantEntries validates every wire occurrence of a variant's
// matched fields so earlier duplicate keys cannot smuggle invalid values
// (such as null string-map entries or conflicting nested struct fields) past
// last-key-wins map validation and into encoding/json's map/struct merging.
// It returns the fields whose projection can differ from the last wire value.
func validateUnionVariantEntries(entries []rawObjectEntry, unionType, variant string) (map[string]any, error) {
	switch unionType {
	case "DeleteKeysId409JSONResponseBody", "PatchKeysId409JSONResponseBody", "PostKeysIdRotate409JSONResponseBody":
		switch variant {
		case "MutationAppliedError":
			for _, entry := range entries {
				switch entry.key {
				case "operation", "resource", "recovery":
					if err := validateJSONStringRaw(entry.val, true); err != nil {
						return nil, fmt.Errorf("%s.%s: field %q must be a non-empty string", unionType, variant, entry.key)
					}
				case "effect":
					if err := validateJSONStringEqualsRaw(entry.val, string(Applied)); err != nil {
						return nil, fmt.Errorf("%s.%s: effect must be %q", unionType, variant, Applied)
					}
				case "credential_recoverable":
					if err := validateJSONFalseRaw(entry.val); err != nil {
						return nil, fmt.Errorf("%s.%s: credential_recoverable must be false", unionType, variant)
					}
				case "error":
					if err := validateMutationAppliedErrorObjectRaw(entry.val, unionType, variant); err != nil {
						return nil, err
					}
				}
			}
			return nil, nil
		case "Error":
			errorFields := getExactStructMeta(reflect.TypeOf(Error{}.Error))
			projected := make(map[string]any)
			var mergedError map[string]any
			var details map[string]any
			for _, entry := range entries {
				switch entry.key {
				case "code":
					if err := validateJSONStringRaw(entry.val, true); err != nil {
						return nil, fmt.Errorf("%s.%s: missing required string field %q", unionType, variant, "code")
					}
				case "effect", "operation", "resource", "recovery", "credential_recoverable":
					// Null does not overwrite a string or bool in MutationAppliedError.
					if !isJSONNull(entry.val) {
						var value any
						if err := unmarshalJSONExact(entry.val, &value); err != nil {
							return nil, err
						}
						projected[entry.key] = value
					}
				case "error":
					sub, err := decodeVariantFieldEntries(entry.val, unionType, variant)
					if err != nil {
						return nil, fmt.Errorf("%s.%s: missing required object field %q", unionType, variant, "error")
					}
					if mergedError == nil {
						mergedError = make(map[string]any)
						projected["error"] = mergedError
					}
					for _, member := range sub {
						if errorFields.nullScalar(member) {
							return nil, fmt.Errorf("%s.%s: error.%s cannot be null", unionType, variant, member.key)
						}
						if member.key == "details" {
							if err := unmarshalJSONExact(member.val, &details); err != nil {
								return nil, err
							}
							continue
						}
						if member.key != "code" && member.key != "message" {
							continue
						}
						var value string
						if err := json.Unmarshal(member.val, &value); err != nil {
							return nil, err
						}
						mergedError[member.key] = value
					}
				}
			}
			if details != nil {
				mergedError["details"] = details
			}
			return projected, nil
		}
	case "ConfigSettingsMutationView":
		// Both arms require a uint64. Check before duplicate keys collapse.
		for _, entry := range entries {
			if entry.key != "config_version" {
				continue
			}
			if isJSONNull(entry.val) {
				return nil, fmt.Errorf("%s.%s: missing required field %q", unionType, variant, entry.key)
			}
			var version uint64
			if err := json.Unmarshal(entry.val, &version); err != nil {
				return nil, fmt.Errorf("%s.%s: invalid config_version: %w", unionType, variant, err)
			}
		}
		switch variant {
		case "ConfigDocumentMutationView":
			var configuration map[string]any
			for _, entry := range entries {
				switch entry.key {
				case "applied", "persisted":
					var b bool
					if isJSONNull(entry.val) || json.Unmarshal(entry.val, &b) != nil {
						return nil, fmt.Errorf("%s.%s: payload is not a ConfigDocumentMutationView", unionType, variant)
					}
				case "configuration":
					// Decode into the same map across occurrences. A repeated
					// key replaces its entire value, including nested objects.
					if isJSONNull(entry.val) || unmarshalJSONExact(entry.val, &configuration) != nil {
						return nil, fmt.Errorf("%s.%s: payload is not a ConfigDocumentMutationView", unionType, variant)
					}
				case "note":
					if err := validateJSONStringRaw(entry.val, false); err != nil {
						return nil, fmt.Errorf("%s.%s: payload is not a ConfigDocumentMutationView", unionType, variant)
					}
				case "reload_to_apply":
					var items *[]string
					if err := decodeNullableStringList(entry.val, &items); err != nil {
						return nil, fmt.Errorf("%s.%s: invalid reload_to_apply: %w", unionType, variant, err)
					}
				}
			}
			if configuration != nil {
				return map[string]any{"configuration": configuration}, nil
			}
			return nil, nil
		case "ConfigSettingsView":
			var configuration map[string]any
			for _, entry := range entries {
				switch entry.key {
				case "applied", "settings":
					if isJSONNull(entry.val) {
						return nil, fmt.Errorf("%s.%s: missing required field %q", unionType, variant, entry.key)
					}
				case "configuration":
					if err := unmarshalJSONExact(entry.val, &configuration); err != nil {
						return nil, fmt.Errorf("%s.%s: invalid configuration: %w", unionType, variant, err)
					}
				case "note", "desired_revision", "desired_status", "settings_source":
					var value *string
					if err := json.Unmarshal(entry.val, &value); err != nil {
						return nil, fmt.Errorf("%s.%s: invalid %s: %w", unionType, variant, entry.key, err)
					}
				case "reload_to_apply":
					var items *[]string
					if err := decodeNullableStringList(entry.val, &items); err != nil {
						return nil, fmt.Errorf("%s.%s: invalid reload_to_apply: %w", unionType, variant, err)
					}
				}
			}
			if configuration != nil {
				return map[string]any{"configuration": configuration}, nil
			}
			return nil, nil
		}
	case "AuditEvidenceView":
		arm := reflect.TypeFor[AuditStampView]()
		if variant == "AuditBreakView" {
			arm = reflect.TypeFor[AuditBreakView]()
		}
		fields := getExactStructMeta(arm)
		for _, entry := range entries {
			if fields.nullScalar(entry) {
				return nil, fmt.Errorf("%s.%s: field %q cannot be null", unionType, variant, entry.key)
			}
			switch entry.key {
			case "node_seq":
				var seq *uint64
				if err := json.Unmarshal(entry.val, &seq); err != nil {
					return nil, fmt.Errorf("%s.%s: invalid node_seq: %w", unionType, variant, err)
				}
			case "kind":
				switch variant {
				case "AuditBreakView":
					if err := validateJSONStringEqualsRaw(entry.val, "break"); err != nil {
						return nil, fmt.Errorf("%s.%s: expected kind %q", unionType, variant, "break")
					}
				case "AuditStampView":
					if err := validateJSONStringRaw(entry.val, true); err != nil {
						return nil, fmt.Errorf("%s.%s: missing string discriminator %q", unionType, variant, "kind")
					}
					var kind string
					_ = json.Unmarshal(entry.val, &kind)
					if kind == "break" {
						return nil, fmt.Errorf("%s.%s: payload is an AuditBreakView", unionType, variant)
					}
				}
			}
		}
		return nil, nil
	case "MetricFamily_Series_Item":
		// Like the typed map projection, keep disjoint labels and let
		// later occurrences replace individual values.
		var labels map[string]any
		for _, entry := range entries {
			if entry.key != "labels" {
				continue
			}
			var parsed map[string]string
			if err := decodeStringMap(entry.val, &parsed); err != nil {
				return nil, fmt.Errorf("%s.%s: invalid labels: %w", unionType, variant, err)
			}
			if parsed == nil {
				return nil, fmt.Errorf("%s.%s: labels must be an object, got null", unionType, variant)
			}
			if labels == nil {
				labels = make(map[string]any, len(parsed))
			}
			for key, value := range parsed {
				labels[key] = value
			}
		}
		switch variant {
		case "MetricSample":
			for _, entry := range entries {
				switch entry.key {
				case "name":
					if err := validateJSONStringRaw(entry.val, false); err != nil {
						return nil, fmt.Errorf("%s.%s: payload is not a MetricSample: %w", unionType, variant, err)
					}
				case "value":
					if err := validateMetricFloatRaw(entry.val); err != nil {
						return nil, fmt.Errorf("%s.%s: payload is not a MetricSample: %w", unionType, variant, err)
					}
				}
			}
			return map[string]any{"labels": labels}, nil
		case "MetricHistogram":
			for _, entry := range entries {
				switch entry.key {
				case "buckets":
					if err := validateMetricBucketsRaw(entry.val, unionType, variant); err != nil {
						return nil, fmt.Errorf("%s.%s: payload is not a MetricHistogram: %w", unionType, variant, err)
					}
				case "sum", "count":
					if err := validateMetricFloatRaw(entry.val); err != nil {
						return nil, fmt.Errorf("%s.%s: payload is not a MetricHistogram: %w", unionType, variant, err)
					}
				}
			}
			return map[string]any{"labels": labels}, nil
		}
	case "LibraryCredentialView":
		switch variant {
		case "LibraryCredentialView0":
			for _, entry := range entries {
				if entry.key == "binding" {
					if err := validateJSONStringEqualsRaw(entry.val, "none"); err != nil {
						return nil, fmt.Errorf("%s.%s: expected binding %q", unionType, variant, "none")
					}
				}
			}
			return nil, nil
		case "LibraryCredentialView1":
			for _, entry := range entries {
				if entry.key == "binding" {
					if err := validateJSONStringEqualsRaw(entry.val, "inline"); err != nil {
						return nil, fmt.Errorf("%s.%s: expected binding %q", unionType, variant, "inline")
					}
				}
			}
			return nil, nil
		case "LibraryCredentialView2":
			for _, entry := range entries {
				switch entry.key {
				case "binding":
					if err := validateJSONStringEqualsRaw(entry.val, "instance"); err != nil {
						return nil, fmt.Errorf("%s.%s: expected binding %q with instance", unionType, variant, "instance")
					}
				case "instance":
					if err := validateJSONStringRaw(entry.val, false); err != nil {
						return nil, fmt.Errorf("%s.%s: expected binding %q with instance", unionType, variant, "instance")
					}
				}
			}
			return nil, nil
		}
	}
	return nil, fmt.Errorf("%s.%s: no variant check defined", unionType, variant)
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
	if name, hasName := fields["name"]; hasName {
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
		// Both variants decode applied and config_version identically. Only
		// settings permits an explicit null note, even with document metadata.
		_, persistedOK := fields["persisted"].(bool)
		_, configurationOK := fields["configuration"].(map[string]any)
		_, noteString := fields["note"].(string)
		document := persistedOK && configurationOK && (!present("note") || noteString)
		switch variant {
		case "ConfigDocumentMutationView":
			for _, req := range []string{"applied", "persisted", "config_version", "configuration"} {
				if !has(req) {
					return fmt.Errorf("%s.%s: missing required field %q", unionType, variant, req)
				}
			}
			if !document {
				return fmt.Errorf("%s.%s: payload is not a ConfigDocumentMutationView", unionType, variant)
			}
			return nil
		case "ConfigSettingsView":
			for _, req := range []string{"applied", "config_version", "settings"} {
				if !has(req) {
					return fmt.Errorf("%s.%s: missing required field %q", unionType, variant, req)
				}
			}
			if document {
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
			if !isMetricSampleVariant(fields) {
				return fmt.Errorf("%s.%s: payload is not a MetricSample", unionType, variant)
			}
			return nil
		case "MetricHistogram":
			if !isMetricHistogramVariant(fields) {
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
	if filtered, changed, err := filterExactStructJSON(raw, reflect.TypeFor[T]()); err != nil {
		return err
	} else if changed {
		raw = filtered
	}
	var decoded T
	if err := unmarshalJSONExact(raw, &decoded); err != nil {
		return err
	}
	*field = decoded
	return nil
}

// decodeNullableStringList decodes a nullable JSON array of strings into
// *[]string, rejecting null elements while preserving the distinction between a
// null list (nil pointer) and an empty list (non-nil pointer to empty slice).
func decodeNullableStringList(raw []byte, field **[]string) error {
	if isJSONNull(raw) {
		*field = nil
		return nil
	}
	var items []*string
	if err := json.Unmarshal(raw, &items); err != nil {
		return err
	}
	values := make([]string, len(items))
	for i, item := range items {
		if item == nil {
			return fmt.Errorf("element %d must be a string, got null", i)
		}
		values[i] = *item
	}
	*field = &values
	return nil
}

// decodeNullableStringMap decodes a nullable JSON object of string values into
// *map[string]string, rejecting null member values across every duplicate key
// while preserving the distinction between a null map (nil pointer) and an
// empty map (non-nil pointer to empty map).
func decodeNullableStringMap(raw []byte, field **map[string]string) error {
	if isJSONNull(raw) {
		*field = nil
		return nil
	}
	if !json.Valid(raw) {
		return json.Unmarshal(raw, new(map[string]string))
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if tok != json.Delim('{') {
		return json.Unmarshal(raw, new(map[string]string))
	}
	values := make(map[string]string)
	for dec.More() {
		kTok, err := dec.Token()
		if err != nil {
			return err
		}
		key, ok := kTok.(string)
		if !ok {
			return fmt.Errorf("expected JSON object key")
		}
		var val *string
		if err := dec.Decode(&val); err != nil {
			return err
		}
		if val == nil {
			return fmt.Errorf("entry %q must be a string, got null", key)
		}
		values[key] = *val
	}
	if _, err := dec.Token(); err != nil {
		return err
	}
	*field = &values
	return nil
}

// decodeStringMap decodes a JSON object of string values into map[string]string,
// rejecting null member values while decoding JSON null as a nil map.
func decodeStringMap(raw []byte, field *map[string]string) error {
	var parsed *map[string]string
	if err := decodeNullableStringMap(raw, &parsed); err != nil {
		return err
	}
	if parsed == nil {
		*field = nil
		return nil
	}
	*field = *parsed
	return nil
}

type nullableStringListField struct {
	target **[]string
}

func (f *nullableStringListField) UnmarshalJSON(data []byte) error {
	return decodeNullableStringList(data, f.target)
}

type stringListField struct {
	target *[]string
}

func (f *stringListField) UnmarshalJSON(data []byte) error {
	var parsed *[]string
	if err := decodeNullableStringList(data, &parsed); err != nil {
		return err
	}
	if parsed == nil {
		*f.target = nil
		return nil
	}
	*f.target = *parsed
	return nil
}

var (
	adminReqFields     = indexJSONFields[AdminReq]()
	keyAdminViewFields = indexJSONFields[KeyAdminView]()
)

// UnmarshalJSON rejects null verb entries and ignores case-colliding keys.
func (req *AdminReq) UnmarshalJSON(data []byte) error {
	if isJSONNull(data) {
		return nil
	}
	if !json.Valid(data) {
		return json.Unmarshal(data, new(json.RawMessage))
	}
	staged := *req
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := adminReqFields.decode(decoder, &staged, "admin grant", map[string]any{
		"verbs": &nullableStringListField{target: &staged.Verbs},
	}); err != nil {
		return err
	}
	*req = staged
	return nil
}

// UnmarshalJSON rejects null verb entries and ignores case-colliding keys.
func (view *KeyAdminView) UnmarshalJSON(data []byte) error {
	if isJSONNull(data) {
		return nil
	}
	if !json.Valid(data) {
		return json.Unmarshal(data, new(json.RawMessage))
	}
	staged := *view
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := keyAdminViewFields.decode(decoder, &staged, "admin grant", map[string]any{
		"verbs": &stringListField{target: &staged.Verbs},
	}); err != nil {
		return err
	}
	*view = staged
	return nil
}

func decodeNullableAdminReq(raw []byte, field **AdminReq) error {
	if isJSONNull(raw) {
		*field = nil
		return nil
	}
	var decoded AdminReq
	if err := decoded.UnmarshalJSON(raw); err != nil {
		return err
	}
	*field = &decoded
	return nil
}

func decodeNullableKeyAdminView(raw []byte, field **KeyAdminView) error {
	if isJSONNull(raw) {
		*field = nil
		return nil
	}
	var decoded KeyAdminView
	if err := decoded.UnmarshalJSON(raw); err != nil {
		return err
	}
	*field = &decoded
	return nil
}

// decodeNonNullStructSlice decodes a JSON array of objects into []T, rejecting
// null elements while decoding JSON null as a nil slice and [] as a non-nil
// empty slice. Exact-field filtering is applied to each element.
func decodeNonNullStructSlice[T any](raw []byte, field *[]T) error {
	var parsed *[]T
	if err := decodeNullableNonNullStructSlice(raw, &parsed); err != nil {
		return err
	}
	if parsed == nil {
		*field = nil
		return nil
	}
	*field = *parsed
	return nil
}

// decodeNullableNonNullStructSlice decodes a nullable JSON array of objects
// into *[]T, rejecting null elements while preserving the distinction between a
// null array (nil pointer) and an empty array (non-nil pointer to empty slice).
func decodeNullableNonNullStructSlice[T any](raw []byte, field **[]T) error {
	if isJSONNull(raw) {
		*field = nil
		return nil
	}
	if !json.Valid(raw) {
		return json.Unmarshal(raw, new([]T))
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return err
	}
	elemType := reflect.TypeFor[T]()
	values := make([]T, len(items))
	for i, item := range items {
		if isJSONNull(item) {
			return fmt.Errorf("element %d must be an object, got null", i)
		}
		if filtered, changed, err := filterExactStructJSONValid(item, elemType); err != nil {
			return err
		} else if changed {
			item = filtered
		}
		if err := unmarshalJSONExact(item, &values[i]); err != nil {
			return fmt.Errorf("element %d: %w", i, err)
		}
	}
	*field = &values
	return nil
}

type exactJSONFields[T any] map[string]int

func indexJSONFields[T any]() exactJSONFields[T] {
	t := reflect.TypeFor[T]()
	fields := make(exactJSONFields[T], t.NumField())
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		fields[name] = i
	}
	return fields
}

// Match the generated JSON tags exactly, preserving the wire order of repeated
// fields so every occurrence goes through its field-specific decoder.
func (fields exactJSONFields[T]) decode(decoder *json.Decoder, dst *T, name string, overrides map[string]any) error {
	start, err := decoder.Token()
	if err != nil {
		return err
	}
	if start != json.Delim('{') {
		return fmt.Errorf("%s must be an object", name)
	}
	value := reflect.ValueOf(dst).Elem()
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return err
		}
		fieldName := key.(string)
		var field any
		if target, ok := overrides[fieldName]; ok {
			field = target
		} else if i, ok := fields[fieldName]; ok {
			field = value.Field(i).Addr().Interface()
		} else {
			field = new(json.RawMessage)
		}
		if err := decoder.Decode(field); err != nil {
			return err
		}
	}
	_, err = decoder.Token()
	return err
}

var recordsPageFields = indexJSONFields[RecordsPage]()

// unmarshalJSONResponse decodes a non-nullable top-level JSON response body,
// rejecting JSON `null` before delegating to unmarshalJSONExact.
func unmarshalJSONResponse(input []byte, output any) error {
	if bytes.Equal(trimJSONSpace(input), []byte("null")) {
		return fmt.Errorf("unexpected JSON null response body")
	}
	if page, ok := output.(*RecordsPage); ok && page != nil {
		if !json.Valid(input) {
			return json.Unmarshal(input, new(json.RawMessage))
		}
		if filtered, changed, err := filterExactStructJSON(input, reflect.TypeFor[RecordsPage]()); err == nil && changed {
			input = filtered
		}
		decoder := json.NewDecoder(bytes.NewReader(input))
		decoder.UseNumber()
		var staged RecordsPage
		// Distinguish a missing or null cursor from a valid empty string.
		var cursor *string
		if err := recordsPageFields.decode(decoder, &staged, "records page", map[string]any{
			"next_cursor": &cursor,
		}); err != nil {
			return err
		}
		if cursor == nil {
			return fmt.Errorf("records page requires a string next_cursor")
		}
		staged.NextCursor = *cursor
		*page = staged
		return nil
	}
	if _, ok := output.(*AuditPageView); !ok {
		if filtered, changed, err := filterExactStructJSON(input, reflect.TypeOf(output)); err == nil && changed {
			input = filtered
		}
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
