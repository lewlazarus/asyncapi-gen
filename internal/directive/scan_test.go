package directive_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lewlazarus/asyncapi-gen/internal/binding/nats"
	"github.com/lewlazarus/asyncapi-gen/internal/diag"
	"github.com/lewlazarus/asyncapi-gen/internal/directive"
)

func scan(t *testing.T, filename, src, prefix string) (*directive.File, diag.List, *ast.File) {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filename, src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	reg := directive.NewRegistry(append(directive.CoreSpecs(), nats.Directives()...)...)
	res, ds := directive.ScanFile(fset, f, directive.Options{Prefix: prefix, Registry: reg})
	return res, ds, f
}

const header = "package p\n\n"

// codes renders diagnostics as "line:CODE" for compact assertions.
func codes(ds diag.List) []string {
	ds.Sort()
	var out []string
	for _, d := range ds {
		out = append(out, fmt.Sprintf("%d:%s", d.Pos.Line, d.Code))
	}
	return out
}

func TestScan_Diagnostics(t *testing.T) {
	tests := []struct {
		name string
		src  string // after header; the leading newline is line 3, so code starts on line 4
		want []string
	}{
		{"valid operation", `
// F does it.
//
//asyncapi:operation send a.b
//asyncapi:message T
func F() {}
`, nil},
		{"spaced", `
// asyncapi:operation send a.b
func F() {}
`, []string{"4:AG2001"}},
		{"block comment", `
/* asyncapi:operation send a.b */
func F() {}
`, []string{"4:AG2010"}},
		{"unknown", `
//asyncapi:operation send a.b
//asyncapi:mesage T
func F() {}
`, []string{"4:AG3001", "5:AG2002"}},
		{"invalid name", `
//asyncapi:Operation send a.b
func F() {}
`, []string{"4:AG2002"}},
		{"empty name", `
//asyncapi:
func F() {}
`, []string{"4:AG2002"}},
		{"wrong context on func", `
//asyncapi:operation send a.b
//asyncapi:message T
//asyncapi:required
func F() {}
`, []string{"6:AG2004"}},
		{"operation on type", `
//asyncapi:operation send a.b
type T struct{}
`, []string{"4:AG2004"}},
		{"message directive on field", `
type T struct {
	//asyncapi:title X
	A string
}
`, []string{"5:AG2004"}},
		{"floating comment", `
//asyncapi:operation send a.b

func F() {
	//asyncapi:message T
}
`, []string{"4:AG2003", "7:AG2003"}},
		{"grouped var decl doc", `
//asyncapi:operation send a.b
var (
	A = 1
	B = 2
)
`, []string{"4:AG2003"}},
		{"before operation", `
//asyncapi:message T
//asyncapi:operation send a.b
//asyncapi:message T
func F() {}
`, []string{"4:AG2005"}},
		{"no message", `
//asyncapi:operation send a.b
func F() {}
`, []string{"4:AG3001"}},
		{"id required with several blocks", `
//asyncapi:operation receive a
//asyncapi:message A
//asyncapi:operation receive b
//asyncapi:id onB
//asyncapi:message B
func Start() {}
`, []string{"4:AG3003"}},
		{"AG2007 repeated once-only per block", `
//asyncapi:operation send a
//asyncapi:message A
//asyncapi:summary one
//asyncapi:summary two
func F() {}
`, []string{"7:AG2007"}},
		{"AG2007 not across blocks", `
//asyncapi:operation send a
//asyncapi:id a
//asyncapi:message A
//asyncapi:summary one
//asyncapi:operation send b
//asyncapi:id b
//asyncapi:message B
//asyncapi:summary two
func F() {}
`, nil},
		{"AG2007 type context", `
//asyncapi:title A
//asyncapi:title B
type T struct{}
`, []string{"5:AG2007"}},
		{"required and optional", `
type T struct {
	//asyncapi:required
	//asyncapi:optional
	A string
}
`, []string{"5:AG2006"}},
		{"repeatable directives", `
//asyncapi:example {"a":1}
//asyncapi:example {"a":2}
type T struct {
	//asyncapi:example 1
	//asyncapi:example 2
	A int
}
`, nil},
		{"bad args reported", `
//asyncapi:operation publish a
//asyncapi:message T
func F() {}
`, []string{"4:AG2006"}},
		{"bad JSON", `
//asyncapi:example {oops}
type T struct{}
`, []string{"4:AG2008"}},
		{"nats directives", `
//asyncapi:operation receive a
//asyncapi:message T
//asyncapi:nats.queue workers
//asyncapi:nats.stream ORDERS
func F() {}
`, nil},
		{"nats.queue too long", `
//asyncapi:operation receive a
//asyncapi:message T
//asyncapi:nats.queue ` + strings.Repeat("q", 256) + `
func F() {}
`, []string{"6:AG2006"}},
		{"other prefixes ignored", `
//go:generate echo
//nolint:all
//acme:operation send a
func F() {}
`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, ds, _ := scan(t, "x.go", header+tt.src, "asyncapi")
			if got := codes(ds); !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v\n%v", got, tt.want, ds)
			}
		})
	}
}

