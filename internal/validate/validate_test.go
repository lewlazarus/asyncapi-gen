package validate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDocument_GoldenValid(t *testing.T) {
	files, _ := filepath.Glob("../../testdata/golden/*/expected/*.yaml")
	if len(files) == 0 {
		t.Fatal("no golden files")
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		v, _, err := Parse(data)
		if err != nil {
			t.Fatal(err)
		}
		ps, err := Document(v)
		if err != nil {
			t.Fatal(err)
		}
		if len(ps) != 0 {
			t.Errorf("%s: %v", f, ps)
		}
	}
}

func TestDocument_Invalid(t *testing.T) {
	for name, doc := range map[string]string{
		"bad action": `asyncapi: 3.0.0
info: {title: t, version: "1"}
channels:
  c: {address: c}
operations:
  o:
    action: publish
    channel: {$ref: '#/channels/c'}
`,
		"missing info":  "asyncapi: 3.0.0\n",
		"wrong version": "asyncapi: 2.6.0\ninfo: {title: t, version: '1'}\n",
		"unknown binding field": `asyncapi: 3.0.0
info: {title: t, version: "1"}
channels:
  c: {address: c}
operations:
  o:
    action: receive
    channel: {$ref: '#/channels/c'}
    bindings:
      nats: {queue: q, bindingVersion: 0.1.0, nope: 1}
`,
	} {
		v, _, err := Parse([]byte(doc))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		ps, err := Document(v)
		if err != nil {
			t.Fatal(err)
		}
		if len(ps) == 0 {
			t.Errorf("%s: no problems reported", name)
		}
		for _, p := range ps {
			if !strings.HasPrefix(p, "at /") && !strings.HasPrefix(p, "...") {
				t.Errorf("%s: problem %q has no location", name, p)
			}
		}
	}
}

func TestParse_Errors(t *testing.T) {
	for _, in := range []string{"", "a: [", "\t- x"} {
		if _, _, err := Parse([]byte(in)); err == nil {
			t.Errorf("Parse(%q): no error", in)
		}
	}
}
