// Package config loads and validates asyncapi-gen.yaml.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/lewlazarus/asyncapi-gen/internal/diag"
)

// FileName is the default config file name.
const FileName = "asyncapi-gen.yaml"

// Defaults (04-config).
const (
	DefaultPrefix      = "asyncapi"
	DefaultOutputDir   = "docs/asyncapi"
	DefaultContentType = "application/json"
	DefaultInfoVersion = "0.0.0"
)

// Format is the output format.
type Format string

const (
	FormatYAML Format = "yaml"
	FormatJSON Format = "json"
)

// Ext returns the file extension for the format, without the dot.
func (f Format) Ext() string { return string(f) }

// RequiredPolicy selects which properties are required.
type RequiredPolicy string

const (
	RequiredOmitempty RequiredPolicy = "omitempty"
	RequiredAll       RequiredPolicy = "all"
	RequiredNone      RequiredPolicy = "none"
)

// DecimalMode selects the shopspring/decimal mapping.
type DecimalMode string

const (
	DecimalString DecimalMode = "string"
	DecimalNumber DecimalMode = "number"
)

// Config is a loaded, validated configuration with defaults applied and
// paths made absolute.
type Config struct {
	Path string // absolute path of the config file
	Dir  string // absolute directory of the config file

	Prefix      string
	LoadDir     string // absolute
	BuildTags   []string
	Output      Output
	ContentType string
	Schema      Schema
	Services    []Service
}

// Output holds output settings.
type Output struct {
	Dir        string // absolute
	Format     Format
	SourceInfo bool
}

// Schema holds schema mapping settings.
type Schema struct {
	Required            RequiredPolicy
	NullableCollections bool
	Enums               bool
	Decimal             DecimalMode
	TypeOverrides       []TypeOverride // sorted by Key
}

// TypeOverride replaces the schema of a Go type.
type TypeOverride struct {
	Key        string // "<importpath>.<TypeName>"
	ImportPath string
	TypeName   string
	Schema     *yaml.Node // mapping node, copied verbatim
}

// Service is one configured service.
type Service struct {
	Name     string
	ID       string
	Packages []string
	Exclude  []string
	Info     Info     // merged with defaults.info; title/version defaulted
	Servers  []Server // in config order
	Output   string   // absolute output file path
	Pos      diag.Pos
}

// Info is the AsyncAPI info object subset supported by the config.
type Info struct {
	Title          string   `yaml:"title"`
	Version        string   `yaml:"version"`
	Description    string   `yaml:"description"`
	TermsOfService string   `yaml:"termsOfService"`
	Contact        *Contact `yaml:"contact"`
	License        *License `yaml:"license"`
	Tags           []Tag    `yaml:"tags"`
}

// Contact is the AsyncAPI contact object.
type Contact struct {
	Name  string `yaml:"name"`
	URL   string `yaml:"url"`
	Email string `yaml:"email"`
}

// License is the AsyncAPI license object.
type License struct {
	Name string `yaml:"name"`
	URL  string `yaml:"url"`
}

// Tag is the AsyncAPI tag object.
type Tag struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

// Server is a named AsyncAPI server object.
type Server struct {
	Name            string `yaml:"-"`
	Host            string `yaml:"host"`
	Protocol        string `yaml:"protocol"`
	ProtocolVersion string `yaml:"protocolVersion"`
	Pathname        string `yaml:"pathname"`
	Title           string `yaml:"title"`
	Summary         string `yaml:"summary"`
	Description     string `yaml:"description"`
}

// Overrides are CLI flags that override config values (05-cli).
type Overrides struct {
	Prefix      string // --prefix
	Format      string // --format
	OutDir      string // --out-dir, relative to the working directory
	InfoVersion string // --info-version
}

var (
	prefixRe      = regexp.MustCompile(`^[a-z0-9]+$`)
	serviceNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	serverNameRe  = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	goIdentRe     = regexp.MustCompile(`^[\p{L}_][\p{L}\p{Nd}_]*$`)
	yamlLineRe    = regexp.MustCompile(`line (\d+)`)
)

