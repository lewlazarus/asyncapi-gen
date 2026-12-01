package schema_test

import (
	"bytes"
	"flag"
	"go/types"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rogpeppe/go-internal/txtar"
	"go.yaml.in/yaml/v3"

	"github.com/lewlazarus/asyncapi-gen/internal/binding/nats"
	"github.com/lewlazarus/asyncapi-gen/internal/config"
	"github.com/lewlazarus/asyncapi-gen/internal/diag"
	"github.com/lewlazarus/asyncapi-gen/internal/directive"
	"github.com/lewlazarus/asyncapi-gen/internal/loader"
	"github.com/lewlazarus/asyncapi-gen/internal/model"
	"github.com/lewlazarus/asyncapi-gen/internal/render"
	"github.com/lewlazarus/asyncapi-gen/internal/resolve"
	"github.com/lewlazarus/asyncapi-gen/internal/schema"
)

var update = flag.Bool("update", false, "rewrite the want sections of testdata/*.txtar")

const defaultConfig = `version: 1
services:
  - name: s
    packages: ["./m"]
`

// TestSchemas runs the cases in testdata/*.txtar. Each archive holds a Go
// module, an optional asyncapi-gen.yaml, a "payloads" file listing type names
// of package ./m to map as message payloads (one per line), and a "want"
// file with the rendered payloads, components and diagnostics.
func TestSchemas(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.txtar")
	if len(files) == 0 {
		t.Fatal("no test cases")
	}
	for _, file := range files {
		t.Run(strings.TrimSuffix(filepath.Base(file), ".txtar"), func(t *testing.T) {
			ar, err := txtar.ParseFile(file)
			if err != nil {
				t.Fatal(err)
			}
			got := run(t, ar)
			if again := run(t, ar); !bytes.Equal(got, again) {
				t.Fatalf("non-deterministic output:\n%s\n---\n%s", got, again)
			}
			wantIdx := -1
			for i, f := range ar.Files {
				if f.Name == "want" {
					wantIdx = i
				}
			}
			if *update {
				if wantIdx < 0 {
					ar.Files = append(ar.Files, txtar.File{Name: "want"})
					wantIdx = len(ar.Files) - 1
				}
				ar.Files[wantIdx].Data = got
				if err := os.WriteFile(file, txtar.Format(ar), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			if wantIdx < 0 {
				t.Fatal("no want section; run with -update")
			}
			if want := ar.Files[wantIdx].Data; !bytes.Equal(got, want) {
				t.Errorf("mismatch (run with -update to accept)\n--- got\n%s\n--- want\n%s", got, want)
			}
		})
	}
}

func run(t *testing.T, ar *txtar.Archive) []byte {
	dir := t.TempDir()
	var payloads []string
	cfgText := defaultConfig
	for _, f := range ar.Files {
		switch f.Name {
		case "want":
			continue
		case "payloads":
			for line := range strings.SplitSeq(string(f.Data), "\n") {
				if line = strings.TrimSpace(line); line != "" {
					payloads = append(payloads, line)
				}
			}
			continue
		case config.FileName:
			cfgText = string(f.Data)
		}
		path := filepath.Join(dir, f.Name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, f.Data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(cfgText), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, ds := config.Load(filepath.Join(dir, config.FileName), config.Overrides{})
	if cfg == nil {
		t.Fatalf("config: %v", ds)
	}
	prog, ds := loader.Load(cfg, directive.NewRegistry(append(directive.CoreSpecs(), nats.Directives()...)...))
	if prog == nil {
		t.Fatalf("load: %v", ds)
	}
	pkg := prog.Service("s").Packages[0]
	m := schema.New(prog, resolve.New(prog))

	out := &yaml.Node{Kind: yaml.MappingNode}
	pl := &yaml.Node{Kind: yaml.MappingNode}
	hd := &yaml.Node{Kind: yaml.MappingNode}
	var payloadSchemas []*model.Schema
	var payloadNames []string
	var headers []*model.Schema
	for _, name := range payloads {
		typeName, ok := pkg.Types.Scope().Lookup(name).(*types.TypeName)
		if !ok {
			t.Fatalf("payload %s not found", name)
		}
		payloadSchemas = append(payloadSchemas, m.Payload(typeName, diag.Pos{}))
		payloadNames = append(payloadNames, name)
		if h := m.Headers(typeName); h != nil {
			headers = append(headers, h)
			hd.Content = append(hd.Content, scalar(name+" (headers)"), nil) // filled after Finalize
		}
		if ex, _ := m.MessageExamples(typeName); len(ex) > 0 {
			seq := &yaml.Node{Kind: yaml.SequenceNode}
			for _, e := range ex {
				seq.Content = append(seq.Content, render.JSON(e))
			}
			hd.Content = append(hd.Content, scalar(name+" (message examples)"), seq)
		}
	}
	comps := &yaml.Node{Kind: yaml.MappingNode}
	finalized := m.Finalize() // names components; render payload $refs afterwards
	for i, ps := range payloadSchemas {
		pl.Content = append(pl.Content, scalar(payloadNames[i]), render.Schema(ps))
	}
	for i, j := 1, 0; i < len(hd.Content); i += 2 {
		if hd.Content[i] == nil {
			hd.Content[i] = render.Schema(headers[j])
			j++
		}
	}
	for _, c := range finalized {
		comps.Content = append(comps.Content, scalar(c.Name), render.Schema(c.Schema))
	}
	all := append(append(diag.List{}, prog.Diagnostics()...), m.Diagnostics()...)
	all.Sort()
	dg := &yaml.Node{Kind: yaml.SequenceNode}
	for _, d := range all {
		dg.Content = append(dg.Content, scalar(d.Pos.String()+": "+d.Severity.String()+" "+string(d.Code)+": "+d.Message))
	}
	out.Content = append(out.Content, scalar("payloads"), pl)
	if len(hd.Content) > 0 {
		out.Content = append(out.Content, scalar("messages"), hd)
	}
	out.Content = append(out.Content, scalar("components"), comps)
	if len(dg.Content) > 0 {
		out.Content = append(out.Content, scalar("diagnostics"), dg)
	}
	b, err := render.YAML(out)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func scalar(s string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s} }
