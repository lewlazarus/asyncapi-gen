package main

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/rogpeppe/go-internal/testscript"

	"github.com/lewlazarus/asyncapi-gen/internal/diag"
)

func TestMain(m *testing.M) {
	testscript.Main(m, map[string]func(){
		"asyncapi-gen": func() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) },
	})
}

// TestScripts runs the CLI scenarios in testdata/script (D12).
func TestScripts(t *testing.T) {
	testscript.Run(t, testscript.Params{
		Dir:                 "testdata/script",
		RequireExplicitExec: true,
		Setup: func(env *testscript.Env) error {
			// go/packages runs the go command, which needs a cache and
			// module directories; reuse the real ones for speed.
			for _, k := range []string{"GOCACHE", "GOMODCACHE", "GOPATH", "GOROOT"} {
				env.Setenv(k, goEnv(t, k))
			}
			env.Setenv("GOFLAGS", "-mod=mod")
			env.Setenv("GOTOOLCHAIN", "local")
			return nil
		},
	})
}

func goEnv(t *testing.T, key string) string {
	out, err := exec.Command("go", "env", key).Output()
	if err != nil {
		t.Fatalf("go env %s: %v", key, err)
	}
	return strings.TrimSpace(string(out))
}

func TestRun_ExitCodes(t *testing.T) {
	tests := []struct {
		args []string
		code int
		out  string
	}{
		{nil, exitUsage, "Usage:"},
		{[]string{"bogus"}, exitUsage, `unknown command "bogus"`},
		{[]string{"--diagnostics", "xml", "version"}, exitUsage, "invalid --diagnostics"},
		{[]string{"--nope"}, exitUsage, "flag provided but not defined"},
		{[]string{"-h"}, exitOK, "Usage:"},
		{[]string{"validate"}, exitUsage, "at least one file"},
		{[]string{"generate", "extra"}, exitUsage, "unexpected arguments"},
	}
	for _, tt := range tests {
		var stdout, stderr bytes.Buffer
		code := run(tt.args, &stdout, &stderr)
		if code != tt.code {
			t.Errorf("run(%q) = %d, want %d\nstderr: %s", tt.args, code, tt.code, stderr.String())
		}
		if !strings.Contains(stdout.String()+stderr.String(), tt.out) {
			t.Errorf("run(%q) output %q does not contain %q", tt.args, stdout.String()+stderr.String(), tt.out)
		}
	}
}

func TestInternalIfBug(t *testing.T) {
	bug := diag.List{diag.New(diag.DocumentInvalid, diag.Pos{}, "x")}
	user := diag.List{diag.New(diag.ExampleInvalid, diag.Pos{}, "x")}
	if internalIfBug(bug, exitDiagnostics) != exitInternal || internalIfBug(user, exitDiagnostics) != exitDiagnostics {
		t.Error("AG5001 must map to exit code 4, other errors keep their code")
	}
	if got := limitLines("a\nb\nc\n", 2); got != "a\nb\n... diff truncated (2 more lines)\n" {
		t.Errorf("limitLines = %q", got)
	}
}
