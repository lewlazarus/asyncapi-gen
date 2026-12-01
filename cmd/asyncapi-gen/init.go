package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"

	"golang.org/x/tools/go/packages"
)

const initUsage = `Usage: asyncapi-gen init

Writes a starter asyncapi-gen.yaml (or the file given by --config) with one
service per main package under ./cmd/* or ./services/*. An existing file is
never overwritten.
`

// initService is one detected service.
type initService struct {
	name, pattern string
}

// init writes a starter config (05-cli `init`).
func (a *app) init(args []string) int {
	flags := newFlagSet("init", a.stderr, initUsage)
	if err := flags.Parse(args); err != nil {
		return flagExit(err)
	}
	if flags.NArg() > 0 {
		fmt.Fprintf(a.stderr, "init: unexpected arguments: %s\n", strings.Join(flags.Args(), " "))
		return exitUsage
	}
	if _, err := os.Stat(a.g.config); err == nil {
		fmt.Fprintf(a.stderr, "init: %s already exists; not overwriting it\n", a.g.config)
		return exitUsage
	} else if !errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(a.stderr, "init: %v\n", err)
		return exitInternal
	}

	services, err := detectServices()
	if err != nil {
		fmt.Fprintf(a.stderr, "init: listing packages: %v\n", err)
		return exitInternal
	}
	if err := os.WriteFile(a.g.config, []byte(starterConfig(services)), 0o644); err != nil {
		fmt.Fprintf(a.stderr, "init: %v\n", err)
		return exitInternal
	}
	fmt.Fprintf(a.stderr, "wrote %s with %d service(s)\n", a.g.config, len(services))
	fmt.Fprintf(a.stderr, "next: annotate your code, then run `asyncapi-gen generate`\n")
	return exitOK
}

// detectServices finds main packages under ./cmd/* and ./services/* of the
// module in the working directory.
func detectServices() ([]initService, error) {
	pkgs, err := packages.Load(&packages.Config{Mode: packages.NeedName | packages.NeedModule}, "./...")
	if err != nil {
		return nil, err
	}
	var out []initService
	seen := map[string]int{}
	for _, p := range pkgs {
		if p.Name != "main" || p.Module == nil {
			continue
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(p.PkgPath, p.Module.Path), "/")
		parts := strings.Split(rel, "/")
		if len(parts) < 2 || (parts[0] != "cmd" && parts[0] != "services") {
			continue
		}
		dir := path.Join(parts[0], parts[1])
		name := serviceName(parts[1])
		if slices.ContainsFunc(out, func(s initService) bool { return s.pattern == "./"+dir+"/..." }) {
			continue
		}
		if n := seen[name]; n > 0 {
			seen[name]++
			name = fmt.Sprintf("%s-%d", name, n+1)
		} else {
			seen[name] = 1
		}
		out = append(out, initService{name: name, pattern: "./" + dir + "/..."})
	}
	slices.SortFunc(out, func(a, b initService) int { return strings.Compare(a.name, b.name) })
	return out, nil
}

// serviceName turns a directory name into a valid service name
// ([a-z0-9][a-z0-9_-]*).
func serviceName(dir string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(dir) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	name := strings.TrimLeft(b.String(), "_-")
	if name == "" {
		name = "service"
	}
	return name
}

func starterConfig(services []initService) string {
	var b strings.Builder
	b.WriteString(`# asyncapi-gen configuration. Reference: docs/spec/04-config.md
version: 1

# Directive prefix: //asyncapi:operation, //asyncapi:message, ...
# annotations:
#   prefix: asyncapi

# output:
#   dir: docs/asyncapi        # one <service>.yaml per service
#   format: yaml              # or json

defaults:
  servers:
    local:
      host: localhost:4222
      protocol: nats
      description: Local development NATS server

# schema:
#   required: omitempty       # omitempty | all | none
#   decimal: string           # shopspring/decimal: string | number
#   typeOverrides:
#     github.com/acme/money.Amount: { type: string }

services:
`)
	if len(services) == 0 {
		b.WriteString(`  # No main packages found under ./cmd/* or ./services/*; adjust as needed.
  - name: app
    packages: ["./..."]
`)
		return b.String()
	}
	b.WriteString("  # Patterns list the packages that contain the service's annotated\n")
	b.WriteString("  # operations (go list patterns, relative to this file).\n")
	for _, s := range services {
		fmt.Fprintf(&b, "  - name: %s\n    packages: [%q]\n    info:\n      title: %s\n      version: 0.1.0\n", s.name, s.pattern, s.name)
	}
	return b.String()
}
