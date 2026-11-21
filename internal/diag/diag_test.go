package diag

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestDefaultSeverity(t *testing.T) {
	if DirectiveSpaced.DefaultSeverity() != Warning || ExampleInvalid.DefaultSeverity() != Error {
		t.Fatal("unexpected default severities")
	}
}

func TestSortAndText(t *testing.T) {
	l := List{
		New(DirectiveUnknown, Pos{File: "b.go", Line: 3, Column: 1}, "unknown directive %q", "asyncapi:mesage").WithHint(`did you mean "asyncapi:message"?`),
		New(MarshalerAny, Pos{File: "a.go", Line: 10, Column: 2}, "marshaler"),
		New(ConfigInvalid, Pos{}, "no file"),
	}
	l.Sort()
	var b bytes.Buffer
	if err := l.WriteText(&b, 0); err != nil {
		t.Fatal(err)
	}
	want := `error AG1002: no file
a.go:10:2: warning AG4003: marshaler
b.go:3:1: error AG2002: unknown directive "asyncapi:mesage"
	hint: did you mean "asyncapi:message"?
3 diagnostics (2 errors, 1 warning)
`
	if b.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", b.String(), want)
	}
}

func TestStrictAndMax(t *testing.T) {
	l := List{New(MarshalerAny, Pos{}, "w1"), New(InterfaceAny, Pos{}, "w2")}
	if l.HasErrors() {
		t.Fatal("warnings reported as errors")
	}
	l.Strict()
	if !l.HasErrors() {
		t.Fatal("Strict did not promote")
	}
	var b bytes.Buffer
	_ = l.WriteText(&b, 1)
	if !strings.Contains(b.String(), "1 more diagnostics not shown") || !strings.Contains(b.String(), "2 diagnostics (2 errors, 0 warnings)") {
		t.Errorf("got %q", b.String())
	}
}

func TestWriteJSON(t *testing.T) {
	l := List{New(DirectiveUnknown, Pos{File: "x.go", Line: 1, Column: 2}, "m").WithService("users")}
	var b bytes.Buffer
	if err := l.WriteJSON(&b, 0); err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got[0]["code"] != "AG2002" || got[0]["severity"] != "error" || got[0]["service"] != "users" || got[0]["line"] != 1.0 {
		t.Errorf("got %v", got)
	}
	b.Reset()
	_ = List{}.WriteJSON(&b, 0)
	if strings.TrimSpace(b.String()) != "[]" {
		t.Errorf("empty = %q", b.String())
	}
}
