package nats

import (
	"testing"

	"github.com/lewlazarus/asyncapi-gen/internal/diag"
	"github.com/lewlazarus/asyncapi-gen/internal/directive"
)

func TestValidateAddress(t *testing.T) {
	tests := []struct {
		action, addr string
		code         diag.Code
	}{
		{"send", "users.created", ""},
		{"send", "$JS.API.STREAM.INFO", ""},
		{"send", "orders.{orderId}.status", ""},
		{"receive", "orders.*.created", ""},
		{"receive", "orders.>", ""},
		{"send", "orders.*", diag.AddressWildcardSend},
		{"send", "orders.>", diag.AddressWildcardSend},
		{"send", "", diag.AddressInvalid},
		{"send", "a..b", diag.AddressInvalid},
		{"send", ".a", diag.AddressInvalid},
		{"send", "a.", diag.AddressInvalid},
		{"send", "a b", diag.AddressInvalid},
		{"receive", "a.>.b", diag.AddressInvalid},
		{"receive", "a.b*", diag.AddressInvalid},
		{"send", "a.x{id}", diag.AddressInvalid},
		{"send", "a.{id.x}", diag.AddressInvalid},
		{"send", "a.{}", diag.AddressInvalid},
		{"send", "a.{order id}", diag.AddressInvalid}, // whitespace
	}
	for _, tt := range tests {
		ds := Binding{}.ValidateAddress(tt.action, tt.addr, diag.Pos{})
		switch {
		case tt.code == "" && len(ds) != 0:
			t.Errorf("%s %q: unexpected %v", tt.action, tt.addr, ds)
		case tt.code != "" && (len(ds) != 1 || ds[0].Code != tt.code):
			t.Errorf("%s %q: got %v, want %s", tt.action, tt.addr, ds, tt.code)
		}
	}
}

func TestDirectives(t *testing.T) {
	if len(Directives()) != 2 || (Binding{}).Protocol() != "nats" {
		t.Fatal("unexpected NATS binding setup")
	}
	if got := (Binding{}).ReplyChannelDescription("a.b"); got != "Dynamic NATS reply subject (inbox) for requests sent to a.b." {
		t.Errorf("got %q", got)
	}
	_ = directive.ActionSend
}
