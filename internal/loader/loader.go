// Package loader loads the Go packages of the configured services with
// go/packages, maps packages to services and scans directives.
package loader

import (
	"cmp"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/tools/go/packages"

	"github.com/lewlazarus/asyncapi-gen/internal/config"
	"github.com/lewlazarus/asyncapi-gen/internal/diag"
	"github.com/lewlazarus/asyncapi-gen/internal/directive"
)

// loadMode loads syntax and type information for the service packages and
// all their dependencies; dependency syntax is needed for doc comments and
// directives of shared types (07 "Loading notes").
const loadMode = packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles |
	packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo |
	packages.NeedImports | packages.NeedDeps | packages.NeedModule

// Program is the loaded set of packages.
type Program struct {
	Fset     *token.FileSet
	Config   *config.Config
	Services []*Service // in config order

	registry *directive.Registry
	byPath   map[string]*packages.Package
	files    map[*token.File]fileInfo
	scanned  map[*ast.File]*directive.File
	docs     map[*ast.File]map[token.Pos]string
	diags    diag.List
}

type fileInfo struct {
	file *ast.File
	pkg  *packages.Package
}

// Service is a configured service with its packages and operation groups.
type Service struct {
	Config   config.Service
	Packages []*packages.Package // sorted by PkgPath
	Groups   []GroupRef          // operation-context groups, sorted by position
}

// GroupRef is a directive group with the file and package it belongs to.
type GroupRef struct {
	Group *directive.Group
	File  *ast.File
	Pkg   *packages.Package
}

// Load loads all services of cfg. It returns a nil Program only for errors
// that make analysis meaningless (configuration/loading errors, AG1008);
// directive diagnostics are recorded and loading continues. Every service is loaded (not only those
// selected on the command line) so that diagnostics such as AG1008 do not
// depend on --service.
func Load(cfg *config.Config, reg *directive.Registry) (*Program, diag.List) {
	p := &Program{
		Fset:     token.NewFileSet(),
		Config:   cfg,
		registry: reg,
		byPath:   map[string]*packages.Package{},
		files:    map[*token.File]fileInfo{},
		scanned:  map[*ast.File]*directive.File{},
		docs:     map[*ast.File]map[token.Pos]string{},
	}

	// 1. Membership: which packages does each service own?
	members := make([][]string, len(cfg.Services))
	var all []string
	for i, s := range cfg.Services {
		paths, ok := p.membership(s)
		if !ok {
			continue
		}
		members[i] = paths
		all = append(all, paths...)
	}
	slices.Sort(all)
	all = slices.Compact(all)
	if p.diags.HasErrors() || len(all) == 0 {
		return nil, p.diags
	}

	// 2. Load syntax and types of all service packages and their deps.
	roots, err := packages.Load(p.packagesConfig(loadMode), all...)
	if err != nil {
		p.diags.Add(diag.New(diag.PackagesLoadFailed, diag.Pos{}, "loading packages: %v", err))
		return nil, p.diags
	}
	packages.Visit(roots, nil, p.register)
	for _, r := range roots {
		p.loadErrors(r)
	}
	for _, pkg := range p.byPath {
		if !slices.Contains(roots, pkg) && pkg.Module != nil && pkg.Module.Main {
			p.loadErrors(pkg)
		}
	}
	if p.diags.HasErrors() {
		return nil, p.diags
	}

	// 3. Services, their packages and operation groups.
	owners := map[string][]string{} // package path → services with operations in it
	for i, s := range cfg.Services {
		svc := &Service{Config: s}
		for _, path := range members[i] {
			pkg := p.byPath[path]
			if pkg == nil {
				continue
			}
			svc.Packages = append(svc.Packages, pkg)
			hasOps := false
			for _, f := range pkg.Syntax {
				for _, g := range p.Directives(f).Groups {
					if g.Context == directive.OperationContext {
						svc.Groups = append(svc.Groups, GroupRef{Group: g, File: f, Pkg: pkg})
						hasOps = true
					}
				}
			}
			if hasOps {
				owners[path] = append(owners[path], s.Name)
			}
		}
		slices.SortFunc(svc.Packages, func(a, b *packages.Package) int { return strings.Compare(a.PkgPath, b.PkgPath) })
		slices.SortFunc(svc.Groups, func(a, b GroupRef) int { return p.comparePos(a.Group.Decl.Node.Pos(), b.Group.Decl.Node.Pos()) })
		p.Services = append(p.Services, svc)
	}

	// a package with operations belongs to exactly one service.
	// Directive diagnostics recorded above do not stop loading; only
	// this ownership conflict does.
	conflict := false
	for _, path := range sortedKeys(owners) {
		if names := owners[path]; len(names) > 1 {
			conflict = true
			p.diags.Add(diag.New(diag.PackageMultipleServices, diag.Pos{File: filepath.Base(cfg.Path)},
				"package %s has operation annotations and is matched by services %s", path, quoteJoin(names)).
				WithHint("narrow the services' `packages` or add the package to `exclude`"))
		}
	}
	if conflict {
		return nil, p.diags
	}
	return p, p.diags
}

