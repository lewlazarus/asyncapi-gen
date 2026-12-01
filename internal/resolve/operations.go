package resolve

import (
	"go/types"

	"github.com/lewlazarus/asyncapi-gen/internal/diag"
	"github.com/lewlazarus/asyncapi-gen/internal/directive"
	"github.com/lewlazarus/asyncapi-gen/internal/loader"
)

// Operation is an operation block whose references are resolved.
type Operation struct {
	Ref   loader.GroupRef
	Block *directive.Block

	Messages []*types.TypeName // in directive order
	Replies  []*types.TypeName // in directive order

	// Address is the literal address, or the value of the referenced
	// const/var. printf conversion is applied later.
	Address string
	// AddressRef is the resolved @-reference, if any.
	AddressRef *Value
}

// Operations resolves the references of every operation block of a service.
// Blocks with unresolvable references are reported and left out.
func (r *Resolver) Operations(svc *loader.Service) ([]Operation, diag.List) {
	var ops []Operation
	var ds diag.List
	add := func(d *diag.Diagnostic) {
		ds.Add(d.WithService(svc.Config.Name))
	}
	if len(svc.Groups) == 0 { // AG3013
		ds.Add(diag.New(diag.ServiceNoOperations, svc.Config.Pos, "service %q has no operations", svc.Config.Name).
			WithService(svc.Config.Name).
			WithHint("annotate functions in its packages with //%s:operation", r.prog.Config.Prefix))
	}
	for _, g := range svc.Groups {
		for i := range g.Group.Blocks {
			b := &g.Group.Blocks[i]
			op := Operation{Ref: g, Block: b, Address: b.Args.Address}
			ok := true
			site := func(d directive.Directive) Site { return Site{File: g.File, Pkg: g.Pkg, Pos: d.Pos} }

			if b.Args.Ref != nil {
				v, d := r.Value(site(b.Operation), *b.Args.Ref)
				if d != nil {
					add(d)
					ok = false
				} else {
					op.Address, op.AddressRef = v.String, &v
				}
			}
			for _, kind := range []struct {
				name string
				dst  *[]*types.TypeName
			}{{directive.Message, &op.Messages}, {directive.Reply, &op.Replies}} {
				for _, d := range b.All(kind.name) {
					tn, dd := r.Type(site(d), d.Value.(directive.QualIdent))
					if dd != nil {
						add(dd)
						ok = false
						continue
					}
					*kind.dst = append(*kind.dst, tn)
				}
			}
			if ok {
				ops = append(ops, op)
			}
		}
	}
	return ops, ds
}
