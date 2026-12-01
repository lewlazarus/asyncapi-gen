package generate_test

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/lewlazarus/asyncapi-gen/internal/config"
	"github.com/lewlazarus/asyncapi-gen/internal/generate"
)

var update = flag.Bool("update", false, "rewrite testdata/golden/*/expected")

// TestGolden runs every case of testdata/golden (normative examples): the
// generated documents must equal expected/ byte for byte, twice in a row,
// with no diagnostics.
func TestGolden(t *testing.T) {
	cases, _ := filepath.Glob("../../testdata/golden/*/input/" + config.FileName)
	if len(cases) == 0 {
		t.Fatal("no golden cases")
	}
	for _, cfgPath := range cases {
		caseDir := filepath.Dir(filepath.Dir(cfgPath))
		t.Run(filepath.Base(caseDir), func(t *testing.T) {
			cfg, ds := config.Load(cfgPath, config.Overrides{})
			if cfg == nil {
				t.Fatalf("config: %v", ds)
			}
			results, ds := generate.Run(cfg, cfg.Services)
			if len(ds) != 0 {
				t.Fatalf("diagnostics:\n%v", ds)
			}
			if len(results) != len(cfg.Services) {
				t.Fatalf("got %d documents for %d services", len(results), len(cfg.Services))
			}
			again, _ := generate.Run(cfg, cfg.Services)
			for i, r := range results {
				if !bytes.Equal(r.Content, again[i].Content) {
					t.Errorf("%s: non-deterministic output", r.Service)
				}
				want := filepath.Join(caseDir, "expected", filepath.Base(r.Path))
				if *update {
					if err := os.WriteFile(want, r.Content, 0o644); err != nil {
						t.Fatal(err)
					}
					continue
				}
				exp, err := os.ReadFile(want)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(r.Content, exp) {
					t.Errorf("%s differs from %s\n--- got\n%s", r.Service, want, r.Content)
				}
			}
		})
	}
}