func TestScan_TestFilesIgnored_AN08(t *testing.T) {
	res, ds, _ := scan(t, "x_test.go", header+"//asyncapi:bogus\nfunc F() {}\n", "asyncapi")
	if len(ds) != 0 || len(res.Groups) != 0 {
		t.Errorf("got %v, %v", ds, res.Groups)
	}
}

func TestScan_CustomPrefix_AN02(t *testing.T) {
	src := header + `
//acme:operation send a
//acme:message T
//asyncapi:mesage ignored
func F() {}
`
	res, ds, _ := scan(t, "x.go", src, "acme")
	if len(ds) != 0 {
		t.Fatalf("unexpected %v", ds)
	}
	if len(res.Groups) != 1 || len(res.Groups[0].Blocks) != 1 {
		t.Fatalf("groups = %+v", res.Groups)
	}
	_, ds, _ = scan(t, "x.go", header+"// acme:operation send a\nfunc F() {}\n", "acme")
	if len(ds) != 1 || ds[0].Code != diag.DirectiveSpaced || !strings.Contains(ds[0].Hint, "//acme:operation") {
		t.Errorf("got %v", ds)
	}
}

func TestScan_Structure(t *testing.T) {
	src := header + `import "context"

// Publisher publishes.
type Publisher struct{}

// PublishUserCreated notifies other services.
//
// Second paragraph.
//
//asyncapi:operation send users.created
//asyncapi:message events.UserCreated
//asyncapi:tags users, events
//asyncapi:param id   The id
func (p *Publisher) PublishUserCreated(ctx context.Context) error { return nil }

// Start registers subscriptions.
//
//asyncapi:operation receive orders.created
//asyncapi:id onOrderCreated
//asyncapi:message OrderCreated
//asyncapi:operation receive orders.cancelled
//asyncapi:id onOrderCancelled
//asyncapi:message OrderCancelled
//asyncapi:reply Ack
func (s Server[T]) Start() {}

// Subscriber is an interface.
type Subscriber interface {
	// Handle handles.
	//
	//asyncapi:operation receive x
	//asyncapi:message X
	Handle()
}

// SubjectHandler is a handler var.
//
//asyncapi:operation receive @subjects.Y
//asyncapi:message Y
var SubjectHandler = func() {}

// UserCreated is an event.
//
//asyncapi:name UserCreatedV1
//asyncapi:example {"user_id":"u1"}
type UserCreated struct {
	// UserID is the id.
	//asyncapi:format uuid
	UserID string ` + "`json:\"user_id\"`" + `
	Email string ` + "`json:\"email\"`" + ` // Email address.
	//asyncapi:ignore
	Internal, Other string
	Items []struct {
		//asyncapi:minimum 1
		Qty int
	}
	*Embedded //asyncapi:required
}

type Plan string
`
	res, ds, f := scan(t, "x.go", src, "asyncapi")
	if len(ds) != 0 {
		t.Fatalf("unexpected diagnostics: %v", ds)
	}
	if len(res.Groups) != 9 {
		for _, g := range res.Groups {
			t.Logf("%s %s", g.Decl.Kind, g.Decl.Name())
		}
		t.Fatalf("got %d groups, want 9", len(res.Groups))
	}

	pub := res.Groups[0]
	if pub.Context != directive.OperationContext || pub.Decl.Kind != directive.MethodDecl || pub.Decl.Name() != "PublishUserCreated" ||
		pub.Decl.Recv != "Publisher" || !pub.Decl.RecvPtr {
		t.Errorf("pub decl = %+v", pub.Decl)
	}
	// directives removed, paragraphs kept.
	if pub.Doc != "PublishUserCreated notifies other services.\n\nSecond paragraph." {
		t.Errorf("pub doc = %q", pub.Doc)
	}
	b := pub.Blocks[0]
	if b.Args.Action != "send" || b.Args.Address != "users.created" || len(b.Directives) != 3 {
		t.Errorf("pub block = %+v", b)
	}
	if tags, _ := b.First(directive.Tags); !slices.Equal(tags.Value.([]string), []string{"users", "events"}) {
		t.Errorf("tags = %v", tags.Value)
	}
	if p, _ := b.First(directive.Param); p.Value.(directive.ParamArgs) != (directive.ParamArgs{Name: "id", Description: "The id"}) {
		t.Errorf("param = %+v", p.Value)
	}
	if b.Operation.Pos.Line != 12 || b.Operation.Pos.Column != 1 || b.Operation.Pos.File != "x.go" {
		t.Errorf("operation pos = %+v", b.Operation.Pos)
	}

	start := res.Groups[1]
	if start.Decl.Recv != "Server" || start.Decl.RecvPtr || len(start.Blocks) != 2 {
		t.Errorf("start = %+v", start)
	}
	if id, _ := start.Blocks[1].First(directive.ID); id.Value != "onOrderCancelled" || len(start.Blocks[1].All(directive.Reply)) != 1 {
		t.Errorf("start block 2 = %+v", start.Blocks[1])
	}

	iface := res.Groups[2]
	if iface.Decl.Kind != directive.InterfaceMethodDecl || iface.Decl.Owner != "Subscriber" || iface.Decl.Name() != "Handle" || iface.Doc != "Handle handles." {
		t.Errorf("iface = %+v doc %q", iface.Decl, iface.Doc)
	}

	v := res.Groups[3]
	if v.Decl.Kind != directive.VarDecl || v.Blocks[0].Args.Ref == nil || v.Blocks[0].Args.Ref.String() != "subjects.Y" {
		t.Errorf("var = %+v", v)
	}

	typ := res.Groups[4]
	if typ.Context != directive.TypeContext || typ.Decl.Name() != "UserCreated" || typ.Doc != "UserCreated is an event." || !typ.Has(directive.Name) {
		t.Errorf("type = %+v", typ)
	}

	userID := res.Groups[5]
	if userID.Context != directive.FieldContext || userID.Decl.Owner != "UserCreated" || userID.Doc != "UserID is the id." {
		t.Errorf("UserID field = %+v doc %q", userID.Decl, userID.Doc)
	}
	ignored := res.Groups[6]
	if len(ignored.Decl.Idents) != 2 || !ignored.Has(directive.Ignore) {
		t.Errorf("Internal,Other field = %+v", ignored)
	}
	nested := res.Groups[7]
	if nested.Decl.Name() != "Qty" || nested.Decl.Owner != "" {
		t.Errorf("nested = %+v", nested.Decl)
	}
	embedded := res.Groups[8]
	if embedded.Decl.Name() != "Embedded" || !embedded.Has(directive.Required) {
		t.Errorf("embedded = %+v", embedded)
	}

	// Lookup by identifier position, as go/types objects report it.
	var emailIdent, otherIdent *ast.Ident
	ast.Inspect(f, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			switch id.Name {
			case "Email":
				emailIdent = id
			case "Other":
				otherIdent = id
			}
		}
		return true
	})
	if res.Lookup(otherIdent.Pos()) != ignored {
		t.Error("Lookup(Other) did not return the field group")
	}
	if res.Lookup(emailIdent.Pos()) != nil {
		t.Error("Email has no directives; Lookup must return nil")
	}
	// line comment is the doc of a field without doc comment.
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.TYPE {
			continue
		}
		ts := gd.Specs[0].(*ast.TypeSpec)
		if ts.Name.Name != "UserCreated" {
			continue
		}
		email := ts.Type.(*ast.StructType).Fields.List[1]
		if got := directive.DocText(email.Doc); got != "" {
			t.Errorf("email doc = %q", got)
		}
		if got := directive.DocText(email.Comment); got != "Email address." {
			t.Errorf("email line comment = %q", got)
		}
	}
}

