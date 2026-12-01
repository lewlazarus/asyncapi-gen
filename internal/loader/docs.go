package loader

import (
	"go/ast"
	"go/token"
	"go/types"

	"github.com/lewlazarus/asyncapi-gen/internal/directive"
)

// DocFor returns the doc text of the declaration of obj:
// type and value specs, functions, and struct fields (doc comment, else the
// trailing line comment). It returns "" if the source is not loaded.
func (p *Program) DocFor(obj types.Object) string {
	if obj == nil || !obj.Pos().IsValid() {
		return ""
	}
	if v, ok := obj.(*types.Var); ok {
		obj = v.Origin()
	}
	f, _ := p.File(obj.Pos())
	if f == nil {
		return ""
	}
	idx, ok := p.docs[f]
	if !ok {
		idx = indexDocs(f)
		p.docs[f] = idx
	}
	return idx[obj.Pos()]
}

// indexDocs maps declared identifier positions to doc text.
func indexDocs(f *ast.File) map[token.Pos]string {
	idx := map[token.Pos]string{}
	set := func(ids []*ast.Ident, cgs ...*ast.CommentGroup) {
		for _, cg := range cgs {
			if t := directive.DocText(cg); t != "" {
				for _, id := range ids {
					idx[id.Pos()] = t
				}
				return
			}
		}
	}
	var walkType func(ast.Expr)
	walkType = func(e ast.Expr) {
		switch t := e.(type) {
		case *ast.StructType:
			for _, fld := range t.Fields.List {
				ids := fld.Names
				if len(ids) == 0 {
					if id := embeddedIdent(fld.Type); id != nil {
						ids = []*ast.Ident{id}
					}
				}
				set(ids, fld.Doc, fld.Comment)
				walkType(fld.Type)
			}
		case *ast.StarExpr:
			walkType(t.X)
		case *ast.ArrayType:
			walkType(t.Elt)
		case *ast.MapType:
			walkType(t.Key)
			walkType(t.Value)
		}
	}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			set([]*ast.Ident{d.Name}, d.Doc)
		case *ast.GenDecl:
			single := d.Lparen == token.NoPos
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					doc := s.Doc
					if doc == nil && single {
						doc = d.Doc
					}
					set([]*ast.Ident{s.Name}, doc)
					walkType(s.Type)
				case *ast.ValueSpec:
					doc := s.Doc
					if doc == nil && single {
						doc = d.Doc
					}
					set(s.Names, doc, s.Comment)
				}
			}
		}
	}
	return idx
}

func embeddedIdent(e ast.Expr) *ast.Ident {
	switch t := e.(type) {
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
