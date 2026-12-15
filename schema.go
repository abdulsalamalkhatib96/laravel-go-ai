package ai

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"strconv"
	"unicode/utf8"
)

// Schema supports a closed, required-property subset of JSON Schema.
type Schema json.RawMessage

func (s Schema) MarshalJSON() ([]byte, error)  { return json.RawMessage(s).MarshalJSON() }
func (s *Schema) UnmarshalJSON(b []byte) error { *s = append(Schema(nil), b...); return nil }

// ParseJSON rejects duplicate keys, trailing values and excessive nesting.
func ParseJSON(b []byte) (any, error) {
	if len(b) > 1<<20 || !utf8.Valid(b) {
		return nil, ErrStructured
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	v, e := read(d, 0)
	if e != nil {
		return nil, ErrStructured
	}
	if _, e = d.Token(); e != io.EOF {
		return nil, ErrStructured
	}
	return v, nil
}
func read(d *json.Decoder, depth int) (any, error) {
	if depth > 32 {
		return nil, ErrStructured
	}
	t, e := d.Token()
	if e != nil {
		return nil, e
	}
	switch t {
	case json.Delim('{'):
		m := map[string]any{}
		for d.More() {
			k, e := d.Token()
			if e != nil {
				return nil, e
			}
			s, ok := k.(string)
			if !ok {
				return nil, ErrStructured
			}
			if _, ok = m[s]; ok {
				return nil, ErrStructured
			}
			v, e := read(d, depth+1)
			if e != nil {
				return nil, e
			}
			m[s] = v
		}
		_, e = d.Token()
		return m, e
	case json.Delim('['):
		a := []any{}
		for d.More() {
			v, e := read(d, depth+1)
			if e != nil {
				return nil, e
			}
			a = append(a, v)
		}
		_, e = d.Token()
		return a, e
	}
	if n, ok := t.(json.Number); ok {
		if _, e := n.Float64(); e != nil {
			return nil, e
		}
	}
	return t, nil
}

type object = map[string]any

func schemaOK(m object) bool {
	switch m["type"] {
	case "string", "boolean", "number", "integer":
		return len(m) == 1
	case "array":
		sub, _ := m["items"].(object)
		return len(m) == 2 && schemaOK(sub)
	case "object":
		p, ok := m["properties"].(object)
		r, yes := m["required"].([]any)
		if !ok || !yes || len(m) != 4 || m["additionalProperties"] != false || len(p) != len(r) {
			return false
		}
		seen := map[string]bool{}
		for _, v := range r {
			k, ok := v.(string)
			sub, _ := p[k].(object)
			if !ok || k == "" || seen[k] || !schemaOK(sub) {
				return false
			}
			seen[k] = true
		}
		return true
	}
	return false
}
func matches(m object, v any) bool {
	switch x := v.(type) {
	case object:
		p, _ := m["properties"].(object)
		if p == nil || len(p) != len(x) {
			return false
		}
		for k, z := range x {
			sub, _ := p[k].(object)
			if !matches(sub, z) {
				return false
			}
		}
		return true
	case []any:
		sub, _ := m["items"].(object)
		if sub == nil {
			return false
		}
		for _, z := range x {
			if !matches(sub, z) {
				return false
			}
		}
		return true
	case bool:
		return m["type"] == "boolean"
	case string:
		return m["type"] == "string"
	case json.Number:
		n, e := strconv.ParseInt(string(x), 10, 64)
		return m["type"] == "number" || m["type"] == "integer" && e == nil && math.Abs(float64(n)) < 1<<53
	}
	return false
}
func (s Schema) Check() error {
	v, _ := ParseJSON(s)
	m, _ := v.(object)
	if m["type"] != "object" || !schemaOK(m) {
		return ErrUnsupportedSchema
	}
	return nil
}
func (s Schema) Validate(b []byte) error {
	if e := s.Check(); e != nil {
		return e
	}
	m, _ := ParseJSON(s)
	v, e := ParseJSON(b)
	if e != nil || !matches(m.(object), v) {
		return ErrStructured
	}
	return nil
}
func DecodeStructured[T any](r Response, s Schema) (T, error) {
	var out T
	if e := FinishError(r.FinishReason); e != nil {
		return out, e
	}
	b := []byte(r.Text())
	if e := s.Validate(b); e != nil {
		return out, e
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&out) != nil {
		var zero T
		return zero, ErrStructured
	}
	return out, nil
}
func FinishError(reason string) error {
	switch reason {
	case "length", "max_tokens", "MAX_TOKENS", "model_context_window_exceeded":
		return ErrTruncated
	case "content_filter", "refusal", "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII", "IMAGE_SAFETY":
		return ErrRefused
	}
	return nil
}