func TestScan_SingleTypeDeclDoc(t *testing.T) {
	// The doc of a parenthesized type group belongs to the group, the spec doc
	// to the spec.
	src := header + `
type (
	// A is a.
	//asyncapi:title A
	A struct{}
)
`
	res, ds, _ := scan(t, "x.go", src, "asyncapi")
	if len(ds) != 0 || len(res.Groups) != 1 || res.Groups[0].Decl.Name() != "A" {
		t.Fatalf("got %v %v", ds, res.Groups)
	}
}

func TestScan_PackageDocUnattached_AN11(t *testing.T) {
	_, ds, _ := scan(t, "x.go", "//asyncapi:title X\npackage p\n", "asyncapi")
	if got := codes(ds); !slices.Equal(got, []string{"1:AG2003"}) {
		t.Errorf("got %v", got)
	}
}

// Every golden input must scan without diagnostics.
func TestScan_GoldenInputs(t *testing.T) {
	var files []string
	for _, pattern := range []string{"*.go", "*/*.go", "*/*/*.go"} {
		m, err := filepath.Glob("../../testdata/golden/*/input/" + pattern)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, m...)
	}
	if len(files) < 5 {
		t.Fatalf("found only %d golden Go files", len(files))
	}
	groups := 0
	for _, path := range files {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		res, ds, _ := scan(t, path, string(src), "asyncapi")
		if len(ds) != 0 {
			t.Errorf("%s: %v", path, ds)
		}
		groups += len(res.Groups)
	}
	if groups == 0 {
		t.Error("no directive groups found in golden inputs")
	}
}