// Service returns the loaded service with the given name.
func (p *Program) Service(name string) *Service {
	for _, s := range p.Services {
		if s.Config.Name == name {
			return s
		}
	}
	return nil
}

// Diagnostics returns diagnostics accumulated after Load (lazy directive
// scans of dependency files, on-demand loads).
func (p *Program) Diagnostics() diag.List { return p.diags }

func (p *Program) packagesConfig(mode packages.LoadMode) *packages.Config {
	cfg := &packages.Config{
		Mode:      mode,
		Dir:       p.Config.LoadDir,
		Fset:      p.Fset,
		ParseFile: parseFile,
	}
	if len(p.Config.BuildTags) > 0 {
		cfg.BuildFlags = []string{"-tags=" + strings.Join(p.Config.BuildTags, ",")}
	}
	return cfg
}

// parseFile parses with comments and drops function bodies: directives never
// live inside bodies (misplaced directives are still found via File.Comments), and
// skipping bodies makes type-checking all dependencies from source cheap.
// Generic functions keep their bodies, since go/types requires them.
func parseFile(fset *token.FileSet, filename string, src []byte) (*ast.File, error) {
	f, err := parser.ParseFile(fset, filename, src, parser.ParseComments|parser.SkipObjectResolution)
	if f != nil {
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Type.TypeParams.NumFields() == 0 {
				fd.Body = nil
			}
		}
	}
	return f, err
}

// bodyStrippingArtifact reports type errors caused by parseFile.
// Both forms are covered: `"fmt" imported and not used` and
// `"x/y" imported as z and not used`.
func bodyStrippingArtifact(e packages.Error) bool {
	return e.Kind == packages.TypeError && unusedImportRe.MatchString(e.Msg)
}

var unusedImportRe = regexp.MustCompile(` imported (as \S+ )?and not used$`)

// membership returns the import paths of the packages matched by the
// service's patterns minus its excludes.
func (p *Program) membership(s config.Service) ([]string, bool) {
	match := func(pattern string) ([]string, error) {
		pkgs, err := packages.Load(p.packagesConfig(packages.NeedName|packages.NeedFiles), pattern)
		if err != nil {
			return nil, err
		}
		var out []string
		for _, pkg := range pkgs {
			if pkg.PkgPath == "" || len(pkg.GoFiles)+len(pkg.IgnoredFiles) == 0 && len(pkg.Errors) > 0 {
				continue // e.g. directory does not exist
			}
			out = append(out, pkg.PkgPath)
		}
		return out, nil
	}

	var paths []string
	ok := true
	for _, pattern := range s.Packages {
		m, err := match(pattern)
		if err != nil {
			p.diags.Add(diag.New(diag.PackagesLoadFailed, s.Pos, "service %q: listing %q: %v", s.Name, pattern, err).WithService(s.Name))
			ok = false
			continue
		}
		if len(m) == 0 {
			p.diags.Add(diag.New(diag.PatternNoPackages, s.Pos, "service %q: pattern %q matched no packages", s.Name, pattern).
				WithService(s.Name).WithHint("patterns are relative to load.dir (%s)", p.rel(p.Config.LoadDir)))
			ok = false
			continue
		}
		paths = append(paths, m...)
	}
	for _, pattern := range s.Exclude {
		m, err := match(pattern)
		if err != nil {
			p.diags.Add(diag.New(diag.PackagesLoadFailed, s.Pos, "service %q: listing exclude %q: %v", s.Name, pattern, err).WithService(s.Name))
			ok = false
			continue
		}
		paths = slices.DeleteFunc(paths, func(path string) bool { return slices.Contains(m, path) })
	}
	slices.Sort(paths)
	return slices.Compact(paths), ok
}

func (p *Program) register(pkg *packages.Package) {
	if pkg.PkgPath == "" || p.byPath[pkg.PkgPath] != nil {
		return
	}
	p.byPath[pkg.PkgPath] = pkg
	for _, f := range pkg.Syntax {
		if tf := p.Fset.File(f.Pos()); tf != nil {
			p.files[tf] = fileInfo{file: f, pkg: pkg}
		}
	}
}

