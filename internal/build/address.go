package build

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/lewlazarus/asyncapi-gen/internal/diag"
	"github.com/lewlazarus/asyncapi-gen/internal/directive"
)

// verbMark stands for a printf verb while converting (never valid in input).
const verbMark = "\x00"

// printfAddress converts a printf-style referenced value into an address
// with {name} parameters. params are the block's `param`
// directives in order. ok is false if an error was reported.
func printfAddress(value string, params []directive.Directive, pos diag.Pos, prefix string) (addr string, consumed int, ds diag.List, ok bool) {
	var b strings.Builder
	verbs := 0
	for i := 0; i < len(value); i++ {
		if value[i] != '%' {
			b.WriteByte(value[i])
			continue
		}
		if i+1 >= len(value) {
			ds.Add(diag.New(diag.AddressVerbInvalid, pos, "address %q ends with a lone '%%'", value))
			return "", 0, ds, false
		}
		switch c := value[i+1]; c {
		case '%':
			b.WriteByte('%')
		case 's', 'd', 'v':
			b.WriteString(verbMark)
			verbs++
		default:
			ds.Add(diag.New(diag.AddressVerbInvalid, pos, "address %q uses unsupported formatting %q; only %%s, %%d and %%v are supported", value, value[i:min(i+4, len(value))]))
			return "", 0, ds, false
		}
		i++
	}
	tmpl := b.String()
	if verbs == 0 {
		return tmpl, 0, nil, true
	}
	if strings.ContainsAny(tmpl, "{}") {
		ds.Add(diag.New(diag.AddressVerbsMixed, pos, "address %q mixes printf verbs and {name} parameters", value))
		return "", 0, ds, false
	}
	for tok := range strings.SplitSeq(tmpl, ".") {
		if strings.Contains(tok, verbMark) && tok != verbMark {
			ds.Add(diag.New(diag.AddressVerbInvalid, pos, "printf verb in address %q must be a whole subject token", value))
			return "", 0, ds, false
		}
	}
	for n := 1; n <= verbs; n++ {
		name := fmt.Sprintf("p%d", n)
		if n <= len(params) {
			name = params[n-1].Value.(directive.ParamArgs).Name
		} else {
			ds.Add(diag.New(diag.AddressVerbUnnamed, pos, "printf verb #%d in address %q has no %q directive; named %q", n, value, prefix+":"+directive.Param, name).
				WithHint("add //%s:%s <name> [description] for each verb, in order", prefix, directive.Param))
		}
		tmpl = strings.Replace(tmpl, verbMark, "{"+name+"}", 1)
	}
	return tmpl, min(verbs, len(params)), ds, true
}

var addressParamRe = regexp.MustCompile(`\{([A-Za-z0-9_-]+)\}`)

// addressParams returns the {name} parameters of an address in order.
func addressParams(addr string) []string {
	var out []string
	for _, m := range addressParamRe.FindAllStringSubmatch(addr, -1) {
		out = append(out, m[1])
	}
	return out
}

// channelID derives a channel ID from an address.
func channelID(addr string) string {
	var b strings.Builder
	for _, r := range addr {
		switch {
		case r == '{' || r == '}':
		case r == '*':
			b.WriteString("any")
		case r == '>':
			b.WriteString("all")
		case r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}
