package schema

import (
	"encoding/json"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strconv"

	"github.com/lewlazarus/asyncapi-gen/internal/diag"
	"github.com/lewlazarus/asyncapi-gen/internal/directive"
	"github.com/lewlazarus/asyncapi-gen/internal/model"
)

// keywordTypes lists, per keyword directive, the schema types it applies to.
// Keywords not listed apply to any type.
var keywordTypes = map[string][]string{
	directive.Pattern:          {"string"},
	directive.MinLength:        {"string"},
	directive.MaxLength:        {"string"},
	directive.Minimum:          {"number", "integer"},
	directive.Maximum:          {"number", "integer"},
	directive.ExclusiveMinimum: {"number", "integer"},
	directive.ExclusiveMaximum: {"number", "integer"},
	directive.MinItems:         {"array"},
	directive.MaxItems:         {"array"},
}

// keywords applies schema keyword directives to s. typ is the
// effective schema type used for compatibility checks; empty means any.
// Type-context examples are handled by the caller.
func (m *Mapper) keywords(s *model.Schema, typ []string, ds []directive.Directive, ctx directive.Context) {
	main := ""
	for _, t := range typ {
		if t != "null" {
			main = t
			break
		}
	}
	for _, d := range ds {
		if allowed, ok := keywordTypes[d.Name]; ok && main != "" && !slices.Contains(allowed, main) {
			m.add(diag.New(diag.KeywordIncompatible, d.Pos, "%q does not apply to a schema of type %s", m.cfg.Prefix+":"+d.Name, main))
			continue
		}
		switch d.Name {
		case directive.Format:
			s.Format = d.Value.(string)
		case directive.Pattern:
			s.Pattern = d.Value.(string)
		case directive.MinLength:
			s.MinLength = intPtr(d.Value.(int))
		case directive.MaxLength:
			s.MaxLength = intPtr(d.Value.(int))
		case directive.MinItems:
			s.MinItems = intPtr(d.Value.(int))
		case directive.MaxItems:
			s.MaxItems = intPtr(d.Value.(int))
		case directive.Minimum:
			s.Minimum = numPtr(d.Value.(json.Number))
		case directive.Maximum:
			s.Maximum = numPtr(d.Value.(json.Number))
		case directive.ExclusiveMinimum:
			s.ExclusiveMinimum = numPtr(d.Value.(json.Number))
		case directive.ExclusiveMaximum:
			s.ExclusiveMaximum = numPtr(d.Value.(json.Number))
		case directive.Default:
			s.Default = d.Value.(json.RawMessage)
			s.DefaultPos = d.Pos
		case directive.Deprecated:
			s.Deprecated = true
		case directive.Enum:
			if vals, ok := m.enumValues(d, main); ok {
				s.Enum = vals
			}
		case directive.Example:
			if ctx == directive.FieldContext {
				addExample(s, d)
			}
		}
	}
}

func intPtr(n int) *int { return &n }

func numPtr(n json.Number) *json.Number { return &n }

// enumValues types the values of an enum directive.
func (m *Mapper) enumValues(d directive.Directive, typ string) ([]json.RawMessage, bool) {
	args := d.Value.(directive.EnumArgs)
	if args.JSON {
		for _, v := range args.Values {
			if !jsonMatches(v, typ) {
				m.add(diag.New(diag.EnumValueMismatch, d.Pos, "enum value %s does not match schema type %s", v, typ))
				return nil, false
			}
		}
		return args.Values, true
	}
	var out []json.RawMessage
	for _, item := range args.Items {
		var raw json.RawMessage
		switch typ {
		case "", "string":
			raw, _ = json.Marshal(item)
		case "integer":
			if _, err := strconv.ParseInt(item, 10, 64); err == nil {
				raw = json.RawMessage(item)
			}
		case "number":
			if _, err := strconv.ParseFloat(item, 64); err == nil {
				raw = json.RawMessage(item)
			}
		case "boolean":
			if item == "true" || item == "false" {
				raw = json.RawMessage(item)
			}
		}
		if raw == nil || !json.Valid(raw) {
			m.add(diag.New(diag.EnumValueMismatch, d.Pos, "enum value %q does not match schema type %s", item, typ))
			return nil, false
		}
		out = append(out, raw)
	}
	return out, true
}

// jsonMatches reports whether a JSON value fits a schema type ("" = any).
func jsonMatches(v json.RawMessage, typ string) bool {
	var x any
	dec := json.NewDecoder(bytesReader(v))
	dec.UseNumber()
	if err := dec.Decode(&x); err != nil {
		return false
	}
	switch typ {
	case "":
		return true
	case "string":
		_, ok := x.(string)
		return ok
	case "boolean":
		_, ok := x.(bool)
		return ok
	case "number":
		_, ok := x.(json.Number)
		return ok
	case "integer":
		n, ok := x.(json.Number)
		if !ok {
			return false
		}
		_, err := strconv.ParseInt(n.String(), 10, 64)
		return err == nil
	case "array":
		_, ok := x.([]any)
		return ok
	case "object":
		_, ok := x.(map[string]any)
		return ok
	}
	return false
}

// inferEnum collects the exported package-level constants of type n.
// An enum directive on the type replaces them (handled by the
// caller via keywords), so inference is skipped then.
func (m *Mapper) inferEnum(n *types.Named, typeDirs []directive.Directive) []json.RawMessage {
	if !m.cfg.Schema.Enums || n.Obj().Pkg() == nil {
		return nil
	}
	if _, ok := firstOf(typeDirs, directive.Enum); ok {
		return nil
	}
	b, ok := n.Underlying().(*types.Basic)
	if !ok || b.Info()&(types.IsString|types.IsInteger) == 0 {
		return nil
	}
	scope := n.Obj().Pkg().Scope()
	var consts []*types.Const
	for _, name := range scope.Names() {
		c, ok := scope.Lookup(name).(*types.Const)
		if ok && c.Exported() && types.Identical(c.Type(), n) {
			consts = append(consts, c)
		}
	}
	slices.SortFunc(consts, func(a, b *types.Const) int { return m.comparePos(a.Pos(), b.Pos()) })
	var out []json.RawMessage
	seen := map[string]bool{}
	for _, c := range consts {
		var raw json.RawMessage
		switch c.Val().Kind() {
		case constant.String:
			raw, _ = json.Marshal(constant.StringVal(c.Val()))
		case constant.Int:
			raw = json.RawMessage(c.Val().ExactString())
		default:
			continue
		}
		if !seen[string(raw)] {
			seen[string(raw)] = true
			out = append(out, raw)
		}
	}
	return out
}

func (m *Mapper) comparePos(a, b token.Pos) int {
	pa, pb := m.prog.Fset.Position(a), m.prog.Fset.Position(b)
	if pa.Filename != pb.Filename {
		if pa.Filename < pb.Filename {
			return -1
		}
		return 1
	}
	return pa.Offset - pb.Offset
}

// addExample appends an example directive's value with its position.
func addExample(s *model.Schema, d directive.Directive) {
	for len(s.ExamplePos) < len(s.Examples) { // examples from typeOverrides have no position
		s.ExamplePos = append(s.ExamplePos, diag.Pos{})
	}
	s.Examples = append(s.Examples, d.Value.(json.RawMessage))
	s.ExamplePos = append(s.ExamplePos, d.Pos)
}