// ReservedPrefixes may not be used as the directive prefix.
var ReservedPrefixes = []string{
	"go", "line", "export", "extern", "build", "lint", "nolint", "cgo", "embed", "noinline", "nosplit",
}

// Load reads, decodes and validates the config file at path, applying CLI
// overrides. Relative override paths are resolved against the working
// directory. The returned Config is nil when the list contains errors.
func Load(path string, ov Overrides) (*Config, diag.List) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, diag.List{diag.New(diag.ConfigNotFound, diag.Pos{}, "cannot resolve config path %q: %v", path, err)}
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		d := diag.New(diag.ConfigNotFound, diag.Pos{}, "cannot read config file %s: %v", path, unwrapPathErr(err))
		if errors.Is(err, fs.ErrNotExist) {
			d = diag.New(diag.ConfigNotFound, diag.Pos{}, "config file %s not found", path).
				WithHint("create one with `asyncapi-gen init` or pass --config")
		}
		return nil, diag.List{d}
	}
	return parse(abs, data, ov)
}

func unwrapPathErr(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

func parse(abs string, data []byte, ov Overrides) (*Config, diag.List) {
	file := filepath.Base(abs)
	p := &parser{file: file}

	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, diag.List{p.yamlErr(err)}
	}
	p.root = &root

	var raw rawConfig
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&raw); err != nil {
		if errors.Is(err, io.EOF) || len(bytes.TrimSpace(data)) == 0 {
			return nil, diag.List{diag.New(diag.ConfigVersion, diag.Pos{File: file}, "config file is empty; `version: 1` is required")}
		}
		var te *yaml.TypeError
		if errors.As(err, &te) {
			for _, msg := range te.Errors {
				p.add(diag.New(diag.ConfigInvalid, p.lineOf(msg), "%s", stripLine(msg)))
			}
			return nil, p.diags
		}
		return nil, diag.List{p.yamlErr(err)}
	}

	cfg := p.build(abs, &raw, ov)
	if p.diags.HasErrors() {
		return nil, p.diags
	}
	return cfg, p.diags
}

type parser struct {
	file  string
	root  *yaml.Node
	diags diag.List
}

func (p *parser) add(d diag.Diagnostic) { p.diags.Add(d) }

// at returns the position of the value at the given path of mapping keys
// (string) and sequence indexes (int). It falls back to the nearest existing
// ancestor, and to the file itself.
func (p *parser) at(path ...any) diag.Pos {
	n := p.root
	if n != nil && n.Kind == yaml.DocumentNode && len(n.Content) > 0 {
		n = n.Content[0]
	}
	pos := diag.Pos{File: p.file}
	if n != nil && n.Line > 0 {
		pos.Line, pos.Column = n.Line, n.Column
	}
	for _, step := range path {
		next := child(n, step)
		if next == nil {
			break
		}
		n = next
		pos.Line, pos.Column = n.Line, n.Column
	}
	return pos
}

// keyAt returns the position of a mapping key (useful for names).
func (p *parser) keyAt(path []any, key string) diag.Pos {
	n := p.root
	if n != nil && n.Kind == yaml.DocumentNode && len(n.Content) > 0 {
		n = n.Content[0]
	}
	for _, step := range path {
		if n = child(n, step); n == nil {
			return p.at(path...)
		}
	}
	if n != nil && n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == key {
				return diag.Pos{File: p.file, Line: n.Content[i].Line, Column: n.Content[i].Column}
			}
		}
	}
	return p.at(path...)
}

func child(n *yaml.Node, step any) *yaml.Node {
	if n == nil {
		return nil
	}
	switch s := step.(type) {
	case string:
		if n.Kind != yaml.MappingNode {
			return nil
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == s {
				return n.Content[i+1]
			}
		}
	case int:
		if n.Kind == yaml.SequenceNode && s >= 0 && s < len(n.Content) {
			return n.Content[s]
		}
	}
	return nil
}

