// Package schema maps Go types to JSON Schema statically with go/types.
// One Mapper produces the schemas and component registry of one AsyncAPI document.
package schema

import (
	"encoding/json"
	"fmt"
	"go/types"
	"slices"
	"strings"

	"github.com/lewlazarus/asyncapi-gen/internal/config"
	"github.com/lewlazarus/asyncapi-gen/internal/diag"
	"github.com/lewlazarus/asyncapi-gen/internal/directive"
	"github.com/lewlazarus/asyncapi-gen/internal/loader"
	"github.com/lewlazarus/asyncapi-gen/internal/model"
	"github.com/lewlazarus/asyncapi-gen/internal/resolve"
)

// Mapper maps Go types of one document to schemas.
type Mapper struct {
	prog *loader.Program
	cfg  *config.Config
	res  *resolve.Resolver

	comps    map[string]*entry // by qualified type string
	order    []*entry          // in creation order
	messages map[*types.TypeName]bool
	diags    diag.List
	seen     map[string]bool // diagnostic de-duplication
	ovr      map[string]*model.Schema
}

// entry is a component schema under construction.
type entry struct {
	comp     *model.Component
	obj      *types.TypeName
	named    *types.Named
	base     string
	explicit bool     // has a `name` directive
	typ      []string // schema type, known before the schema is complete
	pos      diag.Pos
}

// New returns a mapper for one document.
func New(prog *loader.Program, res *resolve.Resolver) *Mapper {
	m := &Mapper{
		prog:     prog,
		cfg:      prog.Config,
		res:      res,
		comps:    map[string]*entry{},
		messages: map[*types.TypeName]bool{},
		seen:     map[string]bool{},
		ovr:      map[string]*model.Schema{},
	}
	for _, o := range m.cfg.Schema.TypeOverrides {
		m.ovr[o.Key] = fromYAML(o.Schema)
	}
	return m
}

// Diagnostics returns the mapping diagnostics so far.
func (m *Mapper) Diagnostics() diag.List { return m.diags }

func (m *Mapper) add(d diag.Diagnostic) {
	key := fmt.Sprint(d.Code, d.Pos, d.Message)
	if !m.seen[key] {
		m.seen[key] = true
		m.diags.Add(d)
	}
}

// Payload returns the payload schema of a message type and marks it as a
// message. at is the referencing directive.
func (m *Mapper) Payload(tn *types.TypeName, at diag.Pos) *model.Schema {
	m.messages[tn] = true
	return m.schemaFor(tn.Type(), at)
}

// IsMessage reports whether tn was used as a message payload.
func (m *Mapper) IsMessage(tn *types.TypeName) bool { return m.messages[tn] }

// Group returns the type-context directives of a named type.
func (m *Mapper) Group(tn *types.TypeName) *directive.Group {
	g := m.prog.GroupFor(tn)
	if g == nil || g.Context != directive.TypeContext {
		return nil
	}
	return g
}

// MessageExamples returns the type-level examples of a message type and
// their positions: they become message examples instead of schema
// examples.
func (m *Mapper) MessageExamples(tn *types.TypeName) ([]json.RawMessage, []diag.Pos) {
	var out []json.RawMessage
	var pos []diag.Pos
	if g := m.Group(tn); g != nil {
		for _, d := range g.All(directive.Example) {
			out = append(out, d.Value.(json.RawMessage))
			pos = append(pos, d.Pos)
		}
	}
	return out, pos
}

// Headers returns the headers schema of a message type from its `headers`
// directive, or nil.
func (m *Mapper) Headers(tn *types.TypeName) *model.Schema {
	g := m.Group(tn)
	if g == nil {
		return nil
	}
	d, ok := g.First(directive.Headers)
	if !ok {
		return nil
	}
	f, pkg := m.prog.File(tn.Pos())
	if f == nil {
		return nil
	}
	htn, dd := m.res.Type(resolve.Site{File: f, Pkg: pkg, Pos: d.Pos}, d.Value.(directive.QualIdent))
	if dd != nil {
		m.add(*dd)
		return nil
	}
	st := structOf(htn.Type())
	if st == nil {
		m.add(diag.New(diag.HeadersNotStruct, d.Pos, "headers type %s must be a struct, got %s", htn.Name(), htn.Type().Underlying()))
		return nil
	}
	for _, f := range jsonFields(st) {
		if !stringValued(f.typ) {
			m.add(diag.New(diag.HeaderNotString, m.pos(f.v, d.Pos), "header %q of %s is not string-valued (NATS headers are strings)", f.name, htn.Name()))
		}
	}
	return m.schemaFor(htn.Type(), d.Pos)
}

