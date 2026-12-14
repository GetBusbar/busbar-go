package busbar

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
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
	type plain UpdateKeyReq
	parsed := plain(*r)
	commitEnabled := stageKeyField(&parsed.Enabled)
	commitGroup := stageKeyField(&parsed.Group)
	commitExpiry := stageKeyField(&parsed.ExpiresAt)
	commitLabels := stageKeyField(&parsed.Labels)
	if parsed.Labels != nil {
		*parsed.Labels = maps.Clone(*parsed.Labels)
	}
	commitCredentials := stageKeyField(&parsed.AllowCallerCredential)
	if parsed.AllowCallerCredential != nil {
		*parsed.AllowCallerCredential = slices.Clone(*parsed.AllowCallerCredential)
	}

	if err := json.Unmarshal(data, &parsed); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if raw := fields["group"]; len(raw) != 0 {
		parsed.GroupNull = bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
	}
	if raw := fields["expires_at"]; len(raw) != 0 {
		parsed.ExpiresAtNull = bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
	}
	if raw := fields["labels"]; len(raw) != 0 {
		var replacement *map[string]string
		if err := json.Unmarshal(raw, &replacement); err != nil {
			return err
		}
		parsed.Labels = replacement
	}

	var grants map[string]*[]string
	for name, raw := range fields {
		switch name {
		case "allow_caller_credential", "enabled", "group", "expires_at", "labels":
			continue
		}
		if !isKeyGrantName(name) {
			return fmt.Errorf("unknown key update field %q", name)
		}
		var grant *[]string
		if err := json.Unmarshal(raw, &grant); err != nil {
			return fmt.Errorf("error reading key grant %q: %w", name, err)
		}
		if grants == nil {
			grants = make(map[string]*[]string)
		}
		grants[name] = grant
	}
	if len(grants) != 0 {
		parsed.AdditionalProperties = make(map[string]*[]string, len(r.AdditionalProperties)+len(grants))
		maps.Copy(parsed.AdditionalProperties, r.AdditionalProperties)
		maps.Copy(parsed.AdditionalProperties, grants)
	}

	commitEnabled()
	commitGroup()
	commitExpiry()
	commitLabels()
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
