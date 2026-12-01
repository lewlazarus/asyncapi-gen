// Package generate runs the whole pipeline: load packages, build documents
// and encode them.
package generate

import (
	"strings"

	"github.com/lewlazarus/asyncapi-gen/internal/binding"
	"github.com/lewlazarus/asyncapi-gen/internal/binding/nats"
	"github.com/lewlazarus/asyncapi-gen/internal/build"
	"github.com/lewlazarus/asyncapi-gen/internal/config"
	"github.com/lewlazarus/asyncapi-gen/internal/diag"
	"github.com/lewlazarus/asyncapi-gen/internal/directive"
	"github.com/lewlazarus/asyncapi-gen/internal/loader"
	"github.com/lewlazarus/asyncapi-gen/internal/model"
	"github.com/lewlazarus/asyncapi-gen/internal/render"
	"github.com/lewlazarus/asyncapi-gen/internal/validate"
)

// Result is one generated document.
type Result struct {
	Service string
	Path    string // absolute output path
	Content []byte
}

// Bindings returns the available protocol bindings.
func Bindings() *binding.Registry { return binding.NewRegistry(nats.Binding{}) }

// Directives returns all known directives: core plus binding directives.
func Directives(b *binding.Registry) *directive.Registry {
	return directive.NewRegistry(append(directive.CoreSpecs(), b.Directives()...)...)
}

// Run generates the documents of the selected services. Results are
// returned in config order; they must not be written if the diagnostics
// contain errors.
func Run(cfg *config.Config, selected []config.Service) ([]Result, diag.List) {
	bindings := Bindings()
	prog, ds := loader.Load(cfg, Directives(bindings))
	if prog == nil {
		return nil, ds
	}
	b := build.New(prog, bindings)
	var results []Result
	var buildDiags diag.List
	for _, s := range selected {
		doc, dds := b.Document(prog.Service(s.Name))
		buildDiags.Add(dds...)
		if dds.HasErrors() {
			continue // the document is incomplete; validating it adds noise
		}
		buildDiags.Add(check(doc, s)...)
		content, err := render.Encode(doc, render.Format(cfg.Output.Format))
		if err != nil {
			buildDiags.Add(diag.New(diag.DocumentInvalid, s.Pos, "encoding document of service %q: %v", s.Name, err))
			continue
		}
		results = append(results, Result{Service: s.Name, Path: s.Output, Content: content})
	}
	return results, append(prog.Diagnostics(), buildDiags...)
}

// check validates a built document against AsyncAPI 3.0.0 (a
// failure is a bug in asyncapi-gen) and validates its examples and defaults.
func check(doc *model.Document, s config.Service) diag.List {
	var ds diag.List
	jsonData, err := render.JSONIndent(render.Document(doc))
	if err != nil {
		ds.Add(diag.New(diag.DocumentInvalid, s.Pos, "encoding document of service %q: %v", s.Name, err).WithService(s.Name))
		return ds
	}
	value, _, err := validate.Parse(jsonData)
	if err == nil {
		var problems []string
		problems, err = validate.Document(value)
		if len(problems) > 0 {
			ds.Add(diag.New(diag.DocumentInvalid, s.Pos, "generated document of service %q is not valid AsyncAPI %s; this is a bug in asyncapi-gen, please report it", s.Name, render.AsyncAPIVersion).
				WithService(s.Name).WithHint("%s", strings.Join(problems, "\n\t      ")))
		}
	}
	if err != nil {
		ds.Add(diag.New(diag.DocumentInvalid, s.Pos, "validating document of service %q: %v", s.Name, err).WithService(s.Name))
		return ds
	}
	for _, d := range validate.Examples(doc, value) {
		ds.Add(d.WithService(s.Name))
	}
	return ds
}