func stringValued(t types.Type) bool {
	t = deref(t)
	if b, ok := t.Underlying().(*types.Basic); ok {
		return b.Info()&types.IsString != 0
	}
	if s, ok := t.Underlying().(*types.Slice); ok {
		b, ok := deref(s.Elem()).Underlying().(*types.Basic)
		return ok && b.Info()&types.IsString != 0
	}
	return false
}

func deref(t types.Type) types.Type {
	if p, ok := types.Unalias(t).(*types.Pointer); ok {
		return p.Elem()
	}
	return t
}

// pos returns the position of obj, or fallback.
func (m *Mapper) pos(obj types.Object, fallback diag.Pos) diag.Pos {
	if obj != nil {
		if p := m.prog.Pos(obj.Pos()); p.File != "" {
			return p
		}
	}
	return fallback
}

// schemaFor maps a type. at is used for diagnostics when the
// type has no position of its own.
func (m *Mapper) schemaFor(t types.Type, at diag.Pos) *model.Schema {
	switch tt := types.Unalias(t).(type) {
	case *types.Named:
		return m.named(tt, at)
	case *types.Basic:
		return m.basic(tt, at)
	case *types.Pointer:
		return m.schemaFor(tt.Elem(), at)
	case *types.Slice:
		if isByte(tt.Elem()) {
			return &model.Schema{Type: []string{"string"}, ContentEncoding: "base64"}
		}
		return &model.Schema{Type: []string{"array"}, Items: m.schemaFor(tt.Elem(), at)}
	case *types.Array:
		n := int(tt.Len())
		return &model.Schema{Type: []string{"array"}, Items: m.schemaFor(tt.Elem(), at), MinItems: &n, MaxItems: &n}
	case *types.Map:
		if !validMapKey(tt.Key()) {
			m.add(diag.New(diag.MapKeyUnsupported, at, "unsupported map key type %s", tt.Key()).
				WithHint("JSON object keys must be strings, integers or implement encoding.TextMarshaler"))
		}
		return &model.Schema{Type: []string{"object"}, AdditionalProperties: m.schemaFor(tt.Elem(), at)}
	case *types.Struct:
		return m.structSchema(tt, at)
	case *types.Interface:
		if !tt.Empty() {
			m.add(diag.New(diag.InterfaceAny, at, "interface type %s is mapped to {} (any value)", t).
				WithHint("add a //%s:type directive or a schema.typeOverrides entry", m.cfg.Prefix))
		}
		return &model.Schema{}
	}
	m.add(diag.New(diag.TypeUnsupported, at, "type %s cannot be encoded as JSON", t))
	return &model.Schema{}
}

func isByte(t types.Type) bool {
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Kind() == types.Uint8
}

func validMapKey(t types.Type) bool {
	if b, ok := t.Underlying().(*types.Basic); ok && b.Info()&(types.IsString|types.IsInteger) != 0 {
		return true
	}
	return hasMethod(t, "MarshalText")
}

// basic maps basic types. int is always int64 (determinism).
func (m *Mapper) basic(b *types.Basic, at diag.Pos) *model.Schema {
	s := func(typ, format string) *model.Schema {
		return &model.Schema{Type: []string{typ}, Format: format}
	}
	unsigned := func(format string) *model.Schema {
		zero := json.Number("0")
		x := s("integer", format)
		x.Minimum = &zero
		return x
	}
	switch b.Kind() {
	case types.Bool, types.UntypedBool:
		return s("boolean", "")
	case types.String, types.UntypedString:
		return s("string", "")
	case types.Int, types.Int64, types.UntypedInt, types.UntypedRune:
		return s("integer", "int64")
	case types.Int8, types.Int16, types.Int32:
		return s("integer", "int32")
	case types.Uint, types.Uint64, types.Uintptr:
		return unsigned("int64")
	case types.Uint8, types.Uint16, types.Uint32:
		return unsigned("int32")
	case types.Float32:
		return s("number", "float")
	case types.Float64, types.UntypedFloat:
		return s("number", "double")
	}
	m.add(diag.New(diag.TypeUnsupported, at, "type %s cannot be encoded as JSON", b))
	return &model.Schema{}
}

// hasMethod reports whether t or *t has a method with the given name taking
// no arguments (MarshalJSON, MarshalText).
func hasMethod(t types.Type, name string) bool {
	obj, _, _ := types.LookupFieldOrMethod(t, true, nil, name)
	fn, ok := obj.(*types.Func)
	if !ok {
		return false
	}
	sig := fn.Signature()
	return sig.Params().Len() == 0 && sig.Results().Len() == 2
}

// typeKey is the qualified type string used for component identity and
// x-go-type, e.g. example.com/x.Page[example.com/y.User].
func typeKey(t types.Type) string {
	return types.TypeString(t, func(p *types.Package) string { return p.Path() })
}

