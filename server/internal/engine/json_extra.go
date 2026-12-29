package engine

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
)

var (
	contextJSONKeys    = jsonFieldNames(reflect.TypeOf(Context{}))
	ownerStateJSONKeys = jsonFieldNames(reflect.TypeOf(OwnerState{}))
	ownerAskJSONKeys   = jsonFieldNames(reflect.TypeOf(OwnerAsk{}))
)

func jsonFieldNames(t reflect.Type) map[string]bool {
	keys := make(map[string]bool, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name := f.Name
		if tag, ok := f.Tag.Lookup("json"); ok {
			if tag == "-" {
				continue
			}
			if head, _, _ := strings.Cut(tag, ","); head != "" {
				name = head
			}
		}
		keys[strings.ToLower(name)] = true
	}
	return keys
}

func unmarshalUnknownFields(data []byte, known map[string]bool) (map[string]json.RawMessage, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	for k := range raw {
		if known[strings.ToLower(k)] {
			delete(raw, k)
		}
	}
	if len(raw) == 0 {
		return nil, nil
	}
	return raw, nil
}

func marshalWithExtra(v any, extra map[string]json.RawMessage) ([]byte, error) {
	base, err := json.Marshal(v)
	if err != nil || len(extra) == 0 {
		return base, err
	}
	var merged map[string]json.RawMessage
	if err := json.Unmarshal(base, &merged); err != nil {
		return nil, err
	}
	if merged == nil {
		merged = make(map[string]json.RawMessage, len(extra))
	}
	for k, val := range extra {
		if _, exists := merged[k]; !exists {
			merged[k] = val
		}
	}
	return json.Marshal(merged)
}

// UnmarshalJSON preserves unknown fields in task_contexts.state so a sweep on
// an older binary does not strip metadata written by a newer release.
func (c *Context) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil
	}
	type alias Context
	out := alias(*c)
	if err := json.Unmarshal(data, &out); err != nil {
		return err
	}
	extra, err := unmarshalUnknownFields(data, contextJSONKeys)
	if err != nil {
		return err
	}
	*c = Context(out)
	c.extra = extra
	return nil
}

func (c Context) MarshalJSON() ([]byte, error) {
	type alias Context
	return marshalWithExtra(alias(c), c.extra)
}

func (os *OwnerState) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil
	}
	type alias OwnerState
	out := alias(*os)
	if err := json.Unmarshal(data, &out); err != nil {
		return err
	}
	extra, err := unmarshalUnknownFields(data, ownerStateJSONKeys)
	if err != nil {
		return err
	}
	*os = OwnerState(out)
	os.extra = extra
	return nil
}

func (os OwnerState) MarshalJSON() ([]byte, error) {
	type alias OwnerState
	return marshalWithExtra(alias(os), os.extra)
}

func (a *OwnerAsk) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil
	}
	type alias OwnerAsk
	out := alias(*a)
	if err := json.Unmarshal(data, &out); err != nil {
		return err
	}
	extra, err := unmarshalUnknownFields(data, ownerAskJSONKeys)
	if err != nil {
		return err
	}
	*a = OwnerAsk(out)
	a.extra = extra
	return nil
}

func (a OwnerAsk) MarshalJSON() ([]byte, error) {
	type alias OwnerAsk
	return marshalWithExtra(alias(a), a.extra)
}
