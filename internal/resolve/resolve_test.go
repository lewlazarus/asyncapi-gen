package resolve_test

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
	"github.com/lewlazarus/asyncapi-gen/internal/resolve"
)

// resolveAll loads the archive and resolves the operations of all services.
func resolveAll(t *testing.T, archive string) ([]resolve.Operation, diag.List) {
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
	cfg, ds := config.Load(filepath.Join(dir, "app", config.FileName), config.Overrides{})
	if cfg == nil {
		t.Fatalf("config: %v", ds)
	}
	prog, ds := loader.Load(cfg, directive.NewRegistry(append(directive.CoreSpecs(), nats.Directives()...)...))
	if prog == nil {
		t.Fatalf("load: %v", ds)
	}
	r := resolve.New(prog)
	var ops []resolve.Operation
	var all diag.List
	for _, s := range prog.Services {
		o, d := r.Operations(s)
		ops = append(ops, o...)
		all.Add(d...)
	}
	all = append(prog.Diagnostics(), all...)
	return ops, all
}

// The app module depends on a separate contracts module via replace, so
// references cross module boundaries (M2 "done when").
const base = `
-- contracts/go.mod --
module example.com/contracts

go 1.26
-- contracts/events/events.go --
// Package events holds shared events.
package events

// UserCreated is an event.
type UserCreated struct{ ID string }

// Envelope is generic.
type Envelope[T any] struct{ Data T }

// NotImported is only reachable by import path.
type NotImported struct{}

// Publish is a func.
func Publish() {}
-- contracts/subjects/subjects.go --
package subjects

import "os"

type Subject string

const prefix = "users"

const (
	UserCreated         = prefix + ".created"
	Typed       Subject = "users.typed"
	Port                = 4222
	Template            = "orders.%s.status"
)

var (
	FromConst  = prefix + ".var"
	FromEnv    = os.Getenv("SUBJECT")
	NoInit     string
	Number     = 1
	A, B       = "a.one", "b.two"
)

func Fn() {}
-- app/go.mod --
module example.com/app

go 1.26

require example.com/contracts v0.0.0

replace example.com/contracts => ../contracts
-- app/asyncapi-gen.yaml --
version: 1
services:
  - name: users
    packages: ["./..."]
`

func appFile(src string) string {
	return base + "-- app/svc/svc.go --\n" + src
}

func TestOperations_Resolved(t *testing.T) {
	ops, ds := resolveAll(t, appFile(`package svc

import (
	ev "example.com/contracts/events"
	"example.com/contracts/subjects"
)

var _ = subjects.Fn

// Local is local.
type Local struct{}

//asyncapi:operation send users.local
//asyncapi:message Local
//asyncapi:reply ev.UserCreated
func A() {}

//asyncapi:operation send @subjects.UserCreated
//asyncapi:message example.com/contracts/events.NotImported
func B() {}

//asyncapi:operation send @subjects.Typed
//asyncapi:message string
func C() {}

//asyncapi:operation send @subjects.FromConst
//asyncapi:message Local
func D() {}

//asyncapi:operation send @subjects.B
//asyncapi:message Local
func E() {}

//asyncapi:operation send @subjects.Template
//asyncapi:message Local
func F() {}

// SubjectLocal is local.
const SubjectLocal = "local.subject"

//asyncapi:operation send @SubjectLocal
//asyncapi:message Local
func G() {}
`))
	if len(ds) != 0 {
		t.Fatalf("diagnostics:\n%v", ds)
	}
	type got struct{ addr, ref, msgs, replies string }
	var gots []got
	for _, op := range ops {
		g := got{addr: op.Address}
		if op.AddressRef != nil {
			g.ref = op.AddressRef.Symbol
		}
		for _, m := range op.Messages {
			pkg := "universe"
			if m.Pkg() != nil {
				pkg = m.Pkg().Path()
			}
			g.msgs += pkg + "." + m.Name()
		}
		for _, m := range op.Replies {
			g.replies += m.Pkg().Path() + "." + m.Name()
		}
		gots = append(gots, g)
	}
	want := []got{
		{"users.local", "", "example.com/app/svc.Local", "example.com/contracts/events.UserCreated"},                    // unqualified, and package name imported with alias
		{"users.created", "example.com/contracts/subjects.UserCreated", "example.com/contracts/events.NotImported", ""}, // const expr, package loaded on demand
		{"users.typed", "example.com/contracts/subjects.Typed", "universe.string", ""},                                  // typed const, predeclared type
		{"users.var", "example.com/contracts/subjects.FromConst", "example.com/app/svc.Local", ""},
		{"b.two", "example.com/contracts/subjects.B", "example.com/app/svc.Local", ""},                   // multi-name var spec
		{"orders.%s.status", "example.com/contracts/subjects.Template", "example.com/app/svc.Local", ""}, // printf conversion happens later
		{"local.subject", "example.com/app/svc.SubjectLocal", "example.com/app/svc.Local", ""},
	}
	if !slices.Equal(gots, want) {
		t.Errorf("got\n%+v\nwant\n%+v", gots, want)
	}
}

