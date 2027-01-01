package busbar

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
)

var keyGrantName = regexp.MustCompile(`^allowed_[a-z][a-z0-9_]*$`)

func isKeyGrantName(name string) bool {
	return keyGrantName.MatchString(name)
}

// MarshalJSON preserves the absent, null, and string states of the group and expiry patches.
func (r UpdateKeyReq) MarshalJSON() ([]byte, error) {
	type plain UpdateKeyReq
	if r.GroupNull && r.Group != nil {
		return nil, fmt.Errorf("group and GroupNull cannot both be set")
	}
	if r.ExpiresAtNull && r.ExpiresAt != nil {
		return nil, fmt.Errorf("expires_at and ExpiresAtNull cannot both be set")
	}
	if !r.GroupNull && !r.ExpiresAtNull && len(r.AdditionalProperties) == 0 {
		return json.Marshal(plain(r))
	}
	raw, err := json.Marshal(plain(r))
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	if r.GroupNull {
		fields["group"] = json.RawMessage("null")
	}
	if r.ExpiresAtNull {
		fields["expires_at"] = json.RawMessage("null")
	}
	for name, grant := range r.AdditionalProperties {
		if !isKeyGrantName(name) {
			return nil, fmt.Errorf("invalid key grant field %q", name)
		}
		value, err := json.Marshal(grant)
		if err != nil {
			return nil, err
		}
		fields[name] = value
	}
	return json.Marshal(fields)
}

// UnmarshalJSON retains an explicit null instead of treating it as an absent field.
func (r *UpdateKeyReq) UnmarshalJSON(data []byte) error {
	if isJSONNull(data) {
		return nil
	}
	if !json.Valid(data) {
		return json.Unmarshal(data, new(json.RawMessage))
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if tok != json.Delim('{') {
		var target map[string]json.RawMessage
		return json.Unmarshal(data, &target)
	}

	type plain UpdateKeyReq
	parsed := plain(*r)
	commitEnabled := stageKeyField(&parsed.Enabled)
	commitGroup := stageKeyField(&parsed.Group)
	commitExpiry := stageKeyField(&parsed.ExpiresAt)
	commitCredentials := stageKeyField(&parsed.AllowCallerCredential)

	var grants map[string]*[]string
	for dec.More() {
		kTok, err := dec.Token()
		if err != nil {
			return err
		}
		name, ok := kTok.(string)
		if !ok {
			return fmt.Errorf("expected JSON object key")
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return err
		}
		switch name {
		case "enabled":
			if isJSONNull(raw) {
				return fmt.Errorf("error reading 'enabled': null is not allowed")
			}
			if err := json.Unmarshal(raw, &parsed.Enabled); err != nil {
				return err
			}
		case "group":
			if err := json.Unmarshal(raw, &parsed.Group); err != nil {
				return err
			}
			parsed.GroupNull = isJSONNull(raw)
		case "expires_at":
			if err := json.Unmarshal(raw, &parsed.ExpiresAt); err != nil {
				return err
			}
			parsed.ExpiresAtNull = isJSONNull(raw)
		case "allow_caller_credential":
			var credentials *[]string
			if err := decodeNullableStringList(raw, &credentials); err != nil {
				return fmt.Errorf("error reading 'allow_caller_credential': %w", err)
			}
			if credentials == nil {
				parsed.AllowCallerCredential = nil
			} else if parsed.AllowCallerCredential == nil {
				parsed.AllowCallerCredential = credentials
			} else {
				*parsed.AllowCallerCredential = *credentials
			}
		case "labels":
			var replacement *map[string]string
			if err := decodeNullableStringMap(raw, &replacement); err != nil {
				return fmt.Errorf("error reading 'labels': %w", err)
			}
			parsed.Labels = replacement
		default:
			if !isKeyGrantName(name) {
				return fmt.Errorf("unknown key update field %q", name)
			}
			var grant *[]string
			if err := decodeNullableStringList(raw, &grant); err != nil {
				return fmt.Errorf("error reading key grant %q: %w", name, err)
			}
			if grants == nil {
				grants = make(map[string]*[]string)
			}
			grants[name] = grant
		}
	}
	if _, err := dec.Token(); err != nil {
		return err
	}
	if len(grants) != 0 {
		parsed.AdditionalProperties = make(map[string]*[]string, len(r.AdditionalProperties)+len(grants))
		maps.Copy(parsed.AdditionalProperties, r.AdditionalProperties)
		maps.Copy(parsed.AdditionalProperties, grants)
	}

	commitEnabled()
	commitGroup()
	commitExpiry()
	commitCredentials()
	*r = UpdateKeyReq(parsed)
	return nil
}

// Stage writes to an existing pointer until the entire key patch is valid.
func stageKeyField[T any](field **T) func() {
	original := *field
	if original == nil {
		return func() {}
	}
	staged := *original
	*field = &staged
	return func() {
		if *field == &staged {
			*original = staged
			*field = original
		}
	}
}
