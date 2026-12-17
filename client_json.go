package busbar

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strconv"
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
		update["edit"] = edit
		base = patch
	} else {
		if mode == configSettingsDocument {
			for _, field := range []string{"document_patch", "providers_patch"} {
				current, _ := base[field].(map[string]any)
				update, _ := patch[field].(map[string]any)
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
			// Root settings and their per-field patch sections use null to
			// preserve existing values, so a null member must not erase a
			// pending non-null edit already staged in base.
			mergeRootSettingsObjects(base, patch)
		}
	}
	merged, err := json.Marshal(base)
	if err == nil {
		*dst = merged
	}
	return err
}

func mergeRootSettingsObjects(base, patch map[string]any) {
	for key, value := range patch {
		if value == nil {
			if existing, exists := base[key]; exists && existing != nil {
				continue
			}
		}
		if baseObj, ok := base[key].(map[string]any); ok {
			if patchObj, ok := value.(map[string]any); ok {
				mergeRootSettingsObjects(baseObj, patchObj)
				base[key] = baseObj
				continue
			}
		}
		base[key] = value
	}
}

func mergeRootSettingsSectionUnion(dst *json.RawMessage, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	trimmed := bytes.TrimSpace(encoded)
	if *dst != nil && len(trimmed) > 0 && trimmed[0] == '{' {
		if baseTrim := bytes.TrimSpace(*dst); len(baseTrim) > 0 && baseTrim[0] == '{' {
			base, err := decodeUnionObject(*dst)
			if err != nil {
				return err
			}
			patch, err := decodeUnionObject(encoded)
			if err != nil {
				return err
			}
			mergeRootSettingsObjects(base, patch)
			merged, err := json.Marshal(base)
			if err == nil {
				*dst = merged
			}
			return err
		}
	}
	return mergeUnionJSON(dst, value, "")
}

func mergeConfigInputLimitUnion(dst *json.RawMessage, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	patch, err := decodeUnionObject(encoded)
	if err != nil {
		return err
	}
	if len(patch) != 1 {
		return fmt.Errorf("config limit variant must declare exactly one metric key, got %d", len(patch))
	}
	var patchKey string
	for k := range patch {
		patchKey = k
	}
	if *dst != nil {
		base, err := decodeUnionObject(*dst)
		if err != nil {
			return err
		}
		if len(base) > 0 {
			for baseKey := range base {
				if baseKey != patchKey {
					return fmt.Errorf("cannot merge %q limit into %q limit; use From to switch variants", patchKey, baseKey)
				}
			}
		}
		mergeUnionObjects(base, patch)
		merged, err := json.Marshal(base)
		if err == nil {
			*dst = merged
		}
		return err
	}
	*dst = encoded
	return nil
}

func validateUnionVariant(raw json.RawMessage, unionType, variant string) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return fmt.Errorf("%s.%s: expected JSON object, got empty or null", unionType, variant)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &fields); err != nil {
		return err
	}
	has := func(key string) bool {
		v, ok := fields[key]
		return ok && !bytes.Equal(bytes.TrimSpace(v), []byte("null"))
	}
	stringVal := func(key string) (string, bool) {
		v, ok := fields[key]
		if !ok {
			return "", false
		}
		var s string
		if err := json.Unmarshal(v, &s); err != nil {
			return "", false
		}
		return s, true
	}
	switch unionType {
	case "DeleteKeysId409JSONResponseBody", "PatchKeysId409JSONResponseBody", "PostKeysIdRotate409JSONResponseBody":
		switch variant {
		case "MutationAppliedError":
			for _, req := range []string{"operation", "resource", "effect", "recovery", "credential_recoverable", "error"} {
				if !has(req) {
					return fmt.Errorf("%s.%s: missing required field %q", unionType, variant, req)
				}
			}
			if eff, ok := stringVal("effect"); !ok || eff != string(Applied) {
				return fmt.Errorf("%s.%s: effect must be %q", unionType, variant, Applied)
			}
		case "Error":
			if !has("error") {
				return fmt.Errorf("%s.%s: missing required field %q", unionType, variant, "error")
			}
			for _, forbidden := range []string{"operation", "resource", "effect", "recovery", "credential_recoverable"} {
				if has(forbidden) {
					return fmt.Errorf("%s.%s: payload is a MutationAppliedError (has %q)", unionType, variant, forbidden)
				}
			}
		}
	case "ConfigSettingsMutationView":
		switch variant {
		case "ConfigDocumentMutationView":
			for _, req := range []string{"applied", "persisted", "config_version", "configuration"} {
				if !has(req) {
					return fmt.Errorf("%s.%s: missing required field %q", unionType, variant, req)
				}
			}
		case "ConfigSettingsView":
			for _, req := range []string{"applied", "config_version", "settings"} {
				if !has(req) {
					return fmt.Errorf("%s.%s: missing required field %q", unionType, variant, req)
				}
			}
			if has("persisted") {
				return fmt.Errorf("%s.%s: payload is a ConfigDocumentMutationView (has %q)", unionType, variant, "persisted")
			}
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
		case "AuditStampView":
			if kind == "break" {
				return fmt.Errorf("%s.%s: payload is an AuditBreakView", unionType, variant)
			}
		}
	case "MetricFamily_Series_Item":
		switch variant {
		case "MetricSample":
			if !has("value") || has("buckets") {
				return fmt.Errorf("%s.%s: payload is not a MetricSample", unionType, variant)
			}
		case "MetricHistogram":
			if !has("buckets") || !has("sum") || !has("count") || has("value") {
				return fmt.Errorf("%s.%s: payload is not a MetricHistogram", unionType, variant)
			}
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
		case "LibraryCredentialView1":
			if binding != "inline" {
				return fmt.Errorf("%s.%s: expected binding %q, got %q", unionType, variant, "inline", binding)
			}
		case "LibraryCredentialView2":
			if binding != "instance" || !has("instance") {
				return fmt.Errorf("%s.%s: expected binding %q with instance", unionType, variant, "instance")
			}
		}
	}
	return nil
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
