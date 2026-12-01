// Package model is the broker-agnostic intermediate representation between
// Go analysis and AsyncAPI rendering.
package model

import (
	"encoding/json"

	"github.com/lewlazarus/asyncapi-gen/internal/diag"

	"go.yaml.in/yaml/v3"
)

// Schema is a JSON Schema (AsyncAPI Schema Object) node. The zero value is
// the empty schema {} that accepts any value.
type Schema struct {
	Ref *Component // $ref to a component schema; other fields are then unset

	Type            []string // one type, or a type plus "null"
	Format          string
	ContentEncoding string
	Title           string
	Description     string
	AllOf           []*Schema
	OneOf           []*Schema
	Enum            []json.RawMessage
	Default         json.RawMessage

	Minimum          *json.Number
	ExclusiveMinimum *json.Number
	Maximum          *json.Number
	ExclusiveMaximum *json.Number
	MinLength        *int
	MaxLength        *int
	Pattern          string

	Items    *Schema
	MinItems *int
	MaxItems *int

	Properties           []Property // in Go declaration order
	AdditionalProperties *Schema
	Required             []string

	Deprecated bool
	Examples   []json.RawMessage

	// Source positions of examples and default, for AG5002.
	// ExamplePos is parallel to Examples; unknown positions are zero.
	ExamplePos []diag.Pos
	DefaultPos diag.Pos

	// Other holds keywords from config typeOverrides that have no field
	// above, copied verbatim. Rendered after known keywords.
	Other []Keyword
	// Extensions are x-* keys, e.g. x-go-type.
	Extensions []Extension
}

// Property is a named object property.
type Property struct {
	Name   string
	Schema *Schema
}

// Keyword is a verbatim schema keyword.
type Keyword struct {
	Key   string
	Value *yaml.Node
}

// Extension is an x-* specification extension. Value is a string or an
// ordered []Field object.
type Extension struct {
	Key   string // including the "x-" prefix
	Value any
}

// Component is a named schema in components.schemas. Its Name is
// final only after naming.
type Component struct {
	Name   string
	GoType string // "<importpath>.<TypeName>[...]" for x-go-type
	Schema *Schema
}

// IsAny reports whether s is the empty schema {}.
func (s *Schema) IsAny() bool {
	if s == nil {
		return true
	}
	return s.Ref == nil && len(s.Type) == 0 && s.Format == "" && s.ContentEncoding == "" &&
		s.Title == "" && s.Description == "" && len(s.AllOf) == 0 && len(s.OneOf) == 0 &&
		len(s.Enum) == 0 && s.Default == nil && s.Minimum == nil && s.ExclusiveMinimum == nil &&
		s.Maximum == nil && s.ExclusiveMaximum == nil && s.MinLength == nil && s.MaxLength == nil &&
		s.Pattern == "" && s.Items == nil && s.MinItems == nil && s.MaxItems == nil &&
		s.Properties == nil && s.AdditionalProperties == nil && len(s.Required) == 0 &&
		!s.Deprecated && len(s.Examples) == 0 && len(s.Other) == 0 && len(s.Extensions) == 0
}

// Clone returns a shallow copy of s with copied slices, so that keywords can
// be refined without affecting other users of s. Nested schemas are shared.
func (s *Schema) Clone() *Schema {
	c := *s
	c.Type = append([]string(nil), s.Type...)
	c.AllOf = append([]*Schema(nil), s.AllOf...)
	c.OneOf = append([]*Schema(nil), s.OneOf...)
	c.Enum = append([]json.RawMessage(nil), s.Enum...)
	if s.Properties != nil {
		c.Properties = append([]Property{}, s.Properties...)
	}
	c.Required = append([]string(nil), s.Required...)
	c.Examples = append([]json.RawMessage(nil), s.Examples...)
	c.ExamplePos = append([]diag.Pos(nil), s.ExamplePos...)
	c.Other = append([]Keyword(nil), s.Other...)
	c.Extensions = append([]Extension(nil), s.Extensions...)
	return &c
}
