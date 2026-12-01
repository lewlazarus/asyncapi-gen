package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lewlazarus/asyncapi-gen/internal/diag"
)

func load(t *testing.T, yaml string, ov Overrides) (*Config, diag.List) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	return Load(path, ov)
}

const minimal = `version: 1
services:
  - name: users
    packages: ["./..."]
`

func TestLoad_Defaults(t *testing.T) {
	cfg, ds := load(t, minimal, Overrides{})
	if len(ds) != 0 {
		t.Fatalf("unexpected diagnostics: %v", ds)
	}
	if cfg.Prefix != DefaultPrefix {
		t.Errorf("Prefix = %q, want %q", cfg.Prefix, DefaultPrefix)
	}
	if cfg.Output.Format != FormatYAML || !cfg.Output.SourceInfo {
		t.Errorf("Output = %+v", cfg.Output)
	}
	if cfg.ContentType != DefaultContentType {
		t.Errorf("ContentType = %q", cfg.ContentType)
	}
	if cfg.Schema.Required != RequiredOmitempty || !cfg.Schema.Enums || cfg.Schema.Decimal != DecimalString || cfg.Schema.NullableCollections {
		t.Errorf("Schema = %+v", cfg.Schema)
	}
	if cfg.LoadDir != cfg.Dir {
		t.Errorf("LoadDir = %q, want config dir %q", cfg.LoadDir, cfg.Dir)
	}
	s := cfg.Services[0]
	// title defaults to service name, version to 0.0.0.
	if s.Info.Title != "users" || s.Info.Version != "0.0.0" {
		t.Errorf("Info = %+v", s.Info)
	}
	if got, want := cfg.Rel(s.Output), "docs/asyncapi/users.yaml"; got != want {
		t.Errorf("Output = %q, want %q", got, want)
	}
}

func TestLoad_Full(t *testing.T) {
	cfg, ds := load(t, `version: 1
annotations:
  prefix: acme
load:
  dir: ./src
  tags: [integration]
output:
  dir: out
  format: json
  sourceInfo: false
defaults:
  contentType: application/cloudevents+json
  info:
    description: default description
    contact: { name: Platform, url: https://example.com }
  servers:
    zeta:
      host: zeta:4222
      protocol: nats
    alpha:
      host: alpha:4222
      protocol: nats
      description: Alpha
schema:
  required: all
  nullableCollections: true
  enums: false
  decimal: number
  typeOverrides:
    github.com/google/uuid.UUID: { type: string, format: uuid }
    example.com/money.Amount: { type: string }
services:
  - name: users
    packages: ["./services/users/..."]
    exclude: ["./services/users/internal/..."]
    id: urn:acme:users
    info:
      title: Users Service
      version: 1.2.3
  - name: billing
    packages: ["./services/billing/..."]
    servers: {}
    output: custom/billing.json
`, Overrides{})
	if len(ds) != 0 {
		t.Fatalf("unexpected diagnostics: %v", ds)
	}
	if cfg.Prefix != "acme" || cfg.Output.Format != FormatJSON || cfg.Output.SourceInfo {
		t.Errorf("cfg = %+v", cfg)
	}
	if cfg.Rel(cfg.LoadDir) != "src" || strings.Join(cfg.BuildTags, ",") != "integration" {
		t.Errorf("load = %q %v", cfg.LoadDir, cfg.BuildTags)
	}
	if cfg.Schema.Required != RequiredAll || !cfg.Schema.NullableCollections || cfg.Schema.Enums || cfg.Schema.Decimal != DecimalNumber {
		t.Errorf("Schema = %+v", cfg.Schema)
	}
	// sorted by key.
	if len(cfg.Schema.TypeOverrides) != 2 || cfg.Schema.TypeOverrides[0].Key != "example.com/money.Amount" ||
		cfg.Schema.TypeOverrides[1].ImportPath != "github.com/google/uuid" || cfg.Schema.TypeOverrides[1].TypeName != "UUID" {
		t.Errorf("TypeOverrides = %+v", cfg.Schema.TypeOverrides)
	}

	users, billing := cfg.Services[0], cfg.Services[1]
	// merge per key.
	if users.Info.Title != "Users Service" || users.Info.Version != "1.2.3" || users.Info.Description != "default description" || users.Info.Contact == nil {
		t.Errorf("users info = %+v", users.Info)
	}
	// config order preserved; service `servers: {}` replaces defaults.
	if len(users.Servers) != 2 || users.Servers[0].Name != "zeta" || users.Servers[1].Description != "Alpha" {
		t.Errorf("users servers = %+v", users.Servers)
	}
	if len(billing.Servers) != 0 {
		t.Errorf("billing servers = %+v, want none", billing.Servers)
	}
	if cfg.Rel(users.Output) != "out/users.json" || cfg.Rel(billing.Output) != "custom/billing.json" {
		t.Errorf("outputs = %q %q", users.Output, billing.Output)
	}
	if users.ID != "urn:acme:users" || len(users.Exclude) != 1 {
		t.Errorf("users = %+v", users)
	}
}

