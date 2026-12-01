// Package render turns the model into ordered AsyncAPI 3.0.0 documents and
// encodes them as YAML or JSON. It is the
// only package that knows the AsyncAPI document structure.
package render

import (
	"encoding/json"
	"strconv"

	"go.yaml.in/yaml/v3"

	"github.com/lewlazarus/asyncapi-gen/internal/model"
)

// SchemaRef returns the JSON pointer of a component schema.
func SchemaRef(c *model.Component) string { return "#/components/schemas/" + c.Name }

// Schema renders a schema with a fixed, deterministic key order.
func Schema(s *model.Schema) *yaml.Node {
	n := mapping()
	if s == nil {
		return n
	}
	if s.Ref != nil {
		add(n, "$ref", str(SchemaRef(s.Ref)))
		return n
	}
	switch len(s.Type) {
	case 0:
	case 1:
		add(n, "type", str(s.Type[0]))
	default:
		add(n, "type", strSeq(s.Type))
	}
	addStr(n, "format", s.Format)
	addStr(n, "contentEncoding", s.ContentEncoding)
	addStr(n, "title", s.Title)
	addStr(n, "description", s.Description)
	if len(s.AllOf) > 0 {
		add(n, "allOf", schemaSeq(s.AllOf))
	}
	if len(s.OneOf) > 0 {
		add(n, "oneOf", schemaSeq(s.OneOf))
	}
	if len(s.Enum) > 0 {
		add(n, "enum", jsonSeq(s.Enum))
	}
	if s.Default != nil {
		add(n, "default", JSON(s.Default))
	}
	addNum(n, "minimum", s.Minimum)
	addNum(n, "exclusiveMinimum", s.ExclusiveMinimum)
	addNum(n, "maximum", s.Maximum)
	addNum(n, "exclusiveMaximum", s.ExclusiveMaximum)
	addInt(n, "minLength", s.MinLength)
	addInt(n, "maxLength", s.MaxLength)
	addStr(n, "pattern", s.Pattern)
	if s.Items != nil {
		add(n, "items", Schema(s.Items))
	}
	addInt(n, "minItems", s.MinItems)
	addInt(n, "maxItems", s.MaxItems)
	if len(s.Properties) > 0 {
		props := mapping()
		for _, p := range s.Properties {
			add(props, p.Name, Schema(p.Schema))
		}
		add(n, "properties", props)
	}
	if s.AdditionalProperties != nil {
		add(n, "additionalProperties", Schema(s.AdditionalProperties))
	}
	if len(s.Required) > 0 {
		add(n, "required", strSeq(s.Required))
	}
	if s.Deprecated {
		add(n, "deprecated", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
	}
	if len(s.Examples) > 0 {
		add(n, "examples", jsonSeq(s.Examples))
	}
	for _, k := range s.Other {
		add(n, k.Key, k.Value)
	}
	for _, e := range s.Extensions {
		add(n, e.Key, extension(e.Value))
	}
	return n
}

// extension renders an extension value: a string or ordered fields.
func extension(v any) *yaml.Node {
	switch v := v.(type) {
	case string:
		return str(v)
	case []model.Field:
		n := mapping()
		for _, f := range v {
			add(n, f.Key, str(f.Value))
		}
		return n
	}
	panic("render: unsupported extension value")
}

func mapping() *yaml.Node { return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"} }

func add(n *yaml.Node, key string, v *yaml.Node) {
	n.Content = append(n.Content, str(key), v)
}

func str(s string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s} }

func addStr(n *yaml.Node, key, v string) {
	if v != "" {
		add(n, key, str(v))
	}
}

func addInt(n *yaml.Node, key string, v *int) {
	if v != nil {
		add(n, key, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(*v)})
	}
}

func addNum(n *yaml.Node, key string, v *json.Number) {
	if v != nil {
		add(n, key, number(string(*v)))
	}
}

func number(s string) *yaml.Node {
	tag := "!!int"
	if _, err := strconv.ParseInt(s, 10, 64); err != nil {
		tag = "!!float"
	}
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: s}
}

func strSeq(vals []string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, v := range vals {
		n.Content = append(n.Content, str(v))
	}
	return n
}

func schemaSeq(ss []*model.Schema) *yaml.Node {
	n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, s := range ss {
		n.Content = append(n.Content, Schema(s))
	}
	return n
}

func jsonSeq(vals []json.RawMessage) *yaml.Node {
	n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, v := range vals {
		n.Content = append(n.Content, JSON(v))
	}
	return n
}

// JSON converts a JSON value to a YAML node, preserving object key order.
func JSON(raw json.RawMessage) *yaml.Node {
	var n yaml.Node
	// JSON is YAML; decoding into a Node keeps key order and scalar styles.
	if err := yaml.Unmarshal(raw, &n); err != nil || len(n.Content) == 0 {
		return str(string(raw))
	}
	return plain(n.Content[0])
}

// plain resets the flow and quoting styles inherited from the JSON source,
// so the encoder chooses block style and minimal quoting.
func plain(n *yaml.Node) *yaml.Node {
	n.Style = 0
	for _, c := range n.Content {
		plain(c)
	}
	return n
}
