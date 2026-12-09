package mcptools

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
)

type member struct {
	key   string
	value []byte
}

type schema interface {
	members() []member
	nullableMembers() []member
	check(path string, v any) error
}

func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

func quote(s string) []byte {
	b, _ := marshal(s)
	return b
}

func render(ms []member) []byte {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range ms {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(quote(m.key))
		b.WriteByte(':')
		b.Write(m.value)
	}
	b.WriteByte('}')
	return b.Bytes()
}

func typeMember(name string) member {
	return member{key: "type", value: quote(name)}
}

func label(path string) string {
	if path == "" {
		return "arguments"
	}
	return path
}

func at(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

func kindOf(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "a boolean"
	case float64:
		return "a number"
	case string:
		return "a string"
	case []any:
		return "an array"
	case map[string]any:
		return "an object"
	}
	return fmt.Sprintf("%T", v)
}

func typeError(path, want string, v any) error {
	return fmt.Errorf("%s: must be %s, got %s", label(path), want, kindOf(v))
}

type str struct{}

func (str) members() []member { return []member{typeMember("string")} }

func (str) nullableMembers() []member {
	return []member{{key: "type", value: []byte(`["string","null"]`)}}
}

func (str) check(path string, v any) error {
	if _, ok := v.(string); !ok {
		return typeError(path, "a string", v)
	}
	return nil
}

type boolean struct{}

func (boolean) members() []member { return []member{typeMember("boolean")} }

func (boolean) nullableMembers() []member {
	return []member{{key: "type", value: []byte(`["boolean","null"]`)}}
}

func (boolean) check(path string, v any) error {
	if _, ok := v.(bool); !ok {
		return typeError(path, "a boolean", v)
	}
	return nil
}

type enum []string

func (e enum) members() []member {
	values := make([][]byte, len(e))
	for i, s := range e {
		values[i] = quote(s)
	}
	return []member{typeMember("string"), {key: "enum", value: list(values)}}
}

func (e enum) nullableMembers() []member { return anyOfNull(e) }

func (e enum) check(path string, v any) error {
	s, ok := v.(string)
	if !ok {
		return typeError(path, "a string", v)
	}
	if !slices.Contains(e, s) {
		return fmt.Errorf("%s: must be one of %s, got %s", label(path), strings.Join(e, ", "), quote(s))
	}
	return nil
}

type array struct{ items schema }

func (a array) members() []member {
	return []member{typeMember("array"), {key: "items", value: render(a.items.members())}}
}

func (a array) nullableMembers() []member { return anyOfNull(a) }

func (a array) check(path string, v any) error {
	xs, ok := v.([]any)
	if !ok {
		return typeError(path, "an array", v)
	}
	for i, x := range xs {
		if err := a.items.check(fmt.Sprintf("%s[%d]", path, i), x); err != nil {
			return err
		}
	}
	return nil
}

type nullable struct{ inner schema }

func (n nullable) members() []member { return n.inner.nullableMembers() }

func (n nullable) nullableMembers() []member { return anyOfNull(n) }

func (n nullable) check(path string, v any) error {
	if v == nil {
		return nil
	}
	return n.inner.check(path, v)
}

type field struct {
	name     string
	of       schema
	optional bool
	desc     string
}

func req(name string, of schema, desc string) field {
	return field{name: name, of: of, desc: desc}
}

func opt(name string, of schema, desc string) field {
	return field{name: name, of: of, optional: true, desc: desc}
}

func (f field) members() []member {
	ms := f.of.members()
	if f.desc == "" {
		return ms
	}
	description := member{key: "description", value: quote(f.desc)}
	if _, wrapped := f.of.(nullable); wrapped || f.optional {
		return append([]member{description}, ms...)
	}
	return append(ms, description)
}

type object []field

func (o object) members() []member {
	props := make([]member, len(o))
	var required [][]byte
	for i, f := range o {
		props[i] = member{key: f.name, value: render(f.members())}
		if !f.optional {
			required = append(required, quote(f.name))
		}
	}
	ms := []member{typeMember("object"), {key: "properties", value: render(props)}}
	if len(required) > 0 {
		ms = append(ms, member{key: "required", value: list(required)})
	}
	return append(ms, member{key: "additionalProperties", value: []byte("false")})
}

func (o object) nullableMembers() []member { return anyOfNull(o) }

func (o object) check(path string, v any) error {
	m, ok := v.(map[string]any)
	if !ok {
		return typeError(path, "an object", v)
	}
	var unknown []string
	for k := range m {
		if !slices.ContainsFunc(o, func(f field) bool { return f.name == k }) {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return fmt.Errorf("%s: unknown field %s", label(path), quote(unknown[0]))
	}
	for _, f := range o {
		x, present := m[f.name]
		if !present {
			if f.optional {
				continue
			}
			return fmt.Errorf("%s: is required", at(path, f.name))
		}
		if err := f.of.check(at(path, f.name), x); err != nil {
			return err
		}
	}
	return nil
}

func (o object) schemaJSON() json.RawMessage {
	return render(o.members())
}

func anyOfNull(s schema) []member {
	null := render([]member{typeMember("null")})
	return []member{{key: "anyOf", value: list([][]byte{render(s.members()), null})}}
}

func list(items [][]byte) []byte {
	return append(append([]byte{'['}, bytes.Join(items, []byte{','})...), ']')
}

func decodeArgs(raw json.RawMessage) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	var v any
	if err := dec.Decode(&v); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("arguments: empty; must be an object")
		}
		return nil, fmt.Errorf("arguments: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("arguments: trailing data after the JSON value")
	}
	return v, nil
}