func TestLoad_Overrides(t *testing.T) {
	out := t.TempDir()
	cfg, ds := load(t, minimal, Overrides{Prefix: "acme", Format: "json", OutDir: out, InfoVersion: "9.9.9"})
	if len(ds) != 0 {
		t.Fatalf("unexpected diagnostics: %v", ds)
	}
	s := cfg.Services[0]
	if cfg.Prefix != "acme" || s.Info.Version != "9.9.9" || s.Output != filepath.Join(out, "users.json") {
		t.Errorf("cfg = %+v, service = %+v", cfg, s)
	}
}

func TestLoad_Errors(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		ov   Overrides
		code diag.Code
		line int
		msg  string
	}{
		{"missing version", "services: []\n", Overrides{}, diag.ConfigVersion, 0, "missing required key `version`"},
		{"wrong version", "version: 2\n" + minimal[len("version: 1\n"):], Overrides{}, diag.ConfigVersion, 1, "unsupported config version 2"},
		{"empty file", "", Overrides{}, diag.ConfigVersion, 0, "empty"},
		{"unknown key", minimal + "bogus: 1\n", Overrides{}, diag.ConfigInvalid, 5, "field bogus not found"},
		{"unknown nested key", "version: 1\nservices:\n  - name: users\n    packages: [x]\n    pakages: [y]\n", Overrides{}, diag.ConfigInvalid, 5, "field pakages not found"},
		{"unknown server key", "version: 1\ndefaults:\n  servers:\n    local:\n      host: h\n      protocol: nats\n      hots: x\n" + minimal[len("version: 1\n"):], Overrides{}, diag.ConfigInvalid, 7, `unknown key "hots"`},
		{"syntax error", "version: 1\nservices: [\n", Overrides{}, diag.ConfigInvalid, 0, ""},
		{"wrong type", "version: one\n", Overrides{}, diag.ConfigInvalid, 1, "cannot unmarshal"},
		{"invalid prefix", "version: 1\nannotations:\n  prefix: Async-API\n" + minimal[len("version: 1\n"):], Overrides{}, diag.PrefixInvalid, 3, `invalid directive prefix "Async-API"`},
		{"invalid prefix flag", minimal, Overrides{Prefix: "a_b"}, diag.PrefixInvalid, 0, `"a_b"`},
		{"reserved prefix", "version: 1\nannotations:\n  prefix: nolint\n" + minimal[len("version: 1\n"):], Overrides{}, diag.PrefixReserved, 3, "reserved"},
		{"no services", "version: 1\n", Overrides{}, diag.ConfigInvalid, 0, "at least one service"},
		{"service no packages", "version: 1\nservices:\n  - name: users\n", Overrides{}, diag.ConfigInvalid, 3, "has no `packages`"},
		{"service no name", "version: 1\nservices:\n  - packages: [x]\n", Overrides{}, diag.ServiceNameInvalid, 3, "has no name"},
		{"service bad name", "version: 1\nservices:\n  - name: Users\n    packages: [x]\n", Overrides{}, diag.ServiceNameInvalid, 3, `invalid service name "Users"`},
		{"service duplicate", minimal + "  - name: users\n    packages: [y]\n", Overrides{}, diag.ServiceNameInvalid, 5, "duplicate"},
		{"output collision", minimal + "  - name: billing\n    packages: [y]\n    output: docs/asyncapi/users.yaml\n", Overrides{}, diag.OutputPathCollision, 5, "same file docs/asyncapi/users.yaml"},
		{"bad format", "version: 1\noutput:\n  format: xml\n" + minimal[len("version: 1\n"):], Overrides{}, diag.ConfigInvalid, 3, `invalid output format "xml"`},
		{"bad format flag", minimal, Overrides{Format: "toml"}, diag.ConfigInvalid, 0, `"toml"`},
		{"bad required", "version: 1\nschema:\n  required: some\n" + minimal[len("version: 1\n"):], Overrides{}, diag.ConfigInvalid, 3, "schema.required"},
		{"bad decimal", "version: 1\nschema:\n  decimal: float\n" + minimal[len("version: 1\n"):], Overrides{}, diag.ConfigInvalid, 3, "schema.decimal"},
		{"bad override key", "version: 1\nschema:\n  typeOverrides:\n    UUID: {type: string}\n" + minimal[len("version: 1\n"):], Overrides{}, diag.TypeOverrideKeyInvalid, 4, `"UUID"`},
		{"override key dot in path only", "version: 1\nschema:\n  typeOverrides:\n    github.com/google/uuid: {type: string}\n" + minimal[len("version: 1\n"):], Overrides{}, diag.TypeOverrideKeyInvalid, 4, ""},
		{"override not mapping", "version: 1\nschema:\n  typeOverrides:\n    a/b.C: string\n" + minimal[len("version: 1\n"):], Overrides{}, diag.ConfigInvalid, 4, "must be a schema object"},
		{"server missing host", "version: 1\ndefaults:\n  servers:\n    local:\n      protocol: nats\n" + minimal[len("version: 1\n"):], Overrides{}, diag.ConfigInvalid, 4, "`host` is required"},
		{"server bad name", "version: 1\ndefaults:\n  servers:\n    local dev:\n      host: h\n      protocol: nats\n" + minimal[len("version: 1\n"):], Overrides{}, diag.ConfigInvalid, 4, "invalid server name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, ds := load(t, tt.yaml, tt.ov)
			if cfg != nil {
				t.Errorf("cfg != nil with errors")
			}
			for _, d := range ds {
				if d.Code == tt.code && strings.Contains(d.Message, tt.msg) {
					if tt.line != 0 && d.Pos.Line != tt.line {
						t.Errorf("line = %d, want %d (%s)", d.Pos.Line, tt.line, d)
					}
					if d.Pos.File != "" && d.Pos.File != FileName {
						t.Errorf("file = %q, want %q", d.Pos.File, FileName)
					}
					return
				}
			}
			t.Errorf("no %s diagnostic containing %q; got:\n%v", tt.code, tt.msg, ds)
		})
	}
}

