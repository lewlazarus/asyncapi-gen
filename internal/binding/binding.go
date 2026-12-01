// Package binding defines the protocol binding interface. The core asks the binding matching the
// document's servers for protocol-specific rules.
package binding

import (
	"github.com/lewlazarus/asyncapi-gen/internal/diag"
	"github.com/lewlazarus/asyncapi-gen/internal/directive"
	"github.com/lewlazarus/asyncapi-gen/internal/model"
)

// Binding implements the rules of one protocol.
type Binding interface {
	// Protocol is the AsyncAPI server protocol name, e.g. "nats".
	Protocol() string
	// Directives returns the binding-specific directive specs.
	Directives() []directive.Spec
	// ValidateAddress checks a resolved channel address for an action.
	ValidateAddress(action, address string, pos diag.Pos) diag.List
	// ApplyOperation applies binding directives of an operation block to op
	// (bindings, extensions).
	ApplyOperation(op *model.Operation, b *directive.Block, prefix string) diag.List
	// ReplyChannelDescription describes the dynamic reply channel of
	// requests sent to address.
	ReplyChannelDescription(address string) string
}

// Registry holds the available bindings.
type Registry struct {
	byProtocol map[string]Binding
	order      []Binding
}

// NewRegistry returns a registry of bindings.
func NewRegistry(bs ...Binding) *Registry {
	r := &Registry{byProtocol: map[string]Binding{}}
	for _, b := range bs {
		r.byProtocol[b.Protocol()] = b
		r.order = append(r.order, b)
	}
	return r
}

// Lookup returns the binding for a protocol.
func (r *Registry) Lookup(protocol string) (Binding, bool) {
	b, ok := r.byProtocol[protocol]
	return b, ok
}

// Default is the binding used by documents without servers: the first
// registered binding.
func (r *Registry) Default() Binding { return r.order[0] }

// Directives returns the directive specs of all bindings.
func (r *Registry) Directives() []directive.Spec {
	var out []directive.Spec
	for _, b := range r.order {
		out = append(out, b.Directives()...)
	}
	return out
}
