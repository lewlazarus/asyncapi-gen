package directive

import (
	"go/ast"
	"go/token"
	"regexp"
	"strings"

	"github.com/lewlazarus/asyncapi-gen/internal/diag"
)

// DeclKind is the kind of declaration a Group is attached to.
type DeclKind uint8

const (
	FuncDecl DeclKind = iota + 1
	MethodDecl
	InterfaceMethodDecl
	VarDecl
	ConstDecl
	TypeDecl
	FieldDecl
)

var declKindNames = map[DeclKind]string{
	FuncDecl:            "function",
	MethodDecl:          "method",
	InterfaceMethodDecl: "interface method",
	VarDecl:             "var",
	ConstDecl:           "const",
	TypeDecl:            "type",
	FieldDecl:           "struct field",
}

func (k DeclKind) String() string { return declKindNames[k] }

// Decl describes the declaration a Group is attached to.
type Decl struct {
	Kind DeclKind
	// Idents are the declared identifiers. Their positions match the Pos() of
	// the corresponding go/types objects. For an embedded field it is the
	// type's identifier.
	Idents  []*ast.Ident
	Recv    string // methods: receiver base type name
	RecvPtr bool   // methods: pointer receiver
	Owner   string // interface methods: interface name; fields: enclosing type name ("" if anonymous)
	Node    ast.Node
}

// Name returns the first declared name.
func (d Decl) Name() string {
	if len(d.Idents) == 0 {
		return ""
	}
	return d.Idents[0].Name
}

// Directive is one parsed directive line.
type Directive struct {
	Name   string
	Args   string // raw arguments, trimmed
	Value  any    // parsed arguments; type depends on the spec's ArgKind
	Pos    diag.Pos
	TokPos token.Pos
}

// Block is an operation block: the `operation` directive and the
// directives following it.
type Block struct {
	Operation  Directive
	Args       OperationArgs
	Directives []Directive
}

// First returns the first directive with the given name.
func (b *Block) First(name string) (Directive, bool) { return first(b.Directives, name) }

// All returns all directives with the given name, in source order.
func (b *Block) All(name string) []Directive { return all(b.Directives, name) }

// Group is a comment group (or, for fields, doc + line comment) that contains
// at least one valid directive.
type Group struct {
	Context    Context
	Decl       Decl
	Doc        string      // doc text
	Directives []Directive // valid directives in source order
	Blocks     []Block     // operation context only
}

// First returns the first directive with the given name.
func (g *Group) First(name string) (Directive, bool) { return first(g.Directives, name) }

// All returns all directives with the given name, in source order.
func (g *Group) All(name string) []Directive { return all(g.Directives, name) }

// Has reports whether the group has a directive with the given name.
func (g *Group) Has(name string) bool { _, ok := g.First(name); return ok }

func first(ds []Directive, name string) (Directive, bool) {
	for _, d := range ds {
		if d.Name == name {
			return d, true
		}
	}
	return Directive{}, false
}

func all(ds []Directive, name string) []Directive {
	var out []Directive
	for _, d := range ds {
		if d.Name == name {
			out = append(out, d)
		}
	}
	return out
}

// File is the scan result for one Go file.
type File struct {
	Filename string
	Groups   []*Group // in source order
	byIdent  map[token.Pos]*Group
}

// Lookup returns the group attached to the declaration whose identifier is at
// pos (e.g. types.Object.Pos()), or nil.
func (f *File) Lookup(pos token.Pos) *Group {
	if f == nil {
		return nil
	}
	return f.byIdent[pos]
}

// Options configure scanning.
type Options struct {
	Prefix   string
	Registry *Registry
	// Rel converts an absolute file name to the path used in diagnostics.
	// Nil keeps file names unchanged.
	Rel func(string) string
}

// nameRe is the directive name syntax.
var nameRe = regexp.MustCompile(`^[a-z][a-zA-Z0-9]*(\.[a-z][a-zA-Z0-9]*)*$`)