// overrideKey is "<importpath>.<TypeName>" of the (origin) type.
func overrideKey(obj *types.TypeName) string {
	if obj.Pkg() == nil {
		return obj.Name()
	}
	return obj.Pkg().Path() + "." + obj.Name()
}

// named maps a named type. Sources are tried in precedence order: `type`
// directive, type override, built-in override, json.Marshaler,
// encoding.TextMarshaler, then the underlying type.
func (m *Mapper) named(n *types.Named, at diag.Pos) *model.Schema {
	obj := n.Obj()
	pos := m.pos(obj, at)
	key := typeKey(n)
	if e := m.comps[key]; e != nil {
		return &model.Schema{Ref: e.comp}
	}
	g := m.Group(obj)
	var typeDirs []directive.Directive
	if g != nil {
		typeDirs = g.Directives
	}

	// `type` directive replaces the mapping.
	var base *model.Schema
	structural := false
	if d, ok := firstOf(typeDirs, directive.Type); ok {
		base = &model.Schema{Type: []string{d.Value.(string)}}
	} else if o, ok := m.ovr[overrideKey(obj)]; ok { // type override, inlined
		return m.inlineOverride(o.Clone(), typeDirs)
	} else if b := m.builtin(obj); b != nil { // built-in override
		return m.inlineOverride(b, typeDirs)
	} else if hasMethod(n, "MarshalJSON") { // json.Marshaler
		m.add(diag.New(diag.MarshalerAny, pos, "type %s implements json.Marshaler; schema is {}", key).
			WithHint("add a schema.typeOverrides entry or a //%s:type directive on the type", m.cfg.Prefix))
		return m.inlineNamed(&model.Schema{}, obj, typeDirs)
	} else if hasMethod(n, "MarshalText") {
		base = &model.Schema{Type: []string{"string"}}
	} else {
		structural = true
	}

	enum := m.inferEnum(n, typeDirs)
	_, enumDirective := firstOf(typeDirs, directive.Enum)
	_, explicit := firstOf(typeDirs, directive.Name)
	isStruct := structural && structOf(n) != nil
	if !isStruct && len(enum) == 0 && !enumDirective && !explicit { // inline
		if base == nil {
			base = m.schemaFor(n.Underlying(), pos)
		} else {
			base = base.Clone()
		}
		return m.inlineNamed(base, obj, typeDirs)
	}

	// Component. Register before building, so recursion yields $ref.
	e := &entry{
		comp:     &model.Component{GoType: key},
		obj:      obj,
		named:    n,
		base:     baseName(n, typeDirs),
		explicit: explicit,
		pos:      pos,
	}
	switch {
	case base != nil:
		e.typ = base.Type
	case isStruct:
		e.typ = []string{"object"}
	}
	m.comps[key] = e
	m.order = append(m.order, e)

	var s *model.Schema
	switch {
	case base != nil:
		s = base.Clone()
	case isStruct:
		s = m.structSchema(structOf(n), pos)
	default:
		s = m.schemaFor(n.Underlying(), pos).Clone()
	}
	e.typ = s.Type
	if len(enum) > 0 {
		s.Enum = enum
	}
	s.Description = m.prog.DocFor(obj)
	m.keywords(s, s.Type, typeDirs, directive.TypeContext)
	if m.cfg.Output.SourceInfo {
		s.Extensions = append(s.Extensions, model.Extension{Key: "x-go-type", Value: key})
	}
	e.comp.Schema = s
	return &model.Schema{Ref: e.comp}
}

// inlineNamed finishes an inlined named type: type directives refine it and
// the type's doc becomes the description.
func (m *Mapper) inlineNamed(s *model.Schema, obj *types.TypeName, typeDirs []directive.Directive) *model.Schema {
	s = s.Clone()
	if s.Description == "" {
		s.Description = m.prog.DocFor(obj)
	}
	m.keywords(s, s.Type, typeDirs, directive.TypeContext)
	// Type-level examples of inlined types are schema examples unless the
	// type is the message payload itself.
	if !m.messages[obj] {
		for _, d := range typeDirs {
			if d.Name == directive.Example {
				addExample(s, d)
			}
		}
	}
	return s
}

// inlineOverride finishes a typeOverrides or built-in schema: type
// directives refine it, but the type's own doc comment is not used (it
// usually belongs to a third-party package, e.g. time.Time).
func (m *Mapper) inlineOverride(s *model.Schema, typeDirs []directive.Directive) *model.Schema {
	s = s.Clone()
	m.keywords(s, s.Type, typeDirs, directive.TypeContext)
	return s
}

func firstOf(ds []directive.Directive, name string) (directive.Directive, bool) {
	for _, d := range ds {
		if d.Name == name {
			return d, true
		}
	}
	return directive.Directive{}, false
}

