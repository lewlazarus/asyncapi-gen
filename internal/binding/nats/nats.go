package nats

import (
	"regexp"
	"strings"

	"github.com/lewlazarus/asyncapi-gen/internal/diag"
	"github.com/lewlazarus/asyncapi-gen/internal/directive"
	"github.com/lewlazarus/asyncapi-gen/internal/model"
)

// Protocol is the AsyncAPI protocol name of NATS servers.
const Protocol = "nats"

// BindingVersion is the NATS operation binding version.
const BindingVersion = "0.1.0"

// Binding implements binding.Binding for NATS.
type Binding struct{}

// Protocol implements binding.Binding.
func (Binding) Protocol() string { return Protocol }

// Directives implements binding.Binding.
func (Binding) Directives() []directive.Spec { return Directives() }

var paramTokenRe = regexp.MustCompile(`^\{[A-Za-z0-9_-]+\}$`)

// ValidateAddress checks subject syntax.
func (Binding) ValidateAddress(action, address string, pos diag.Pos) diag.List {
	bad := func(format string, args ...any) diag.List {
		return diag.List{diag.New(diag.AddressInvalid, pos, "invalid NATS subject %q: "+format, append([]any{address}, args...)...)}
	}
	if address == "" {
		return bad("empty subject")
	}
	if strings.ContainsAny(address, " \t\r\n") {
		return bad("subjects cannot contain whitespace")
	}
	tokens := strings.Split(address, ".")
	wildcard := false
	for i, tok := range tokens {
		switch {
		case tok == "":
			return bad("empty token (leading, trailing or double '.')")
		case tok == "*":
			wildcard = true
		case tok == ">":
			if i != len(tokens)-1 {
				return bad("'>' must be the last token")
			}
			wildcard = true
		case strings.ContainsAny(tok, "*>"):
			return bad("wildcards '*' and '>' must be whole tokens")
		case strings.ContainsAny(tok, "{}"):
			if !paramTokenRe.MatchString(tok) {
				return bad("parameter %q must be a whole token {name} with name matching [A-Za-z0-9_-]+", tok)
			}
		}
	}
	if wildcard && action == directive.ActionSend {
		return diag.List{diag.New(diag.AddressWildcardSend, pos, "cannot send to wildcard subject %q; wildcards are only valid for receive", address).
			WithHint("use a {parameter} token for a variable part of the subject")}
	}
	return nil
}

// ApplyOperation implements binding.Binding.
func (Binding) ApplyOperation(op *model.Operation, b *directive.Block, prefix string) diag.List {
	var ds diag.List
	if d, ok := b.First(DirectiveQueue); ok {
		if b.Args.Action != directive.ActionReceive {
			ds.Add(diag.New(diag.BindingDirectiveAction, d.Pos, "%q is only valid for receive operations", prefix+":"+DirectiveQueue))
		} else {
			op.Bindings = append(op.Bindings, model.Binding{Protocol: Protocol, Fields: []model.Field{
				{Key: "queue", Value: d.Value.(string)},
				{Key: "bindingVersion", Value: BindingVersion},
			}})
		}
	}
	if d, ok := b.First(DirectiveStream); ok {
		op.Extensions = append(op.Extensions, model.Extension{Key: "x-nats-jetstream", Value: []model.Field{{Key: "stream", Value: d.Value.(string)}}})
	}
	return ds
}

// ReplyChannelDescription implements binding.Binding.
func (Binding) ReplyChannelDescription(address string) string {
	return "Dynamic NATS reply subject (inbox) for requests sent to " + address + "."
}