// ScanFile scans one parsed file (parsed with parser.ParseComments).
func ScanFile(fset *token.FileSet, f *ast.File, opt Options) (*File, diag.List) {
	filename := fset.Position(f.Package).Filename
	s := &scanner{
		fset:     fset,
		opt:      opt,
		consumed: map[*ast.CommentGroup]bool{},
		out:      &File{Filename: filename, byIdent: map[token.Pos]*Group{}},
	}
	if strings.HasSuffix(filename, "_test.go") {
		return s.out, nil
	}
	s.decls(f.Decls)
	s.unattached(f.Comments)
	return s.out, s.diags
}

type scanner struct {
	fset     *token.FileSet
	opt      Options
	consumed map[*ast.CommentGroup]bool
	out      *File
	diags    diag.List
}

func (s *scanner) pos(p token.Pos) diag.Pos {
	position := s.fset.Position(p)
	file := position.Filename
	if s.opt.Rel != nil {
		file = s.opt.Rel(file)
	}
	return diag.Pos{File: file, Line: position.Line, Column: position.Column}
}

func (s *scanner) decls(decls []ast.Decl) {
	for _, d := range decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			decl := Decl{Kind: FuncDecl, Idents: []*ast.Ident{d.Name}, Node: d}
			if d.Recv != nil && len(d.Recv.List) > 0 {
				decl.Kind = MethodDecl
				decl.Recv, decl.RecvPtr = recvType(d.Recv.List[0].Type)
			}
			s.attach(OperationContext, decl, d.Doc)
		case *ast.GenDecl:
			single := d.Lparen == token.NoPos
			for _, spec := range d.Specs {
				switch spec := spec.(type) {
				case *ast.TypeSpec:
					doc := spec.Doc
					if doc == nil && single {
						doc = d.Doc
					}
					s.attach(TypeContext, Decl{Kind: TypeDecl, Idents: []*ast.Ident{spec.Name}, Node: spec}, doc)
					s.walkType(spec.Type, spec.Name.Name)
				case *ast.ValueSpec:
					doc := spec.Doc
					if doc == nil && single {
						doc = d.Doc
					}
					kind := VarDecl
					if d.Tok == token.CONST {
						kind = ConstDecl
					}
					s.attach(OperationContext, Decl{Kind: kind, Idents: spec.Names, Node: spec}, doc)
				}
			}
		}
	}
}

// walkType finds struct fields and interface methods, including those of
// anonymous nested types.
func (s *scanner) walkType(expr ast.Expr, owner string) {
	switch t := expr.(type) {
	case *ast.StructType:
		for _, field := range t.Fields.List {
			idents := field.Names
			if len(idents) == 0 {
				if id := embeddedIdent(field.Type); id != nil {
					idents = []*ast.Ident{id}
				}
			}
			s.attach(FieldContext, Decl{Kind: FieldDecl, Idents: idents, Owner: owner, Node: field}, field.Doc, field.Comment)
			s.walkType(field.Type, "")
		}
	case *ast.InterfaceType:
		for _, m := range t.Methods.List {
			if _, ok := m.Type.(*ast.FuncType); ok && len(m.Names) > 0 {
				s.attach(OperationContext, Decl{Kind: InterfaceMethodDecl, Idents: m.Names, Owner: owner, Node: m}, m.Doc)
			}
		}
	case *ast.StarExpr:
		s.walkType(t.X, "")
	case *ast.ArrayType:
		s.walkType(t.Elt, "")
	case *ast.MapType:
		s.walkType(t.Key, "")
		s.walkType(t.Value, "")
	}
}

func recvType(expr ast.Expr) (name string, ptr bool) {
	if star, ok := expr.(*ast.StarExpr); ok {
		ptr, expr = true, star.X
	}
	switch t := expr.(type) {
	case *ast.IndexExpr:
		expr = t.X
	case *ast.IndexListExpr:
		expr = t.X
	}
	if id, ok := expr.(*ast.Ident); ok {
		return id.Name, ptr
	}
	return "", ptr
}

func embeddedIdent(expr ast.Expr) *ast.Ident {
	switch t := expr.(type) {
	case *ast.Ident:
		return t
	case *ast.StarExpr:
		return embeddedIdent(t.X)
	case *ast.SelectorExpr:
		return t.Sel
	case *ast.IndexExpr:
		return embeddedIdent(t.X)
	case *ast.IndexListExpr:
		return embeddedIdent(t.X)
	}
	return nil
}

