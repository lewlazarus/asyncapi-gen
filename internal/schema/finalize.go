package schema

import (
	"slices"
	"strings"

	"github.com/lewlazarus/asyncapi-gen/internal/diag"
	"github.com/lewlazarus/asyncapi-gen/internal/directive"
	"github.com/lewlazarus/asyncapi-gen/internal/model"
)

// Finalize names the components, places type-level
// examples of non-message components and returns the components
// sorted by name. Call it after all payloads and headers are mapped.
func (m *Mapper) Finalize() []*model.Component {
	byBase := map[string][]*entry{}
	for _, e := range m.order {
		byBase[e.base] = append(byBase[e.base], e)
	}
	for _, e := range m.order {
		e.comp.Name = e.base
		if len(byBase[e.base]) > 1 && !e.explicit {
			e.comp.Name = e.obj.Pkg().Name() + "." + e.base
		}
	}
	byName := map[string][]*entry{}
	for _, e := range m.order {
		byName[e.comp.Name] = append(byName[e.comp.Name], e)
	}
	for _, e := range m.order {
		if others := byName[e.comp.Name]; len(others) > 1 {
			var types []string
			for _, o := range others {
				types = append(types, o.comp.GoType)
			}
			slices.Sort(types)
			m.add(diag.New(diag.ComponentNameCollision, e.pos, "component name %q is used by several types: %s", e.comp.Name, strings.Join(types, ", ")).
				WithHint("add a //%s:name directive to one of the types", m.cfg.Prefix))
		}
	}

	for _, e := range m.order {
		if m.messages[e.obj] {
			continue
		}
		if g := m.Group(e.obj); g != nil {
			for _, d := range g.All(directive.Example) {
				addExample(e.comp.Schema, d)
			}
		}
	}

	out := make([]*model.Component, 0, len(m.order))
	for _, e := range m.order {
		out = append(out, e.comp)
	}
	slices.SortStableFunc(out, func(a, b *model.Component) int { return strings.Compare(a.Name, b.Name) })
	return out
}