func TestOperations_Errors(t *testing.T) {
	tests := []struct {
		name   string
		dirs   string
		code   diag.Code
		substr string
	}{
		{"AG3004 unknown local", "//asyncapi:operation send x\n//asyncapi:message Nope", diag.TypeRefUnresolved, "svc/svc.go:13:1: error AG3004: cannot resolve Nope: Nope not declared in package example.com/app/svc"},
		{"AG3004 unknown in package", "//asyncapi:operation send x\n//asyncapi:message events.Nope", diag.TypeRefUnresolved, "Nope not declared in package example.com/contracts/events"},
		{"AG3004 package not imported", "//asyncapi:operation send x\n//asyncapi:message other.T", diag.TypeRefUnresolved, `package "other" is not imported in this file`},
		{"AG3004 import path not loadable", "//asyncapi:operation send x\n//asyncapi:message example.com/missing/pkg.T", diag.TypeRefUnresolved, "cannot load package example.com/missing/pkg"},
		{"AG3005 not a type", "//asyncapi:operation send x\n//asyncapi:message events.Publish", diag.TypeRefNotType, "events.Publish is a func, not a type"},
		{"AG3014 generic", "//asyncapi:operation send x\n//asyncapi:message events.Envelope", diag.TypeRefUnsupported, "generic type"},
		{"AG3015 unresolved ref", "//asyncapi:operation send @subjects.Nope\n//asyncapi:message T", diag.AddressRefUnresolved, "Nope not declared"},
		{"AG3015 ref pkg not imported", "//asyncapi:operation send @nope.X\n//asyncapi:message T", diag.AddressRefUnresolved, `package "nope" is not imported`},
		{"AG3016 func", "//asyncapi:operation send @subjects.Fn\n//asyncapi:message T", diag.AddressRefNotValue, "subjects.Fn is a func"},
		{"AG3016 type", "//asyncapi:operation send @subjects.Subject\n//asyncapi:message T", diag.AddressRefNotValue, "is a type"},
		{"AG3017 env var", "//asyncapi:operation send @subjects.FromEnv\n//asyncapi:message T", diag.AddressRefVarNotConst, "no constant string initializer"},
		{"AG3017 no init", "//asyncapi:operation send @subjects.NoInit\n//asyncapi:message T", diag.AddressRefVarNotConst, "subjects.NoInit"},
		{"AG3018 int const", "//asyncapi:operation send @subjects.Port\n//asyncapi:message T", diag.AddressRefNotString, "constant subjects.Port is not a string"},
		{"AG3018 int var", "//asyncapi:operation send @subjects.Number\n//asyncapi:message T", diag.AddressRefNotString, "variable subjects.Number is not a string"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ops, ds := resolveAll(t, appFile(`package svc

import (
	"example.com/contracts/events"
	"example.com/contracts/subjects"
)

var _ events.UserCreated
var _ subjects.Subject
type T struct{}

`+tt.dirs+"\nfunc F() {}\n"))
			if len(ops) != 0 {
				t.Errorf("operation resolved despite error")
			}
			found := false
			for _, d := range ds {
				if d.Code == tt.code && strings.Contains(d.String(), tt.substr) {
					found = true
					if d.Service != "users" {
						t.Errorf("service = %q", d.Service)
					}
				}
			}
			if !found {
				t.Errorf("want %s %q, got:\n%v", tt.code, tt.substr, ds)
			}
		})
	}
}

func TestOperations_NoOperations_AG3013(t *testing.T) {
	_, ds := resolveAll(t, appFile("package svc\n"))
	if len(ds) != 1 || ds[0].Code != diag.ServiceNoOperations || ds[0].Severity != diag.Warning {
		t.Errorf("got %v", ds)
	}
}