// rawLine is a directive line before validation.
type rawLine struct {
	name, args string
	pos        diag.Pos
	tok        token.Pos
}

// lines extracts directive lines with our prefix from a comment group and
// reports look-alikes.
func (s *scanner) lines(cg *ast.CommentGroup) []rawLine {
	if cg == nil {
		return nil
	}
	prefix := s.opt.Prefix + ":"
	var out []rawLine
	for _, c := range cg.List {
		if strings.HasPrefix(c.Text, "/*") {
			if strings.Contains(c.Text, prefix) {
				s.diags.Add(diag.New(diag.DirectiveInBlockComment, s.pos(c.Slash), "directive-like text %q inside a /* */ comment is ignored", prefix).
					WithHint("use a // line comment: //%s...", prefix))
			}
			continue
		}
		body := strings.TrimPrefix(c.Text, "//")
		if rest, ok := strings.CutPrefix(body, prefix); ok {
			rest = strings.TrimRight(rest, " \t\r")
			name, args := rest, ""
			if i := strings.IndexAny(rest, " \t"); i >= 0 {
				name, args = rest[:i], strings.TrimSpace(rest[i+1:])
			}
			out = append(out, rawLine{name: name, args: args, pos: s.pos(c.Slash), tok: c.Slash})
			continue
		}
		if trimmed := strings.TrimLeft(body, " \t"); trimmed != body && strings.HasPrefix(trimmed, prefix) {
			s.diags.Add(diag.New(diag.DirectiveSpaced, s.pos(c.Slash), "%q looks like a directive but has a space after //; it is ignored", strings.TrimSpace(c.Text)).
				WithHint("write //%s without a space", strings.Fields(trimmed)[0]))
		}
	}
	return out
}

// attach parses the directives of the comment groups of one declaration.
func (s *scanner) attach(ctx Context, decl Decl, cgs ...*ast.CommentGroup) {
	var raws []rawLine
	for _, cg := range cgs {
		if cg == nil {
			continue
		}
		s.consumed[cg] = true
		raws = append(raws, s.lines(cg)...)
	}
	if len(raws) == 0 {
		return
	}

	var ds []Directive
	for _, r := range raws {
		if d, ok := s.validate(ctx, decl, r); ok {
			ds = append(ds, d)
		} else if r.name == Operation && ctx == OperationContext {
			// Keep a placeholder so the block's other directives are not
			// reported again as AG2005; blocks() drops it.
			ds = append(ds, Directive{Name: Operation, Pos: r.pos, TokPos: r.tok})
		}
	}
	if len(ds) == 0 {
		return
	}

	g := &Group{Context: ctx, Decl: decl, Directives: ds, Doc: docText(cgs...)}
	switch ctx {
	case OperationContext:
		g.Blocks = s.blocks(ds)
	default:
		s.cardinality(ds)
		if ctx == FieldContext {
			req, hasReq := g.First(Required)
			if _, hasOpt := g.First(Optional); hasReq && hasOpt {
				s.diags.Add(diag.New(diag.DirectiveArgs, req.Pos, "a field cannot be both required and optional"))
			}
		}
	}
	s.out.Groups = append(s.out.Groups, g)
	for _, id := range decl.Idents {
		s.out.byIdent[id.Pos()] = g
	}
}

func (s *scanner) validate(ctx Context, decl Decl, r rawLine) (Directive, bool) {
	full := s.opt.Prefix + ":" + r.name
	spec, ok := s.opt.Registry.Lookup(r.name)
	if !nameRe.MatchString(r.name) || !ok {
		d := diag.New(diag.DirectiveUnknown, r.pos, "unknown directive %q", full)
		if sug := s.opt.Registry.Suggest(r.name); sug != "" {
			d = d.WithHint("did you mean %q?", s.opt.Prefix+":"+sug)
		}
		s.diags.Add(d)
		return Directive{}, false
	}
	if spec.Contexts&ctx == 0 {
		s.diags.Add(diag.New(diag.DirectiveContext, r.pos, "directive %q is not allowed on a %s", full, decl.Kind).
			WithHint("allowed on: %s", allowedOn(spec.Contexts)))
		return Directive{}, false
	}
	val, d := parseArgs(spec, r.args, r.pos)
	if d != nil {
		s.diags.Add(*d)
		return Directive{}, false
	}
	return Directive{Name: r.name, Args: r.args, Value: val, Pos: r.pos, TokPos: r.tok}, true
}