func (p *parser) lineOf(msg string) diag.Pos {
	pos := diag.Pos{File: p.file}
	if m := yamlLineRe.FindStringSubmatch(msg); m != nil {
		pos.Line, _ = strconv.Atoi(m[1])
	}
	return pos
}

func (p *parser) yamlErr(err error) diag.Diagnostic {
	msg := strings.TrimPrefix(err.Error(), "yaml: ")
	return diag.New(diag.ConfigInvalid, p.lineOf(msg), "%s", stripLine(msg))
}

func stripLine(msg string) string {
	msg = strings.TrimPrefix(msg, "yaml: ")
	if i := strings.Index(msg, ": "); i >= 0 && yamlLineRe.MatchString(msg[:i]) && strings.HasPrefix(msg, "line ") {
		return msg[i+2:]
	}
	return msg
}

func (p *parser) build(abs string, raw *rawConfig, ov Overrides) *Config {
	cfg := &Config{Path: abs, Dir: filepath.Dir(abs)}

	// version.
	switch {
	case raw.Version == nil:
		p.add(diag.New(diag.ConfigVersion, diag.Pos{File: p.file}, "missing required key `version`").WithHint("add `version: 1`"))
	case *raw.Version != 1:
		p.add(diag.New(diag.ConfigVersion, p.at("version"), "unsupported config version %d; supported: 1", *raw.Version))
	}

	// prefix.
	cfg.Prefix = DefaultPrefix
	prefixPos := p.at("annotations", "prefix")
	if raw.Annotations.Prefix != nil {
		cfg.Prefix = *raw.Annotations.Prefix
	}
	if ov.Prefix != "" {
		cfg.Prefix, prefixPos = ov.Prefix, diag.Pos{}
	}
	p.checkPrefix(cfg.Prefix, prefixPos)

	// Load.
	cfg.LoadDir = p.resolve(cfg.Dir, raw.Load.Dir, ".")
	cfg.BuildTags = slices.Clone(raw.Load.Tags)

	// Output.
	cfg.Output.Dir = p.resolve(cfg.Dir, raw.Output.Dir, DefaultOutputDir)
	if ov.OutDir != "" {
		if d, err := filepath.Abs(ov.OutDir); err == nil {
			cfg.Output.Dir = d
		}
	}
	format, formatPos := raw.Output.Format, p.at("output", "format")
	if ov.Format != "" {
		format, formatPos = ov.Format, diag.Pos{}
	}
	cfg.Output.Format = Format(cmp(format, string(FormatYAML)))
	if cfg.Output.Format != FormatYAML && cfg.Output.Format != FormatJSON {
		p.add(diag.New(diag.ConfigInvalid, formatPos, "invalid output format %q; want yaml or json", format))
	}
	cfg.Output.SourceInfo = raw.Output.SourceInfo == nil || *raw.Output.SourceInfo

	// Defaults.
	cfg.ContentType = cmp(raw.Defaults.ContentType, DefaultContentType)
	defaultServers := p.servers(raw.Defaults.Servers, "defaults", "servers")

	// Schema.
	cfg.Schema.Required = RequiredPolicy(cmp(raw.Schema.Required, string(RequiredOmitempty)))
	if !slices.Contains([]RequiredPolicy{RequiredOmitempty, RequiredAll, RequiredNone}, cfg.Schema.Required) {
		p.add(diag.New(diag.ConfigInvalid, p.at("schema", "required"), "invalid schema.required %q; want omitempty, all or none", raw.Schema.Required))
	}
	cfg.Schema.NullableCollections = raw.Schema.NullableCollections
	cfg.Schema.Enums = raw.Schema.Enums == nil || *raw.Schema.Enums
	cfg.Schema.Decimal = DecimalMode(cmp(raw.Schema.Decimal, string(DecimalString)))
	if cfg.Schema.Decimal != DecimalString && cfg.Schema.Decimal != DecimalNumber {
		p.add(diag.New(diag.ConfigInvalid, p.at("schema", "decimal"), "invalid schema.decimal %q; want string or number", raw.Schema.Decimal))
	}
	cfg.Schema.TypeOverrides = p.typeOverrides(&raw.Schema.TypeOverrides)

	// Services.
	if len(raw.Services) == 0 {
		p.add(diag.New(diag.ConfigInvalid, p.at("services"), "at least one service is required in `services`"))
	}
	seen := map[string]bool{}
	outputs := map[string]string{}
	for i, rs := range raw.Services {
		s := Service{
			Name:     rs.Name,
			ID:       rs.ID,
			Packages: slices.Clone(rs.Packages),
			Exclude:  slices.Clone(rs.Exclude),
			Pos:      p.at("services", i),
		}
		switch {
		case rs.Name == "":
			p.add(diag.New(diag.ServiceNameInvalid, s.Pos, "service #%d has no name", i+1))
		case !serviceNameRe.MatchString(rs.Name):
			p.add(diag.New(diag.ServiceNameInvalid, p.at("services", i, "name"), "invalid service name %q; must match [a-z0-9][a-z0-9_-]*", rs.Name))
		case seen[rs.Name]:
			p.add(diag.New(diag.ServiceNameInvalid, p.at("services", i, "name"), "duplicate service name %q", rs.Name))
		}
		seen[rs.Name] = true
		if len(rs.Packages) == 0 {
			p.add(diag.New(diag.ConfigInvalid, s.Pos, "service %q has no `packages`", rs.Name).WithService(rs.Name))
		}

		s.Info = mergeInfo(raw.Defaults.Info, rs.Info)
		s.Info.Title = cmp(s.Info.Title, rs.Name)
		s.Info.Version = cmp(ov.InfoVersion, s.Info.Version, DefaultInfoVersion)

		if rs.Servers != nil {
			s.Servers = p.servers(*rs.Servers, "services", i, "servers")
		} else {
			s.Servers = slices.Clone(defaultServers)
		}

		if rs.Output != "" {
			s.Output = p.resolve(cfg.Dir, rs.Output, "")
		} else if rs.Name != "" {
			s.Output = filepath.Join(cfg.Output.Dir, rs.Name+"."+cfg.Output.Format.Ext())
		}
		if s.Output != "" {
			if other, ok := outputs[s.Output]; ok {
				p.add(diag.New(diag.OutputPathCollision, s.Pos, "services %q and %q write to the same file %s", other, rs.Name, p.rel(cfg.Dir, s.Output)))
			}
			outputs[s.Output] = rs.Name
		}
		cfg.Services = append(cfg.Services, s)
	}
	return cfg
}

