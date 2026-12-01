package validate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/lewlazarus/asyncapi-gen/internal/diag"
	"github.com/lewlazarus/asyncapi-gen/internal/model"
)

// docURL is the in-memory location of the document whose schemas are
// compiled for example validation.
const docURL = "mem:///document.json"

// examples validates values against schemas located inside one document.
type examples struct {
	c      *jsonschema.Compiler
	cache  map[string]*jsonschema.Schema
	diags  diag.List
	broken bool
}

// Examples validates every message example and every schema example and
// default of doc against the schema it belongs to, resolving $refs
// within the document. docValue is the parsed rendered document (see Parse).
func Examples(doc *model.Document, docValue any) diag.List {
	x := &examples{c: jsonschema.NewCompiler(), cache: map[string]*jsonschema.Schema{}}
	x.c.DefaultDraft(jsonschema.Draft7) // AsyncAPI Schema Object is a draft-07 superset
	x.c.UseLoader(noLoader{})
	if err := x.c.AddResource(docURL, docValue); err != nil {
		x.diags.Add(diag.New(diag.DocumentInvalid, diag.Pos{}, "preparing example validation: %v", err))
		return x.diags
	}
	for _, c := range doc.Schemas {
		x.walk(c.Schema, "/components/schemas/"+escape(c.Name))
	}
	for _, m := range doc.Messages {
		base := "/components/messages/" + escape(m.Name)
		x.walk(m.Payload, base+"/payload")
		x.walk(m.Headers, base+"/headers")
		for i, ex := range m.Examples {
			x.check(base+"/payload", ex, at(m.ExamplePos, i), fmt.Sprintf("example #%d of message %s", i+1, m.Name))
		}
	}
	return x.diags
}

func at(ps []diag.Pos, i int) diag.Pos {
	if i < len(ps) {
		return ps[i]
	}
	return diag.Pos{}
}

// walk visits inline schemas (component $refs are visited once, at their
// definition).
func (x *examples) walk(s *model.Schema, ptr string) {
	if s == nil || s.Ref != nil {
		return
	}
	if s.Default != nil {
		x.check(ptr, s.Default, s.DefaultPos, "default value")
	}
	for i, ex := range s.Examples {
		x.check(ptr, ex, at(s.ExamplePos, i), fmt.Sprintf("example %s", compact(ex)))
	}
	for _, p := range s.Properties {
		x.walk(p.Schema, ptr+"/properties/"+escape(p.Name))
	}
	x.walk(s.Items, ptr+"/items")
	x.walk(s.AdditionalProperties, ptr+"/additionalProperties")
	for i, sub := range s.AllOf {
		x.walk(sub, ptr+"/allOf/"+strconv.Itoa(i))
	}
	for i, sub := range s.OneOf {
		x.walk(sub, ptr+"/oneOf/"+strconv.Itoa(i))
	}
}

func (x *examples) check(ptr string, raw json.RawMessage, pos diag.Pos, what string) {
	sch, err := x.schema(ptr)
	if err != nil {
		if !x.broken { // report a compile problem once; it is a bug, not user error
			x.broken = true
			x.diags.Add(diag.New(diag.DocumentInvalid, pos, "compiling schema %s for example validation: %v", ptr, err))
		}
		return
	}
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		x.diags.Add(diag.New(diag.ExampleInvalid, pos, "%s is not valid JSON: %v", what, err))
		return
	}
	if ps := problems(sch.Validate(v)); len(ps) > 0 {
		x.diags.Add(diag.New(diag.ExampleInvalid, pos, "%s does not match its schema (%s)", what, ptr).
			WithHint("%s", strings.Join(ps, "\n\t      ")))
	}
}

func (x *examples) schema(ptr string) (*jsonschema.Schema, error) {
	if s, ok := x.cache[ptr]; ok {
		return s, nil
	}
	s, err := x.c.Compile(docURL + "#" + fragment(ptr))
	if err != nil {
		return nil, err
	}
	x.cache[ptr] = s
	return s, nil
}

func compact(raw json.RawMessage) string {
	s := string(raw)
	if len(s) > 40 {
		s = s[:37] + "..."
	}
	return s
}
