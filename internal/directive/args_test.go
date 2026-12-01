package directive

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/lewlazarus/asyncapi-gen/internal/diag"
)

func TestParseQualIdent_AN50(t *testing.T) {
	tests := []struct {
		in      string
		want    QualIdent
		problem string
	}{
		{"UserCreated", QualIdent{Ident: "UserCreated"}, ""},
		{"events.UserCreated", QualIdent{Pkg: "events", Ident: "UserCreated"}, ""},
		{"github.com/acme/contracts/events.UserCreated", QualIdent{ImportPath: "github.com/acme/contracts/events", Ident: "UserCreated"}, ""},
		{"example.com/x.v2/pkg.T", QualIdent{ImportPath: "example.com/x.v2/pkg", Ident: "T"}, ""},
		{"lower", QualIdent{Ident: "lower"}, ""}, // unexported is fine
		{"", QualIdent{}, "empty"},
		{"*T", QualIdent{}, "pointers"},
		{"[]T", QualIdent{}, "composite"},
		{"map[string]T", QualIdent{}, "composite"},
		{"a.b.C", QualIdent{}, "too many dots"},
		{"pkg.", QualIdent{}, "not a Go identifier"},
		{"1abc", QualIdent{}, "not a Go identifier"},
		{"github.com/acme/events", QualIdent{}, "followed by .Name"},
		{"github.com/acme/events.", QualIdent{}, "not a Go identifier"},
	}
	for _, tt := range tests {
		got, problem := parseQualIdent(tt.in)
		if tt.problem == "" {
			if problem != "" || got != tt.want {
				t.Errorf("parseQualIdent(%q) = %+v, %q; want %+v", tt.in, got, problem, tt.want)
			}
		} else if !strings.Contains(problem, tt.problem) {
			t.Errorf("parseQualIdent(%q) problem = %q, want containing %q", tt.in, problem, tt.problem)
		}
	}
}

