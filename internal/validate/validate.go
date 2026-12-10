// Package validate validates AsyncAPI documents against the embedded
// official AsyncAPI 3.0.0 JSON Schema and examples and
// defaults against the schemas they belong to.
package validate

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.yaml.in/yaml/v3"
	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"github.com/lewlazarus/asyncapi-gen/internal/render"
)

//go:embed schemas/asyncapi-3.0.0.json
var asyncapiSchema []byte

// asyncapiSchemaURL is the $id of the embedded bundle.
const asyncapiSchemaURL = "http://asyncapi.com/definitions/3.0.0/asyncapi.json"

// maxProblems limits the problems reported per document or value.
const maxProblems = 10

var (
	compileOnce sync.Once
	compiled    *jsonschema.Schema
	compileErr  error
	printer     = message.NewPrinter(language.English)
)

// asyncapi returns the compiled official schema. It never loads anything
// from the network.
func asyncapi() (*jsonschema.Schema, error) {
	compileOnce.Do(func() {
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(asyncapiSchema))
		if err != nil {
			compileErr = fmt.Errorf("embedded AsyncAPI schema: %w", err)
			return
		}
		c := jsonschema.NewCompiler()
		c.UseLoader(noLoader{})
		if err := c.AddResource(asyncapiSchemaURL, doc); err != nil {
			compileErr = fmt.Errorf("embedded AsyncAPI schema: %w", err)
			return
		}
		compiled, compileErr = c.Compile(asyncapiSchemaURL)
	})
	return compiled, compileErr
}

// noLoader refuses to load external resources.
type noLoader struct{}

func (noLoader) Load(u string) (any, error) {
	return nil, fmt.Errorf("refusing to load %s: external references are not supported", u)
}

// Parse decodes a YAML or JSON document into a JSON value suitable for
// validation (numbers as json.Number), plus its JSON encoding.
func Parse(data []byte) (value any, jsonData []byte, err error) {
	var n yaml.Node
	if err := yaml.Unmarshal(data, &n); err != nil {
		return nil, nil, err
	}
	if n.Kind == 0 {
		return nil, nil, fmt.Errorf("empty document")
	}
	jsonData, err = render.JSONIndent(&n)
	if err != nil {
		return nil, nil, err
	}
	value, err = jsonschema.UnmarshalJSON(bytes.NewReader(jsonData))
	return value, jsonData, err
}

// Document validates a parsed document against AsyncAPI 3.0.0 and returns
// the problems found (empty if valid).
func Document(value any) ([]string, error) {
	sch, err := asyncapi()
	if err != nil {
		return nil, err
	}
	return problems(sch.Validate(value)), nil
}

// problems formats a validation error as "at <pointer>: <message>" lines,
// using the leaf causes, de-duplicated and limited to maxProblems.
func problems(err error) []string {
	if err == nil {
		return nil
	}
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return []string{err.Error()}
	}
	var out []string
	var walk func(*jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if len(e.Causes) == 0 {
			line := fmt.Sprintf("at %s: %s", pointer(e.InstanceLocation), e.ErrorKind.LocalizedString(printer))
			if !slices.Contains(out, line) {
				out = append(out, line)
			}
			return
		}
		for _, c := range e.Causes {
			walk(c)
		}
	}
	walk(ve)
	slices.Sort(out) // the validator visits properties in map order
	if len(out) > maxProblems {
		out = append(out[:maxProblems], fmt.Sprintf("... and %d more", len(out)-maxProblems))
	}
	return out
}

func pointer(loc []string) string {
	if len(loc) == 0 {
		return "/"
	}
	var b strings.Builder
	for _, tok := range loc {
		b.WriteByte('/')
		b.WriteString(escape(tok))
	}
	return b.String()
}

// escape escapes a JSON pointer token (RFC 6901).
func escape(tok string) string {
	return strings.ReplaceAll(strings.ReplaceAll(tok, "~", "~0"), "/", "~1")
}

// fragment turns a JSON pointer into a URL fragment.
func fragment(ptr string) string {
	return (&url.URL{Fragment: ptr}).EscapedFragment()
}
