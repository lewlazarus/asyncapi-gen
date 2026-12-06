package main

import (
	"bytes"

	"github.com/rogpeppe/go-internal/diff"

	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/lewlazarus/asyncapi-gen/internal/config"
	"github.com/lewlazarus/asyncapi-gen/internal/diag"
	"github.com/lewlazarus/asyncapi-gen/internal/generate"
	validatepkg "github.com/lewlazarus/asyncapi-gen/internal/validate"
)

// Exit codes (05-cli).
const (
	exitOK          = 0
	exitDifferences = 1 // check found differences / validate found invalid documents
	exitDiagnostics = 2 // error diagnostics
	exitUsage       = 3
	exitInternal    = 4
)

// Set by release builds: -ldflags "-X main.version=... -X main.commit=...".
var version, commit string

// asyncAPIVersion is the only AsyncAPI version produced (D5).
const asyncAPIVersion = "3.0.0"

const usage = `Usage: asyncapi-gen [global flags] <command> [flags] [args]

Commands:
  generate    generate AsyncAPI documents and write them
  check       verify that generated documents on disk are up to date
  validate    validate AsyncAPI 3.0.0 files against the official schema
  init        write a starter asyncapi-gen.yaml
  version     print version information

Global flags:
  -c, --config <path>          config file (default ./asyncapi-gen.yaml)
      --diagnostics text|json  diagnostic output format (default text)
      --strict                 treat warnings as errors
      --max-diagnostics <n>    print at most n diagnostics (default 100)

Run 'asyncapi-gen <command> -h' for command flags.
`

// globals are the global flags (05-cli).
type globals struct {
	config         string
	diagnostics    string
	strict         bool
	maxDiagnostics int
}

// app carries the I/O streams and global flags of one invocation.
type app struct {
	stdout, stderr io.Writer
	g              globals
}

// errUsage marks an error that has already been reported as a usage error.
var errUsage = errors.New("usage error")

// run is the CLI entry point.
func run(args []string, stdout, stderr io.Writer) int {
	a := &app{stdout: stdout, stderr: stderr}

	fs := newFlagSet("asyncapi-gen", stderr, usage)
	fs.StringVar(&a.g.config, "config", config.FileName, "")
	fs.StringVar(&a.g.config, "c", config.FileName, "")
	fs.StringVar(&a.g.diagnostics, "diagnostics", "text", "")
	fs.BoolVar(&a.g.strict, "strict", false, "")
	fs.IntVar(&a.g.maxDiagnostics, "max-diagnostics", 100, "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if a.g.diagnostics != "text" && a.g.diagnostics != "json" {
		fmt.Fprintf(stderr, "invalid --diagnostics %q: want text or json\n", a.g.diagnostics)
		return exitUsage
	}

	rest := fs.Args()
	if len(rest) == 0 {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	cmd, cmdArgs := rest[0], rest[1:]

	var commands = map[string]func([]string) int{
		"generate": a.generate,
		"check":    a.check,
		"validate": a.validate,
		"init":     a.init,
		"version":  a.version,
		"help": func([]string) int {
			fmt.Fprint(stdout, usage)
			return exitOK
		},
	}
	f, ok := commands[cmd]
	if !ok {
		fmt.Fprintf(stderr, "unknown command %q\n\n%s", cmd, usage)
		return exitUsage
	}
	return f(cmdArgs)
}

// newFlagSet returns a FlagSet that prints the given usage text and reports
// errors instead of exiting.
func newFlagSet(name string, stderr io.Writer, usageText string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usageText) }
	return fs
}

// multiFlag is a repeatable string flag.
type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

// genFlags are the flags shared by generate and check (05-cli).
type genFlags struct {
	services multiFlag
	ov       config.Overrides
	stdout   bool
}

const generateUsage = `Usage: asyncapi-gen generate [flags]

Flags:
  -s, --service <name>      only generate this service (repeatable; default all)
      --prefix <p>          override annotations.prefix
      --format yaml|json    override output.format
      --out-dir <dir>       override output.dir
      --info-version <v>    override info.version of all documents
      --stdout              write to stdout instead of files (exactly one service)
`

const checkUsage = `Usage: asyncapi-gen check [flags]

Flags:
  -s, --service <name>      only check this service (repeatable; default all)
      --prefix <p>          override annotations.prefix
      --format yaml|json    override output.format
      --out-dir <dir>       override output.dir
      --info-version <v>    override info.version of all documents
`