// loadErrors reports package errors as AG1012 (verbatim, with positions).
func (p *Program) loadErrors(pkg *packages.Package) {
	for _, e := range pkg.Errors {
		if bodyStrippingArtifact(e) {
			continue
		}
		p.diags.Add(diag.New(diag.PackagesLoadFailed, p.errPos(e.Pos), "package %s: %s", pkg.PkgPath, e.Msg))
	}
}

// errPos converts a go/packages "file:line:col" position.
func (p *Program) errPos(s string) diag.Pos {
	if s == "" || s == "-" {
		return diag.Pos{}
	}
	parts := strings.Split(s, ":")
	// The file name may contain ':' on Windows; line and column are the last
	// numeric parts.
	pos := diag.Pos{File: s}
	var nums []int
	for len(parts) > 1 {
		var n int
		if _, err := fmt.Sscanf(parts[len(parts)-1], "%d", &n); err != nil {
			break
		}
		nums = append([]int{n}, nums...)
		parts = parts[:len(parts)-1]
	}
	pos.File = p.rel(strings.Join(parts, ":"))
	if len(nums) > 0 {
		pos.Line = nums[0]
	}
	if len(nums) > 1 {
		pos.Column = nums[1]
	}
	return pos
}

// Package returns the package with the given import path, loading it on
// demand. It returns nil and an error if it cannot be loaded.
func (p *Program) Package(path string) (*packages.Package, error) {
	if pkg := p.byPath[path]; pkg != nil {
		return pkg, nil
	}
	pkgs, err := packages.Load(p.packagesConfig(loadMode), path)
	if err != nil {
		return nil, err
	}
	var errs []error
	for _, pkg := range pkgs {
		for _, e := range pkg.Errors {
			if !bodyStrippingArtifact(e) {
				errs = append(errs, errors.New(e.Msg))
			}
		}
	}
	if len(pkgs) != 1 || len(errs) > 0 || pkgs[0].Types == nil {
		if len(errs) == 0 {
			errs = append(errs, fmt.Errorf("package %s not found", path))
		}
		return nil, errors.Join(errs...)
	}
	packages.Visit(pkgs, nil, p.register)
	return p.byPath[path], nil
}

// File returns the syntax file and package containing pos, if loaded.
func (p *Program) File(pos token.Pos) (*ast.File, *packages.Package) {
	tf := p.Fset.File(pos)
	if tf == nil {
		return nil, nil
	}
	fi := p.files[tf]
	return fi.file, fi.pkg
}

// Directives returns the (cached) directive scan of a file. Diagnostics of
// the scan are recorded once per file.
func (p *Program) Directives(f *ast.File) *directive.File {
	if res, ok := p.scanned[f]; ok {
		return res
	}
	res, ds := directive.ScanFile(p.Fset, f, directive.Options{
		Prefix:   p.Config.Prefix,
		Registry: p.registry,
		Rel:      p.rel,
	})
	p.scanned[f] = res
	p.diags.Add(ds...)
	return res
}

// GroupFor returns the directive group attached to the declaration of obj.
func (p *Program) GroupFor(obj types.Object) *directive.Group {
	if obj == nil || !obj.Pos().IsValid() {
		return nil
	}
	f, _ := p.File(obj.Pos())
	if f == nil {
		return nil
	}
	return p.Directives(f).Lookup(obj.Pos())
}

// Pos converts a token position into a diagnostic position.
func (p *Program) Pos(pos token.Pos) diag.Pos {
	if !pos.IsValid() {
		return diag.Pos{}
	}
	position := p.Fset.Position(pos)
	return diag.Pos{File: p.rel(position.Filename), Line: position.Line, Column: position.Column}
}

// rel returns path relative to the config directory with forward slashes,
// or unchanged if it is outside of it (e.g. the module cache).
func (p *Program) rel(path string) string {
	if path == "" {
		return path
	}
	r, err := filepath.Rel(p.Config.Dir, path)
	if err != nil || strings.HasPrefix(r, "..") {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(r)
}

func (p *Program) comparePos(a, b token.Pos) int {
	pa, pb := p.Fset.Position(a), p.Fset.Position(b)
	return cmp.Or(strings.Compare(pa.Filename, pb.Filename), cmp.Compare(pa.Offset, pb.Offset))
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func quoteJoin(names []string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = fmt.Sprintf("%q", n)
	}
	return strings.Join(q, ", ")
}
