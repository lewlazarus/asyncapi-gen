package build_test

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rogpeppe/go-internal/txtar"

	"github.com/lewlazarus/asyncapi-gen/internal/config"
	"github.com/lewlazarus/asyncapi-gen/internal/generate"
)

var update = flag.Bool("update", false, "rewrite the want sections of testdata/*.txtar")

// TestBuild runs testdata/*.txtar: a project (module + asyncapi-gen.yaml)
// and a "want" section with every generated document followed by the
// diagnostics.
func TestBuild(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.txtar")
	if len(files) == 0 {
		t.Fatal("no cases")
	}
	for _, file := range files {
		t.Run(strings.TrimSuffix(filepath.Base(file), ".txtar"), func(t *testing.T) {
			ar, err := txtar.ParseFile(file)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			want := -1
			for i, f := range ar.Files {
				if f.Name == "want" {
					want = i
					continue
				}
				p := filepath.Join(dir, f.Name)
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, f.Data, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			cfg, ds := config.Load(filepath.Join(dir, config.FileName), config.Overrides{})
			var got bytes.Buffer
			if cfg != nil {
				results, rds := generate.Run(cfg, cfg.Services)
				ds = rds
				for _, r := range results {
					fmt.Fprintf(&got, "=== %s\n%s", cfg.Rel(r.Path), r.Content)
				}
			}
			ds.Sort()
			if len(ds) > 0 {
				fmt.Fprintf(&got, "=== diagnostics\n")
				for _, d := range ds {
					fmt.Fprintln(&got, d.String())
				}
			}
			if *update {
				if want < 0 {
					ar.Files = append(ar.Files, txtar.File{Name: "want"})
					want = len(ar.Files) - 1
				}
				ar.Files[want].Data = got.Bytes()
				if err := os.WriteFile(file, txtar.Format(ar), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			if want < 0 {
				t.Fatal("no want section; run with -update")
			}
			if !bytes.Equal(got.Bytes(), ar.Files[want].Data) {
				t.Errorf("mismatch (run with -update)\n--- got\n%s", got.Bytes())
			}
		})
	}
}