func parseGenFlags(name string, args []string, stderr io.Writer, withStdout bool) (*genFlags, error) {
	u := checkUsage
	if withStdout {
		u = generateUsage
	}
	fs := newFlagSet(name, stderr, u)
	var gf genFlags
	fs.Var(&gf.services, "service", "")
	fs.Var(&gf.services, "s", "")
	fs.StringVar(&gf.ov.Prefix, "prefix", "", "")
	fs.StringVar(&gf.ov.Format, "format", "", "")
	fs.StringVar(&gf.ov.OutDir, "out-dir", "", "")
	fs.StringVar(&gf.ov.InfoVersion, "info-version", "", "")
	if withStdout {
		fs.BoolVar(&gf.stdout, "stdout", false, "")
	}
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "%s: unexpected arguments: %s\n", name, strings.Join(fs.Args(), " "))
		return nil, errUsage
	}
	return &gf, nil
}

func flagExit(err error) int {
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	return exitUsage
}

// loadConfig loads the config and selects services. It returns nil and an
// exit code when the command must stop.
func (a *app) loadConfig(gf *genFlags) (*config.Config, []config.Service, int) {
	cfg, ds := config.Load(a.g.config, gf.ov)
	if code := a.report(ds); code != exitOK {
		return nil, nil, code
	}
	selected, unknown := cfg.Select(gf.services)
	if len(unknown) > 0 {
		fmt.Fprintf(a.stderr, "unknown service(s): %s\n", strings.Join(unknown, ", "))
		return nil, nil, exitUsage
	}
	return cfg, selected, exitOK
}

// report prints diagnostics and returns exitDiagnostics if any is an error.
func (a *app) report(ds diag.List) int {
	if a.g.strict {
		ds.Strict()
	}
	ds.Sort()
	var err error
	if a.g.diagnostics == "json" {
		if len(ds) > 0 {
			err = ds.WriteJSON(a.stderr, a.g.maxDiagnostics)
		}
	} else {
		err = ds.WriteText(a.stderr, a.g.maxDiagnostics)
	}
	if err != nil {
		return exitInternal
	}
	if ds.HasErrors() {
		return exitDiagnostics
	}
	return exitOK
}

func (a *app) generate(args []string) int {
	gf, err := parseGenFlags("generate", args, a.stderr, true)
	if err != nil {
		return flagExit(err)
	}
	cfg, selected, code := a.loadConfig(gf)
	if code != exitOK {
		return code
	}
	if gf.stdout && len(selected) != 1 {
		fmt.Fprintf(a.stderr, "generate: --stdout requires exactly one service (got %d); use --service\n", len(selected))
		return exitUsage
	}
	results, ds := generate.Run(cfg, selected)
	if code := a.report(ds); code != exitOK { // nothing is written
		return internalIfBug(ds, code)
	}
	if gf.stdout {
		if _, err := a.stdout.Write(results[0].Content); err != nil {
			return exitInternal
		}
		return exitOK
	}
	var writeErrs diag.List
	for _, r := range results {
		changed, err := writeFile(r.Path, r.Content)
		rel := cfg.Rel(r.Path)
		switch {
		case err != nil:
			writeErrs.Add(diag.New(diag.OutputWrite, diag.Pos{}, "cannot write %s: %v", rel, err).WithService(r.Service))
		case changed:
			fmt.Fprintf(a.stderr, "wrote %s\n", rel)
		default:
			fmt.Fprintf(a.stderr, "unchanged %s\n", rel)
		}
	}
	if len(writeErrs) > 0 {
		a.report(writeErrs)
		return exitInternal
	}
	return exitOK
}

// writeFile writes content atomically (temp file + rename) unless the file
// already has exactly this content. It reports whether it wrote.
func writeFile(path string, content []byte) (bool, error) {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, content) {
		return false, nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp*")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	return true, os.Rename(tmp.Name(), path)
}