func (p *parser) checkPrefix(prefix string, pos diag.Pos) {
	switch {
	case !prefixRe.MatchString(prefix):
		p.add(diag.New(diag.PrefixInvalid, pos, "invalid directive prefix %q; must match [a-z0-9]+", prefix).
			WithHint("Go only hides //name: comments from godoc when name is lowercase letters and digits"))
	case slices.Contains(ReservedPrefixes, prefix):
		p.add(diag.New(diag.PrefixReserved, pos, "directive prefix %q is reserved by the Go toolchain or linters", prefix))
	}
}

func (p *parser) servers(rs rawServers, path ...any) []Server {
	var out []Server
	for _, s := range rs {
		pos := p.keyAt(path, s.Name)
		if !serverNameRe.MatchString(s.Name) {
			p.add(diag.New(diag.ConfigInvalid, pos, "invalid server name %q; must match [A-Za-z0-9_-]+", s.Name))
		}
		if s.Host == "" {
			p.add(diag.New(diag.ConfigInvalid, pos, "server %q: `host` is required", s.Name))
		}
		if s.Protocol == "" {
			p.add(diag.New(diag.ConfigInvalid, pos, "server %q: `protocol` is required", s.Name))
		}
		for _, k := range s.unknown {
			p.add(diag.New(diag.ConfigInvalid, diag.Pos{File: p.file, Line: k.Line, Column: k.Column}, "unknown key %q in server %q", k.Value, s.Name))
		}
		out = append(out, s.Server)
	}
	return out
}

