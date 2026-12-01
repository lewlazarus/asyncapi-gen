package schema

import (
	"bytes"
	"encoding/json"
	"go/types"
	"io"

	"go.yaml.in/yaml/v3"

	"github.com/lewlazarus/asyncapi-gen/internal/config"
	"github.com/lewlazarus/asyncapi-gen/internal/model"
)

// builtin returns the built-in override for a type, or nil.
func (m *Mapper) builtin(obj *types.TypeName) *model.Schema {
	str := func(format string) *model.Schema { return &model.Schema{Type: []string{"string"}, Format: format} }
	switch overrideKey(obj) {
	case "time.Time":
		return str("date-time")
	case "time.Duration":
		return &model.Schema{Type: []string{"integer"}, Format: "int64", Description: "Duration in nanoseconds."}
	case "encoding/json.RawMessage", "encoding/json/jsontext.Value": // RawMessage is an alias of jsontext.Value in recent Go releases
		return &model.Schema{}
	case "encoding/json.Number":
		return &model.Schema{Type: []string{"number"}}
	case "github.com/google/uuid.UUID", "github.com/gofrs/uuid.UUID", "github.com/gofrs/uuid/v5.UUID":
		return str("uuid")
	case "github.com/shopspring/decimal.Decimal":
		if m.cfg.Schema.Decimal == config.DecimalNumber {
			return &model.Schema{Type: []string{"number"}}
		}
		return str("")
	case "net/netip.Addr":
		return str("")
	}
	return nil
}

func bytesReader(b []byte) io.Reader { return bytes.NewReader(b) }

// fromYAML converts a typeOverrides schema node. Known keywords are
// parsed so directives can refine them; everything else is kept verbatim.
func fromYAML(n *yaml.Node) *model.Schema {
	s := &model.Schema{}
	if n == nil || n.Kind != yaml.MappingNode {
		return s
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i].Value, n.Content[i+1]
		ok := true
		switch k {
		case "type":
			switch v.Kind {
			case yaml.ScalarNode:
				s.Type = []string{v.Value}
			case yaml.SequenceNode:
				for _, c := range v.Content {
					s.Type = append(s.Type, c.Value)
				}
			default:
				ok = false
			}
		case "format":
			s.Format = v.Value
		case "contentEncoding":
			s.ContentEncoding = v.Value
		case "title":
			s.Title = v.Value
		case "description":
			s.Description = v.Value
		case "pattern":
			s.Pattern = v.Value
		case "minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum":
			num := json.Number(v.Value)
			if _, err := num.Float64(); err != nil || v.Kind != yaml.ScalarNode {
				ok = false
				break
			}
			switch k {
			case "minimum":
				s.Minimum = &num
			case "maximum":
				s.Maximum = &num
			case "exclusiveMinimum":
				s.ExclusiveMinimum = &num
			case "exclusiveMaximum":
				s.ExclusiveMaximum = &num
			}
		case "minLength", "maxLength", "minItems", "maxItems":
			var x int
			if err := v.Decode(&x); err != nil || x < 0 {
				ok = false
				break
			}
			switch k {
			case "minLength":
				s.MinLength = &x
			case "maxLength":
				s.MaxLength = &x
			case "minItems":
				s.MinItems = &x
			case "maxItems":
				s.MaxItems = &x
			}
		case "enum", "examples":
			if v.Kind != yaml.SequenceNode {
				ok = false
				break
			}
			for _, c := range v.Content {
				raw, err := nodeJSON(c)
				if err != nil {
					ok = false
					break
				}
				if k == "enum" {
					s.Enum = append(s.Enum, raw)
				} else {
					s.Examples = append(s.Examples, raw)
				}
			}
		case "default":
			raw, err := nodeJSON(v)
			if err != nil {
				ok = false
				break
			}
			s.Default = raw
		case "items":
			if v.Kind != yaml.MappingNode {
				ok = false
				break
			}
			s.Items = fromYAML(v)
		case "properties":
			if v.Kind != yaml.MappingNode {
				ok = false
				break
			}
			s.Properties = []model.Property{}
			for j := 0; j+1 < len(v.Content); j += 2 {
				s.Properties = append(s.Properties, model.Property{Name: v.Content[j].Value, Schema: fromYAML(v.Content[j+1])})
			}
		case "required":
			if err := v.Decode(&s.Required); err != nil {
				ok = false
			}
		case "deprecated":
			if err := v.Decode(&s.Deprecated); err != nil {
				ok = false
			}
		default:
			ok = false
		}
		if !ok {
			s.Other = append(s.Other, model.Keyword{Key: k, Value: v})
		}
	}
	return s
}

// nodeJSON converts a YAML node to compact JSON, preserving mapping order.
func nodeJSON(n *yaml.Node) (json.RawMessage, error) {
	var b bytes.Buffer
	if err := writeJSON(&b, n); err != nil {
		return nil, err
	}
	return json.RawMessage(b.Bytes()), nil
}

func writeJSON(b *bytes.Buffer, n *yaml.Node) error {
	switch n.Kind {
	case yaml.DocumentNode:
		return writeJSON(b, n.Content[0])
	case yaml.AliasNode:
		return writeJSON(b, n.Alias)
	case yaml.MappingNode:
		b.WriteByte('{')
		for i := 0; i+1 < len(n.Content); i += 2 {
			if i > 0 {
				b.WriteByte(',')
			}
			k, _ := json.Marshal(n.Content[i].Value)
			b.Write(k)
			b.WriteByte(':')
			if err := writeJSON(b, n.Content[i+1]); err != nil {
				return err
			}
		}
		b.WriteByte('}')
	case yaml.SequenceNode:
		b.WriteByte('[')
		for i, c := range n.Content {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := writeJSON(b, c); err != nil {
				return err
			}
		}
		b.WriteByte(']')
	case yaml.ScalarNode:
		var v any
		if err := n.Decode(&v); err != nil {
			return err
		}
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		b.Write(raw)
	}
	return nil
}
