package loader_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rogpeppe/go-internal/txtar"

	"github.com/lewlazarus/asyncapi-gen/internal/binding/nats"
	"github.com/lewlazarus/asyncapi-gen/internal/config"
	"github.com/lewlazarus/asyncapi-gen/internal/diag"
	"github.com/lewlazarus/asyncapi-gen/internal/directive"
	"github.com/lewlazarus/asyncapi-gen/internal/loader"
)

// Setup writes a txtar archive into a temp dir and loads its config and
// program. It is used by this package's and other packages' tests via copy.
func setup(t *testing.T, archive string) (*loader.Program, diag.List) {
	t.Helper()
	dir := t.TempDir()
	for _, f := range txtar.Parse([]byte(archive)).Files {
		path := filepath.Join(dir, f.Name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, f.Data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg, ds := config.Load(filepath.Join(dir, config.FileName), config.Overrides{})
	if cfg == nil {
		t.Fatalf("config: %v", ds)
	}
	reg := directive.NewRegistry(append(directive.CoreSpecs(), nats.Directives()...)...)
	prog, ds := loader.Load(cfg, reg)
	if prog != nil {
		ds = prog.Diagnostics()
	}
	return prog, ds
}

func hasDiag(ds diag.List, code diag.Code, substr string) bool {
	return slices.ContainsFunc(ds, func(d diag.Diagnostic) bool { return d.Code == code && strings.Contains(d.String(), substr) })
}

const twoServices = `
-- go.mod --
module example.com/shop

go 1.26
-- asyncapi-gen.yaml --
version: 1
services:
  - name: users
    packages: ["./services/users/..."]
    exclude: ["./services/users/internal/..."]
  - name: billing
    packages: ["./services/billing"]
-- contracts/events/events.go --
// Package events has contracts.
package events

// UserCreated is an event.
//
//asyncapi:title User created
type UserCreated struct {
	// ID is the id.
	//asyncapi:format uuid
	ID string
}
-- services/users/b.go --
package users

import (
	"fmt"

	"example.com/shop/contracts/events"
)

// B is second by file name.
//
//asyncapi:operation send users.b
//asyncapi:message events.UserCreated
func B(e events.UserCreated) { fmt.Println(e) }
-- services/users/a.go --
package users

// A is first.
//
//asyncapi:operation send users.a
//asyncapi:message UserA
func A() {}

// UserA is local.
type UserA struct{}
-- services/users/sub/sub.go --
package sub

//asyncapi:operation send users.sub
//asyncapi:message T
func S() {}

type T struct{}
-- services/users/internal/x/x.go --
package x

//asyncapi:operation send excluded
//asyncapi:mesage T
func X() {}
-- services/billing/billing.go --
package billing

//asyncapi:operation receive users.b
//asyncapi:message T
func H() {}

type T struct{}
`

func TestLoad_Services(t *testing.T) {
	prog, ds := setup(t, twoServices)
	if prog == nil || len(ds) != 0 {
		t.Fatalf("diagnostics: %v", ds)
	}
	users := prog.Service("users")
	var paths []string
	for _, p := range users.Packages {
		paths = append(paths, p.PkgPath)
	}
	// exclude removes packages.
	if want := []string{"example.com/shop/services/users", "example.com/shop/services/users/sub"}; !slices.Equal(paths, want) {
		t.Errorf("users packages = %v, want %v", paths, want)
	}
	// Groups sorted by file, then position: a.go, b.go, sub/sub.go.
	var names []string
	for _, g := range users.Groups {
		names = append(names, g.Group.Decl.Name())
	}
	if want := []string{"A", "B", "S"}; !slices.Equal(names, want) {
		t.Errorf("users groups = %v, want %v", names, want)
	}
	if billing := prog.Service("billing"); len(billing.Groups) != 1 {
		t.Errorf("billing groups = %d", len(billing.Groups))
	}
}

func TestLoad_DependencyDirectivesAndDocs(t *testing.T) {
	prog, _ := setup(t, twoServices)
	events, err := prog.Package("example.com/shop/contracts/events")
	if err != nil {
		t.Fatal(err)
	}
	obj := events.Types.Scope().Lookup("UserCreated")
	g := prog.GroupFor(obj)
	if g == nil || !g.Has(directive.Title) || g.Doc != "UserCreated is an event." {
		t.Fatalf("group for UserCreated = %+v", g)
	}
	if p := prog.Pos(obj.Pos()); p.File != "contracts/events/events.go" || p.Line != 7 {
		t.Errorf("pos = %+v", p)
	}
}

func TestLoad_Errors(t *testing.T) {
	tests := []struct {
		name    string
		archive string
		code    diag.Code
		substr  string
	}{
		{"AG1007 no packages", `
-- go.mod --
module example.com/x

go 1.26
-- asyncapi-gen.yaml --
version: 1
services:
  - name: users
    packages: ["./nope/..."]
-- a/a.go --
package a
`, diag.PatternNoPackages, `pattern "./nope/..." matched no packages`},
		{"AG1007 missing directory", `
-- go.mod --
module example.com/x

go 1.26
-- asyncapi-gen.yaml --
version: 1
services:
  - name: users
    packages: ["./nope"]
-- a/a.go --
package a
`, diag.PatternNoPackages, `"./nope"`},
		{"AG1008 shared operations", `
-- go.mod --
module example.com/x

go 1.26
-- asyncapi-gen.yaml --
version: 1
services:
  - name: users
    packages: ["./..."]
  - name: billing
    packages: ["./a"]
-- a/a.go --
package a

//asyncapi:operation send x
//asyncapi:message T
func F() {}

type T struct{}
`, diag.PackageMultipleServices, `package example.com/x/a has operation annotations and is matched by services "users", "billing"`},
		{"AG1012 type error", `
-- go.mod --
module example.com/x

go 1.26
-- asyncapi-gen.yaml --
version: 1
services:
  - name: users
    packages: ["./a"]
-- a/a.go --
package a

type T struct {
	X Undefined
}
`, diag.PackagesLoadFailed, "a/a.go:4:4: error AG1012: package example.com/x/a: undefined: Undefined"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prog, ds := setup(t, tt.archive)
			if prog != nil {
				t.Error("program returned despite errors")
			}
			if !hasDiag(ds, tt.code, tt.substr) {
				t.Errorf("want %s %q, got:\n%v", tt.code, tt.substr, ds)
			}
		})
	}
}

func TestLoad_SharedTypeOnlyPackageIsFine_CFG11(t *testing.T) {
	prog, ds := setup(t, `
-- go.mod --
module example.com/x

go 1.26
-- asyncapi-gen.yaml --
version: 1
services:
  - name: users
    packages: ["./..."]
  - name: billing
    packages: ["./shared", "./billing"]
-- shared/shared.go --
package shared

//asyncapi:title Shared
type T struct{}
-- billing/b.go --
package billing

//asyncapi:operation send x
//asyncapi:message T
func F() {}

type T struct{}
-- users/u.go --
package users
`)
	// users matches ./billing too → AG1008 for billing, but not for shared.
	if prog != nil || hasDiag(ds, diag.PackageMultipleServices, "shared") || !hasDiag(ds, diag.PackageMultipleServices, "example.com/x/billing") {
		t.Errorf("got %v", ds)
	}
}

func TestLoad_BuildTags(t *testing.T) {
	archive := `
-- go.mod --
module example.com/x

go 1.26
-- asyncapi-gen.yaml --
version: 1
load:
  tags: [integration]
services:
  - name: users
    packages: ["./a"]
-- a/a.go --
package a
-- a/tagged.go --
//go:build integration

package a

//asyncapi:operation send x
//asyncapi:message T
func F() {}

type T struct{}
`
	prog, ds := setup(t, archive)
	if prog == nil || len(ds) != 0 || len(prog.Service("users").Groups) != 1 {
		t.Fatalf("with tag: %v", ds)
	}
	prog, _ = setup(t, strings.Replace(archive, "load:\n  tags: [integration]\n", "", 1))
	if len(prog.Service("users").Groups) != 0 {
		t.Error("tagged file loaded without the tag")
	}
}

func TestLoad_BodyStrippingHasNoFalseErrors(t *testing.T) {
	prog, ds := setup(t, `
-- go.mod --
module example.com/x

go 1.26
-- asyncapi-gen.yaml --
version: 1
services:
  - name: users
    packages: ["./a"]
-- a/a.go --
package a

import (
	"fmt"
	str "strings"
)

func F() { fmt.Println(str.ToUpper("x")) }

func G[T any](v T) T { return v }

//asyncapi:operation send x
//asyncapi:message T
func H() {
	//asyncapi:summary inside body
}

type T struct{}
`)
	if prog == nil {
		t.Fatalf("got %v", ds)
	}
	// Misplaced-directive checks still apply to comments inside (stripped) bodies.
	if len(ds) != 1 || ds[0].Code != diag.DirectiveUnattached || ds[0].Pos.Line != 15 {
		t.Errorf("got %v", ds)
	}
}

func TestLoad_ExcludedPackageDirectivesNotScanned(t *testing.T) {
	_, ds := setup(t, twoServices)
	if hasDiag(ds, diag.DirectiveUnknown, "mesage") {
		t.Error("excluded package was scanned")
	}
}