func (p *parser) typeOverrides(n *yaml.Node) []TypeOverride {
	if n.Kind == 0 {
		return nil
	}
	if n.Kind != yaml.MappingNode {
		p.add(diag.New(diag.ConfigInvalid, diag.Pos{File: p.file, Line: n.Line, Column: n.Column}, "schema.typeOverrides must be a mapping"))
		return nil
	}
	var out []TypeOverride
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		pos := diag.Pos{File: p.file, Line: k.Line, Column: k.Column}
		ip, name, ok := splitTypeKey(k.Value)
		if !ok {
			p.add(diag.New(diag.TypeOverrideKeyInvalid, pos, "invalid typeOverrides key %q; want <importpath>.<TypeName>", k.Value).
				WithHint("for example github.com/google/uuid.UUID"))
			continue
		}
		if v.Kind != yaml.MappingNode {
			p.add(diag.New(diag.ConfigInvalid, diag.Pos{File: p.file, Line: v.Line, Column: v.Column}, "typeOverrides[%q] must be a schema object", k.Value))
			continue
		}
		out = append(out, TypeOverride{Key: k.Value, ImportPath: ip, TypeName: name, Schema: v})
	}
	slices.SortFunc(out, func(a, b TypeOverride) int { return strings.Compare(a.Key, b.Key) })
	return out
}

// splitTypeKey splits "<importpath>.<TypeName>"; the type name follows the
// last dot after the last slash.
func splitTypeKey(key string) (importPath, name string, ok bool) {
	slash := strings.LastIndex(key, "/")
	dot := strings.LastIndex(key, ".")
	if dot <= slash || dot <= 0 {
		return "", "", false
	}
	importPath, name = key[:dot], key[dot+1:]
	if importPath == "" || !goIdentRe.MatchString(name) || strings.ContainsAny(importPath, " \t") {
		return "", "", false
	}
	return importPath, name, true
}

// resolve makes p absolute relative to base; empty p uses def (empty def
// returns "").
func (p *parser) resolve(base, path, def string) string {
	if path == "" {
		path = def
	}
	if path == "" {
		return ""
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(base, filepath.FromSlash(path))
}

func (p *parser) rel(base, path string) string {
	if r, err := filepath.Rel(base, path); err == nil {
		return filepath.ToSlash(r)
	}
	return path
}

// mergeInfo merges service info over defaults, per key.
func mergeInfo(def, svc Info) Info {
	out := def
	out.Title = cmp(svc.Title, def.Title)
	out.Version = cmp(svc.Version, def.Version)
	out.Description = cmp(svc.Description, def.Description)
	out.TermsOfService = cmp(svc.TermsOfService, def.TermsOfService)
	if svc.Contact != nil {
		out.Contact = svc.Contact
	}
	if svc.License != nil {
		out.License = svc.License
	}
	if svc.Tags != nil {
		out.Tags = svc.Tags
	}
	return out
}

// cmp returns the first non-empty string.
func cmp(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// Rel returns path relative to the config directory with forward slashes,
// for messages and diagnostics.
func (c *Config) Rel(path string) string {
	if r, err := filepath.Rel(c.Dir, path); err == nil {
		return filepath.ToSlash(r)
	}
	return path
}

// Service returns the service with the given name.
func (c *Config) Service(name string) (Service, bool) {
	i := slices.IndexFunc(c.Services, func(s Service) bool { return s.Name == name })
	if i < 0 {
		return Service{}, false
	}
	return c.Services[i], true
}

// Select returns the services with the given names, in config order; no
// names selects all. Unknown names are returned separately.
func (c *Config) Select(names []string) (selected []Service, unknown []string) {
	if len(names) == 0 {
		return slices.Clone(c.Services), nil
	}
	for _, n := range names {
		if _, ok := c.Service(n); !ok {
			unknown = append(unknown, n)
		}
	}
	for _, s := range c.Services {
		if slices.Contains(names, s.Name) {
			selected = append(selected, s)
		}
	}
	return selected, unknown
}

func (s Service) String() string { return fmt.Sprintf("service %q", s.Name) }
