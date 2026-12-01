package build

import (
	"slices"
	"strings"
	"testing"

	"github.com/lewlazarus/asyncapi-gen/internal/diag"
	"github.com/lewlazarus/asyncapi-gen/internal/directive"
)

func params(names ...string) []directive.Directive {
	var out []directive.Directive
	for _, n := range names {
		out = append(out, directive.Directive{Name: directive.Param, Value: directive.ParamArgs{Name: n}})
	}
	return out
}

func TestPrintfAddress_AN65(t *testing.T) {
	tests := []struct {
		value    string
		params   []string
		want     string
		consumed int
		code     diag.Code
	}{
		{"orders.%s.status", []string{"orderId"}, "orders.{orderId}.status", 1, ""},
		{"a.%d.%v", []string{"x", "y"}, "a.{x}.{y}", 2, ""},
		{"a.%s.%s", []string{"x"}, "a.{x}.{p2}", 1, diag.AddressVerbUnnamed},
		{"a.%s", nil, "a.{p1}", 0, diag.AddressVerbUnnamed},
		{"a.%%.b", nil, "a.%.b", 0, ""},
		{"plain.subject", []string{"x"}, "plain.subject", 0, ""},
		{"a.%x", nil, "", 0, diag.AddressVerbInvalid},
		{"a.%05d", nil, "", 0, diag.AddressVerbInvalid},
		{"a.%[1]s", nil, "", 0, diag.AddressVerbInvalid},
		{"a.x%s", []string{"x"}, "", 0, diag.AddressVerbInvalid},
		{"a.%", nil, "", 0, diag.AddressVerbInvalid},
		{"a.{id}.%s", []string{"x"}, "", 0, diag.AddressVerbsMixed},
	}
	for _, tt := range tests {
		got, consumed, ds, ok := printfAddress(tt.value, params(tt.params...), diag.Pos{}, "asyncapi")
		if tt.want != "" && (got != tt.want || consumed != tt.consumed) {
			t.Errorf("%q: got %q/%d, want %q/%d", tt.value, got, consumed, tt.want, tt.consumed)
		}
		if ok != (tt.code == "" || tt.code == diag.AddressVerbUnnamed) {
			t.Errorf("%q: ok = %v", tt.value, ok)
		}
		if tt.code == "" && len(ds) != 0 || tt.code != "" && (len(ds) != 1 || ds[0].Code != tt.code) {
			t.Errorf("%q: diagnostics %v, want %s", tt.value, ds, tt.code)
		}
	}
}

func TestChannelID_OUT11(t *testing.T) {
	for in, want := range map[string]string{
		"users.created":           "users.created",
		"orders.{orderId}.status": "orders.orderId.status",
		"orders.*.created":        "orders.any.created",
		"orders.>":                "orders.all",
		"$JS.API.x":               "_JS.API.x",
		"a:b":                     "a_b",
	} {
		if got := channelID(in); got != want {
			t.Errorf("channelID(%q) = %q, want %q", in, got, want)
		}
	}
	if got := addressParams("a.{x}.b.{y-z}"); !slices.Equal(got, []string{"x", "y-z"}) {
		t.Errorf("addressParams = %v", got)
	}
}

func TestPrintfHint(t *testing.T) {
	_, _, ds, _ := printfAddress("a.%s", nil, diag.Pos{}, "acme")
	if !strings.Contains(ds[0].Hint, "//acme:param") {
		t.Errorf("hint = %q", ds[0].Hint)
	}
}