// baseName is the component base name.
func baseName(n *types.Named, typeDirs []directive.Directive) string {
	if d, ok := firstOf(typeDirs, directive.Name); ok {
		return d.Value.(string)
	}
	return sanitize(argName(n))
}

// argName names a type for component names: Page[User] →
// Page_User, Page[[]User] → Page_List_User, Page[map[string]int] →
// Page_Map_string_int.
func argName(t types.Type) string {
	switch tt := types.Unalias(t).(type) {
	case *types.Named:
		name := tt.Obj().Name()
		if args := tt.TypeArgs(); args != nil {
			for i := range args.Len() {
				name += "_" + argName(args.At(i))
			}
		}
		return name
	case *types.Basic:
		return tt.Name()
	case *types.Pointer:
		return argName(tt.Elem())
	case *types.Slice:
		return "List_" + argName(tt.Elem())
	case *types.Array:
		return "List_" + argName(tt.Elem())
	case *types.Map:
		return "Map_" + argName(tt.Key()) + "_" + argName(tt.Elem())
	}
	return "Any"
}

// sanitize keeps component names within [A-Za-z0-9._-] (AsyncAPI key syntax).
func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, s)
}

// structSchema maps a struct.
func (m *Mapper) structSchema(st *types.Struct, at diag.Pos) *model.Schema {
	s := &model.Schema{Type: []string{"object"}}
	for _, f := range jsonFields(st) {
		fpos := m.pos(f.v, at)
		var fieldDirs []directive.Directive
		if g := m.prog.GroupFor(f.v.Origin()); g != nil && g.Context == directive.FieldContext {
			fieldDirs = g.Directives
		}
		if _, ok := firstOf(fieldDirs, directive.Ignore); ok {
			continue
		}
		ps := m.schemaFor(f.typ, fpos)
		if f.quoted {
			ps = &model.Schema{Type: []string{"string"}}
		}
		nullable := m.nullable(f, fieldDirs)
		ps = m.refineField(ps, fieldDirs, m.prog.DocFor(f.v), nullable)
		s.Properties = append(s.Properties, model.Property{Name: f.name, Schema: ps})
		if m.required(f, fieldDirs) {
			s.Required = append(s.Required, f.name)
		}
	}
	return s
}

// required applies the required policy.
func (m *Mapper) required(f jsonField, ds []directive.Directive) bool {
	if _, ok := firstOf(ds, directive.Required); ok {
		return true
	}
	if _, ok := firstOf(ds, directive.Optional); ok {
		return false
	}
	switch m.cfg.Schema.Required {
	case config.RequiredAll:
		return true
	case config.RequiredNone:
		return false
	}
	return !f.omitEmpty
}

// nullable reports whether a field's schema admits null.
func (m *Mapper) nullable(f jsonField, ds []directive.Directive) bool {
	if _, ok := firstOf(ds, directive.Nullable); ok {
		return true
	}
	if f.omitEmpty || f.quoted {
		return false
	}
	switch types.Unalias(f.typ).(type) {
	case *types.Pointer:
		return true
	}
	switch f.typ.Underlying().(type) {
	case *types.Slice, *types.Map:
		return m.cfg.Schema.NullableCollections
	}
	return false
}

// refineField applies field directives, the field description and
// nullability to a property schema. A field `type` directive takes precedence over
// the type's own mapping.
func (m *Mapper) refineField(ps *model.Schema, ds []directive.Directive, doc string, nullable bool) *model.Schema {
	if d, ok := firstOf(ds, directive.Type); ok {
		ps = &model.Schema{Type: []string{d.Value.(string)}}
	}
	if ps.Ref != nil {
		w := &model.Schema{Description: doc}
		m.keywords(w, m.refType(ps.Ref), ds, directive.FieldContext)
		ref := &model.Schema{Ref: ps.Ref}
		switch {
		case nullable:
			w.OneOf = []*model.Schema{ref, {Type: []string{"null"}}}
		case w.IsAny():
			return ref
		default:
			w.AllOf = []*model.Schema{ref}
		}
		return w
	}
	ps = ps.Clone()
	if doc != "" {
		ps.Description = doc
	}
	m.keywords(ps, ps.Type, ds, directive.FieldContext)
	if nullable && len(ps.Type) > 0 && !slices.Contains(ps.Type, "null") { // {} stays {}
		ps.Type = append(ps.Type, "null")
		if len(ps.Enum) > 0 {
			ps.Enum = append(ps.Enum, json.RawMessage("null"))
		}
	}
	return ps
}

// refType returns the schema type of a component, known even while the
// component is still being built.
func (m *Mapper) refType(c *model.Component) []string {
	for _, e := range m.order {
		if e.comp == c {
			return e.typ
		}
	}
	return nil
}