func TestParseArgs(t *testing.T) {
	reg := NewRegistry(CoreSpecs()...)
	spec := func(name string) Spec {
		s, ok := reg.Lookup(name)
		if !ok {
			t.Fatalf("no spec %q", name)
		}
		return s
	}
	ok := []struct {
		name, args string
		want       any
	}{
		{Operation, "send users.created", OperationArgs{Action: "send", Address: "users.created"}},
		{Operation, "receive orders.*.created", OperationArgs{Action: "receive", Address: "orders.*.created"}},
		{Operation, "send @subjects.UserCreated", OperationArgs{Action: "send", Ref: &QualIdent{Pkg: "subjects", Ident: "UserCreated"}}},
		{Operation, "send @Subject", OperationArgs{Action: "send", Ref: &QualIdent{Ident: "Subject"}}},
		{ID, "publishUserCreated", "publishUserCreated"},
		{ID, "users.publish-v2_x", "users.publish-v2_x"},
		{Message, "events.UserCreated", QualIdent{Pkg: "events", Ident: "UserCreated"}},
		{Summary, "Publish a user-created event", "Publish a user-created event"},
		{Tags, "users, events ,  audit", []string{"users", "events", "audit"}},
		{Param, "orderId Order identifier", ParamArgs{Name: "orderId", Description: "Order identifier"}},
		{Param, "orderId", ParamArgs{Name: "orderId"}},
		{Param, "order_id\twith tab", ParamArgs{Name: "order_id", Description: "with tab"}},
		{ContentType, "application/json; charset=utf-8", "application/json; charset=utf-8"},
		{Example, `{ "b": 1, "a": [1, 2] }`, json.RawMessage(`{"b":1,"a":[1,2]}`)}, // order kept
		{Example, `"text"`, json.RawMessage(`"text"`)},
		{Required, "", nil},
		{Type, "integer", "integer"},
		{Format, "email", "email"},
		{Pattern, `^[a-z]+ [0-9]$`, `^[a-z]+ [0-9]$`},
		{Enum, `["a", 1]`, EnumArgs{JSON: true, Values: []json.RawMessage{json.RawMessage(`"a"`), json.RawMessage(`1`)}}},
		{Enum, "free, pro", EnumArgs{Items: []string{"free", "pro"}}},
		{Default, `{"x": null}`, json.RawMessage(`{"x":null}`)},
		{Minimum, "-1.5e3", json.Number("-1.5e3")},
		{MaxLength, "255", 255},
	}
	for _, tt := range ok {
		got, d := parseArgs(spec(tt.name), tt.args, diag.Pos{})
		if d != nil {
			t.Errorf("%s %q: unexpected %v", tt.name, tt.args, d)
			continue
		}
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s %q = %#v, want %#v", tt.name, tt.args, got, tt.want)
		}
	}

	bad := []struct {
		name, args string
		code       diag.Code
		msg        string
	}{
		{Operation, "send", diag.DirectiveArgs, "expects <action> <address>"},
		{Operation, "publish users.created", diag.DirectiveArgs, `invalid action "publish"`},
		{Operation, "send users.created extra", diag.DirectiveArgs, "expects <action> <address>"},
		{Operation, "send @a.b.C", diag.TypeRefSyntax, "invalid address reference"},
		{Operation, "send @", diag.TypeRefSyntax, "empty"},
		{ID, "", diag.DirectiveArgs, "missing argument"},
		{ID, "a b", diag.DirectiveArgs, "expects one argument"},
		{ID, "bad/id", diag.DirectiveArgs, "must match"},
		{Message, "", diag.DirectiveArgs, "missing type reference"},
		{Message, "*events.UserCreated", diag.TypeRefSyntax, "pointers"},
		{Message, "[]UserCreated", diag.TypeRefSyntax, "composite"},
		{Message, "Envelope[UserCreated]", diag.TypeRefUnsupported, "generic"},
		{Message, "A B", diag.DirectiveArgs, "one type reference"},
		{Summary, "", diag.DirectiveArgs, "missing argument"},
		{Tags, "a,,b", diag.DirectiveArgs, "empty item"},
		{Param, "", diag.DirectiveArgs, "missing parameter name"},
		{Param, "order.id desc", diag.DirectiveArgs, "invalid parameter name"},
		{ContentType, "json", diag.DirectiveArgs, "media type"},
		{Example, `{"a":}`, diag.DirectiveJSON, "invalid JSON"},
		{Example, ``, diag.DirectiveJSON, "missing value"},
		{Example, `1 2`, diag.DirectiveJSON, "invalid JSON"},
		{Required, "yes", diag.DirectiveArgs, "takes no arguments"},
		{Type, "float", diag.DirectiveArgs, `invalid type "float"`},
		{Enum, "", diag.DirectiveArgs, "missing values"},
		{Enum, "[]", diag.DirectiveArgs, "at least one value"},
		{Enum, "[1,", diag.DirectiveJSON, "invalid JSON array"},
		{Minimum, "abc", diag.DirectiveArgs, "expects a number"},
		{Minimum, `"1"`, diag.DirectiveArgs, "expects a number"},
		{MinLength, "-1", diag.DirectiveArgs, "non-negative integer"},
		{MinLength, "1.5", diag.DirectiveArgs, "non-negative integer"},
	}
	for _, tt := range bad {
		_, d := parseArgs(spec(tt.name), tt.args, diag.Pos{})
		if d == nil {
			t.Errorf("%s %q: no diagnostic", tt.name, tt.args)
			continue
		}
		if d.Code != tt.code || !strings.Contains(d.Message, tt.msg) {
			t.Errorf("%s %q: got %s %q, want %s containing %q", tt.name, tt.args, d.Code, d.Message, tt.code, tt.msg)
		}
	}
}

func TestDefaultOperationID_AN25(t *testing.T) {
	for in, want := range map[string]string{
		"OnUserCreated":      "onUserCreated",
		"HTTPHandler":        "httpHandler",
		"ID":                 "id",
		"GetURL":             "getURL",
		"publish":            "publish",
		"A":                  "a",
		"URLs":               "urLs",
		"PublishUserCreated": "publishUserCreated",
		"":                   "",
	} {
		if got := DefaultOperationID(in); got != want {
			t.Errorf("DefaultOperationID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSuggest_AN07(t *testing.T) {
	reg := NewRegistry(CoreSpecs()...)
	for in, want := range map[string]string{"mesage": "message", "operaton": "operation", "contenttype": "contentType", "zzzzzz": ""} {
		if got := reg.Suggest(in); got != want {
			t.Errorf("Suggest(%q) = %q, want %q", in, got, want)
		}
	}
}
