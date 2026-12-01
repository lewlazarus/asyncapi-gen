// Package resolve resolves TypeRefs and ValueRefs written in directives to
// go/types objects.
package resolve

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
	"strconv"

	"golang.org/x/tools/go/packages"

	"github.com/lewlazarus/asyncapi-gen/internal/diag"
	"github.com/lewlazarus/asyncapi-gen/internal/directive"
	"github.com/lewlazarus/asyncapi-gen/internal/loader"
)

// Site is where a reference is written: the file (for its imports), the
// package (for unqualified names) and the directive position.
type Site struct {
	File *ast.File
	Pkg  *packages.Package
	Pos  diag.Pos
}

// Resolver resolves references against a loaded program.
type Resolver struct {
	prog *loader.Program
}

// New returns a resolver for prog.
func New(prog *loader.Program) *Resolver { return &Resolver{prog: prog} }

// Type resolves a TypeRef to a type name.
func (r *Resolver) Type(site Site, q directive.QualIdent) (*types.TypeName, *diag.Diagnostic) {
	obj, d := r.lookup(site, q, true)
	if d != nil {
		return nil, d
	}
	tn, ok := obj.(*types.TypeName)
	if !ok {
		return nil, fail(diag.TypeRefNotType, site, "%s is a %s, not a type", q, kindOf(obj))
	}
	if named, ok := tn.Type().(*types.Named); ok && named.TypeParams().Len() > 0 {
		return nil, fail(diag.TypeRefUnsupported, site, "%s is a generic type; generic message types are not supported", q)
	}
	return tn, nil
}

// Value is a resolved address reference.
type Value struct {
	Obj    types.Object // *types.Const or *types.Var
	String string       // the constant string value
	Symbol string       // "<importpath>.<Name>"
}

// Value resolves a ValueRef to its constant string value.
func (r *Resolver) Value(site Site, q directive.QualIdent) (Value, *diag.Diagnostic) {
	obj, d := r.lookup(site, q, false)
	if d != nil {
		d.Code = diag.AddressRefUnresolved
		return Value{}, d
	}
	v := Value{Obj: obj, Symbol: obj.Pkg().Path() + "." + obj.Name()}
	switch o := obj.(type) {
	case *types.Const:
		if o.Val().Kind() != constant.String {
			return Value{}, fail(diag.AddressRefNotString, site, "constant %s is not a string (type %s)", q, o.Type())
		}
		v.String = constant.StringVal(o.Val())
		return v, nil

	case *types.Var:
		if b, ok := o.Type().Underlying().(*types.Basic); !ok || b.Info()&types.IsString == 0 {
			return Value{}, fail(diag.AddressRefNotString, site, "variable %s is not a string (type %s)", q, o.Type())
		}
		s, ok := r.varInitializer(o)
		if !ok {
			return Value{}, hinted(fail(diag.AddressRefVarNotConst, site, "variable %s has no constant string initializer", q), "declare the address as a const, or initialize the var with a constant expression")
		}
		v.String = s
		return v, nil
	}
	return Value{}, fail(diag.AddressRefNotValue, site, "%s is a %s; an address reference must name a package-level const or var", q, kindOf(obj))
}

// varInitializer returns the constant value of a package-level var's
// initializer expression.
func (r *Resolver) varInitializer(v *types.Var) (string, bool) {
	f, pkg := r.prog.File(v.Pos())
	if f == nil || pkg == nil || pkg.TypesInfo == nil {
		return "", false
	}
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, name := range vs.Names {
				if name.Pos() != v.Pos() {
					continue
				}
				if len(vs.Values) != len(vs.Names) {
					return "", false // no initializer, or multi-value call
				}
				tv, ok := pkg.TypesInfo.Types[vs.Values[i]]
				if !ok || tv.Value == nil || tv.Value.Kind() != constant.String {
					return "", false
				}
				return constant.StringVal(tv.Value), true
			}
		}
	}
	return "", false
}

// lookup finds the package-level object named by q. allowUniverse
// permits predeclared types such as string for unqualified TypeRefs.
func (r *Resolver) lookup(site Site, q directive.QualIdent, allowUniverse bool) (types.Object, *diag.Diagnostic) {
	var pkg *types.Package
	switch {
	case q.ImportPath != "": // full import path, loaded on demand
		p, err := r.prog.Package(q.ImportPath)
		if err != nil {
			return nil, fail(diag.TypeRefUnresolved, site, "cannot resolve %s: cannot load package %s: %v", q, q.ImportPath, err)
		}
		pkg = p.Types

	case q.Pkg != "": // package name imported in this file
		path, ok := importedAs(site, q.Pkg)
		if !ok {
			return nil, hinted(fail(diag.TypeRefUnresolved, site, "cannot resolve %s: package %q is not imported in this file", q, q.Pkg), "import it, or use the full import path: path/to/%s.%s", q.Pkg, q.Ident)
		}
		imp := site.Pkg.Imports[path]
		if imp == nil || imp.Types == nil {
			return nil, fail(diag.TypeRefUnresolved, site, "cannot resolve %s: package %s is not loaded", q, path)
		}
		pkg = imp.Types

	default: // unqualified: the declaring package
		pkg = site.Pkg.Types
	}

	obj := pkg.Scope().Lookup(q.Ident)
	if obj == nil && allowUniverse && q.Pkg == "" && q.ImportPath == "" {
		if u, ok := types.Universe.Lookup(q.Ident).(*types.TypeName); ok {
			obj = u
		}
	}
	if obj == nil {
		return nil, fail(diag.TypeRefUnresolved, site, "cannot resolve %s: %s not declared in package %s", q, q.Ident, pkg.Path())
	}
	return obj, nil
}

// importedAs returns the import path that the file imports under name.
// Dot and blank imports are not supported.
func importedAs(site Site, name string) (string, bool) {
	for _, spec := range site.File.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		if spec.Name != nil {
			if spec.Name.Name == name {
				return path, true
			}
			continue
		}
		if imp := site.Pkg.Imports[path]; imp != nil && imp.Name == name {
			return path, true
		}
	}
	return "", false
}

func kindOf(obj types.Object) string {
	switch obj.(type) {
	case *types.Func:
		return "func"
	case *types.Var:
		return "var"
	case *types.Const:
		return "const"
	case *types.TypeName:
		return "type"
	case *types.PkgName:
		return "package"
	}
	return fmt.Sprintf("%T", obj)
}

func hinted(d *diag.Diagnostic, format string, args ...any) *diag.Diagnostic {
	h := d.WithHint(format, args...)
	return &h
}

func fail(code diag.Code, site Site, format string, args ...any) *diag.Diagnostic {
	d := diag.New(code, site.Pos, format, args...)
	return &d
}
