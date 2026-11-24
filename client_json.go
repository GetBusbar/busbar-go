package busbar

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"sync"

	"github.com/oapi-codegen/runtime"
)

// marshalOwnedRawJSON returns an encoding that callers can modify independently.
func marshalOwnedRawJSON(raw json.RawMessage) ([]byte, error) {
	return slices.Clone(raw).MarshalJSON()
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
	merged, err := mergeUnionDocuments(*dst, patch)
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
	return runtime.JSONMerge(encoded, json.RawMessage(stamp))
}

// mergeUnionDocuments takes a patch produced by json.Marshal or JSONMerge.
// JSONMerge handles object pairs and object overlays on arrays. Other changes
// of root JSON value use the complete patch, with its original number tokens.
func mergeUnionDocuments(base, patch json.RawMessage) (json.RawMessage, error) {
	// Direct calls to generated UnmarshalJSON methods can store arbitrary bytes.
	// JSONMerge decodes only the first document, so validate the complete base.
	if base != nil && !json.Valid(base) {
		var raw json.RawMessage
		return nil, json.Unmarshal(base, &raw)
	}
	trimmed := bytes.TrimLeft(base, " \t\n\r")
	objectOrArray := len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[')
	if bytes.HasPrefix(patch, []byte("{")) && (base == nil || objectOrArray) {
		return runtime.JSONMerge(base, patch)
	}
	return patch, nil
}

// unmarshalJSONExact preserves number tokens in generic JSON values. Check
// syntax first to retain json.Unmarshal's single-document and invalid-input
// errors, including for union types with their own UnmarshalJSON methods.
func unmarshalJSONExact(input []byte, output any) error {
	if page, ok := output.(*AuditPageView); ok && page != nil {
		return unmarshalAuditPage(input, page)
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
