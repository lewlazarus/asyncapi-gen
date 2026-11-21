package config

import (
	"fmt"
	"slices"

	"go.yaml.in/yaml/v3"
)

// rawConfig mirrors the YAML file. Decoding uses KnownFields, so every key
// must exist here.
type rawConfig struct {
	Version     *int `yaml:"version"`
	Annotations struct {
		Prefix *string `yaml:"prefix"`
	} `yaml:"annotations"`
	Load struct {
		Dir  string   `yaml:"dir"`
		Tags []string `yaml:"tags"`
	} `yaml:"load"`
	Output struct {
		Dir        string `yaml:"dir"`
		Format     string `yaml:"format"`
		SourceInfo *bool  `yaml:"sourceInfo"`
	} `yaml:"output"`
	Defaults struct {
		ContentType string     `yaml:"contentType"`
		Info        Info       `yaml:"info"`
		Servers     rawServers `yaml:"servers"`
	} `yaml:"defaults"`
	Schema struct {
		Required            string    `yaml:"required"`
		NullableCollections bool      `yaml:"nullableCollections"`
		Enums               *bool     `yaml:"enums"`
		Decimal             string    `yaml:"decimal"`
		TypeOverrides       yaml.Node `yaml:"typeOverrides"`
	} `yaml:"schema"`
	Services []rawService `yaml:"services"`
}

type rawService struct {
	Name     string      `yaml:"name"`
	Packages []string    `yaml:"packages"`
	Exclude  []string    `yaml:"exclude"`
	ID       string      `yaml:"id"`
	Info     Info        `yaml:"info"`
	Servers  *rawServers `yaml:"servers"`
	Output   string      `yaml:"output"`
}

type rawServer struct {
	Server
	unknown []*yaml.Node // unknown key nodes; Node.Decode ignores KnownFields
}

// rawServers keeps servers in config order.
type rawServers []rawServer

var serverKeys = []string{"host", "protocol", "protocolVersion", "pathname", "title", "summary", "description"}

func (rs *rawServers) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: servers must be a mapping of name to server", n.Line)
	}
	out := rawServers{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		var s rawServer
		if err := v.Decode(&s.Server); err != nil {
			return err
		}
		s.Name = k.Value
		if v.Kind == yaml.MappingNode {
			for j := 0; j+1 < len(v.Content); j += 2 {
				if !slices.Contains(serverKeys, v.Content[j].Value) {
					s.unknown = append(s.unknown, v.Content[j])
				}
			}
		}
		out = append(out, s)
	}
	*rs = out
	return nil
}