func (a *app) check(args []string) int {
	gf, err := parseGenFlags("check", args, a.stderr, false)
	if err != nil {
		return flagExit(err)
	}
	cfg, selected, code := a.loadConfig(gf)
	if code != exitOK {
		return code
	}
	results, ds := generate.Run(cfg, selected)
	if code := a.report(ds); code != exitOK {
		return internalIfBug(ds, code)
	}
	var problems diag.List
	for _, r := range results {
		rel := cfg.Rel(r.Path)
		old, err := os.ReadFile(r.Path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			problems.Add(diag.New(diag.CheckMissing, diag.Pos{File: rel}, "%s is missing", rel).
				WithService(r.Service).WithHint("run `asyncapi-gen generate`"))
		case err != nil:
			problems.Add(diag.New(diag.CheckMissing, diag.Pos{File: rel}, "cannot read %s: %v", rel, err).WithService(r.Service))
		case !bytes.Equal(old, r.Content):
			problems.Add(diag.New(diag.CheckOutOfDate, diag.Pos{File: rel}, "%s is out of date", rel).
				WithService(r.Service).WithHint("run `asyncapi-gen generate`"))
			fmt.Fprint(a.stdout, limitLines(string(diff.Diff(rel+" (on disk)", old, rel+" (generated)", r.Content)), maxDiffLines))
		default:
			fmt.Fprintf(a.stderr, "up to date %s\n", rel)
		}
	}
	if len(problems) > 0 {
		a.report(problems)
		return exitDifferences
	}
	return exitOK
}

// maxDiffLines limits the diff printed per file.
const maxDiffLines = 200

func limitLines(s string, n int) string {
	lines := strings.SplitAfter(s, "\n")
	if len(lines) <= n {
		return s
	}
	return strings.Join(lines[:n], "") + fmt.Sprintf("... diff truncated (%d more lines)\n", len(lines)-n)
}

// internalIfBug turns the exit code into exitInternal when a generated
// document failed AsyncAPI validation (AG5001 is a bug, 05-cli).
func internalIfBug(ds diag.List, code int) int {
	for _, d := range ds {
		if d.Code == diag.DocumentInvalid {
			return exitInternal
		}
	}
	return code
}

func unwrapPath(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

func (a *app) validate(args []string) int {
	flags := newFlagSet("validate", a.stderr, "Usage: asyncapi-gen validate <file>...\n")
	if err := flags.Parse(args); err != nil {
		return flagExit(err)
	}
	if flags.NArg() == 0 {
		fmt.Fprint(a.stderr, "validate: at least one file is required\n")
		return exitUsage
	}
	var invalid diag.List
	for _, file := range flags.Args() {
		bad := func(format string, args ...any) diag.Diagnostic {
			return diag.New(diag.ValidateInvalid, diag.Pos{File: file}, format, args...)
		}
		data, err := os.ReadFile(file)
		if errors.Is(err, fs.ErrNotExist) {
			// The OS error text differs between platforms; keep the message stable.
			invalid.Add(bad("file not found"))
			continue
		}
		if err != nil {
			invalid.Add(bad("cannot read: %v", unwrapPath(err)))
			continue
		}
		value, _, err := validatepkg.Parse(data)
		if err != nil {
			invalid.Add(bad("cannot parse: %v", err))
			continue
		}
		problems, err := validatepkg.Document(value)
		if err != nil {
			fmt.Fprintf(a.stderr, "validate: %v\n", err)
			return exitInternal
		}
		if len(problems) > 0 {
			invalid.Add(bad("not a valid AsyncAPI %s document", asyncAPIVersion).WithHint("%s", strings.Join(problems, "\n\t      ")))
			continue
		}
		fmt.Fprintf(a.stderr, "valid %s\n", file)
	}
	if len(invalid) > 0 {
		a.report(invalid)
		return exitDifferences
	}
	return exitOK
}

func (a *app) version(args []string) int {
	fs := newFlagSet("version", a.stderr, "Usage: asyncapi-gen version\n")
	if err := fs.Parse(args); err != nil {
		return flagExit(err)
	}
	version, commit := version, commit
	if bi, ok := debug.ReadBuildInfo(); ok {
		if version == "" && bi.Main.Version != "" {
			version = bi.Main.Version // go install module@version
		}
		for _, s := range bi.Settings {
			if s.Key == "vcs.revision" && commit == "" {
				commit = s.Value
			}
		}
	}
	if version == "" {
		version = "(devel)"
	}
	fmt.Fprintf(a.stdout, "asyncapi-gen %s\n", version)
	if commit != "" {
		fmt.Fprintf(a.stdout, "commit: %s\n", commit)
	}
	fmt.Fprintf(a.stdout, "go: %s\n", runtime.Version())
	fmt.Fprintf(a.stdout, "asyncapi: %s\n", asyncAPIVersion)
	return exitOK
}