func TestLoad_NotFound(t *testing.T) {
	_, ds := Load(filepath.Join(t.TempDir(), "missing.yaml"), Overrides{})
	if len(ds) != 1 || ds[0].Code != diag.ConfigNotFound || ds[0].Hint == "" {
		t.Fatalf("got %v", ds)
	}
}

func TestLoad_ServicesFromGolden(t *testing.T) {
	// Every golden case config must load cleanly.
	matches, _ := filepath.Glob("../../testdata/golden/*/input/" + FileName)
	if len(matches) == 0 {
		t.Fatal("no golden configs found")
	}
	for _, m := range matches {
		if _, ds := Load(m, Overrides{}); len(ds) != 0 {
			t.Errorf("%s: %v", m, ds)
		}
	}
}

func TestSelect(t *testing.T) {
	cfg, _ := load(t, minimal+"  - name: billing\n    packages: [y]\n", Overrides{})
	sel, unknown := cfg.Select([]string{"billing", "nope"})
	if len(sel) != 1 || sel[0].Name != "billing" || len(unknown) != 1 || unknown[0] != "nope" {
		t.Errorf("Select = %v, %v", sel, unknown)
	}
	if sel, _ := cfg.Select(nil); len(sel) != 2 {
		t.Errorf("Select(nil) = %v", sel)
	}
}