func allowedOn(c Context) string {
	var parts []string
	if c&OperationContext != 0 {
		parts = append(parts, "functions, methods, interface methods, vars and consts")
	}
	if c&TypeContext != 0 {
		parts = append(parts, "type declarations")
	}
	if c&FieldContext != 0 {
		parts = append(parts, "struct fields")
	}
	return strings.Join(parts, "; ")
}

// blocks splits operation-context directives into operation blocks.
func (s *scanner) blocks(ds []Directive) []Block {
	var blocks []Block
	broken := false // inside the block of an invalid operation directive
	for _, d := range ds {
		if d.Name == Operation {
			args, ok := d.Value.(OperationArgs)
			broken = !ok
			if ok {
				blocks = append(blocks, Block{Operation: d, Args: args})
			}
			continue
		}
		if broken {
			continue // already reported via the operation directive
		}
		if len(blocks) == 0 {
			s.diags.Add(diag.New(diag.DirectiveBeforeOp, d.Pos, "directive %q appears before any %q directive", s.opt.Prefix+":"+d.Name, s.opt.Prefix+":"+Operation).
				WithHint("put //%s:%s <action> <address> first", s.opt.Prefix, Operation))
			continue
		}
		b := &blocks[len(blocks)-1]
		b.Directives = append(b.Directives, d)
	}
	for i := range blocks {
		b := &blocks[i]
		s.cardinality(b.Directives)
		if _, ok := b.First(Message); !ok {
			s.diags.Add(diag.New(diag.OperationNoMessage, b.Operation.Pos, "operation has no %q directive", s.opt.Prefix+":"+Message))
		}
		if _, ok := b.First(ID); !ok && len(blocks) > 1 {
			s.diags.Add(diag.New(diag.OperationIDRequired, b.Operation.Pos, "operation needs an %q directive because the comment declares %d operations", s.opt.Prefix+":"+ID, len(blocks)))
		}
	}
	return blocks
}

// cardinality reports repeated non-repeatable directives (AG2007).
func (s *scanner) cardinality(ds []Directive) {
	seen := map[string]bool{}
	for _, d := range ds {
		spec, _ := s.opt.Registry.Lookup(d.Name)
		if !spec.Repeat && seen[d.Name] {
			s.diags.Add(diag.New(diag.DirectiveRepeated, d.Pos, "directive %q may appear only once here", s.opt.Prefix+":"+d.Name))
		}
		seen[d.Name] = true
	}
}

// unattached reports directives in comment groups that are not attached to
// any declaration, plus look-alikes in those groups.
func (s *scanner) unattached(groups []*ast.CommentGroup) {
	for _, cg := range groups {
		if s.consumed[cg] {
			continue
		}
		for _, r := range s.lines(cg) {
			s.diags.Add(diag.New(diag.DirectiveUnattached, r.pos, "directive %q is not attached to a declaration and is ignored", s.opt.Prefix+":"+r.name).
				WithHint("place it in the doc comment directly above a func, type, var, const or struct field"))
		}
	}
}

// docText returns the doc text of the first non-empty comment group:
// comment markers and directive lines removed, surrounding blank
// lines trimmed.
func docText(cgs ...*ast.CommentGroup) string {
	for _, cg := range cgs {
		if t := DocText(cg); t != "" {
			return t
		}
	}
	return ""
}

// DocText returns the doc text of a comment group. It is exported so
// that the schema mapper can read descriptions of declarations that carry no
// directives.
func DocText(cg *ast.CommentGroup) string {
	if cg == nil {
		return ""
	}
	return strings.TrimSpace(cg.Text()) // Text drops //name:args directive lines
}
