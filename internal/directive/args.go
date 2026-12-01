package directive

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/token"
	"slices"
	"strconv"
	"strings"

	"github.com/lewlazarus/asyncapi-gen/internal/diag"
)

// QualIdent is a parsed TypeRef or ValueRef. Exactly one form
// is set: Ident only; Pkg + Ident; or ImportPath + Ident.
type QualIdent struct {
	ImportPath string
	Pkg        string
	Ident      string
}

func (q QualIdent) String() string {
	switch {
	case q.ImportPath != "":
		return q.ImportPath + "." + q.Ident
	case q.Pkg != "":
		return q.Pkg + "." + q.Ident
	}
	return q.Ident
}

// Action values of the operation directive.
const (
	ActionSend    = "send"
	ActionReceive = "receive"
)

// OperationArgs are the parsed arguments of `operation`.
type OperationArgs struct {
	Action  string
	Address string     // literal address; empty when Ref is set
	Ref     *QualIdent // @-reference
}

// ParamArgs are the parsed arguments of `param`.
type ParamArgs struct {
	Name        string
	Description string
}

// EnumArgs are the parsed arguments of `enum`. Values hold JSON values when
// JSON is true; otherwise raw comma-separated items to be typed by the schema
// mapper.
type EnumArgs struct {
	JSON   bool
	Values []json.RawMessage // JSON form
	Items  []string          // list form
}

// parseArgs parses args according to spec. It returns the value (see ArgKind)
// or a diagnostic.
func parseArgs(spec Spec, args string, pos diag.Pos) (any, *diag.Diagnostic) {
	fail := func(code diag.Code, format string, a ...any) (any, *diag.Diagnostic) {
		d := diag.New(code, pos, "%s: %s", spec.Name, fmt.Sprintf(format, a...))
		return nil, &d
	}
	check := func(v string) (any, *diag.Diagnostic) {
		if spec.Check != nil {
			if p := spec.Check(v); p != "" {
				return fail(diag.DirectiveArgs, "%q %s", v, p)
			}
		}
		return v, nil
	}

	switch spec.Args {
	case ArgNone:
		if args != "" {
			return fail(diag.DirectiveArgs, "takes no arguments, got %q", args)
		}
		return nil, nil

	case ArgText:
		if args == "" {
			return fail(diag.DirectiveArgs, "missing argument")
		}
		return check(args)

	case ArgWord:
		f := strings.Fields(args)
		switch {
		case len(f) == 0:
			return fail(diag.DirectiveArgs, "missing argument")
		case len(f) > 1:
			return fail(diag.DirectiveArgs, "expects one argument, got %d: %q", len(f), args)
		}
		return check(f[0])

	case ArgOperation:
		f := strings.Fields(args)
		if len(f) != 2 {
			return fail(diag.DirectiveArgs, "expects <action> <address>, got %q", args)
		}
		if f[0] != ActionSend && f[0] != ActionReceive {
			return fail(diag.DirectiveArgs, "invalid action %q; want send or receive", f[0])
		}
		op := OperationArgs{Action: f[0]}
		if ref, ok := strings.CutPrefix(f[1], "@"); ok {
			q, problem := parseQualIdent(ref)
			if problem != "" {
				return fail(diag.TypeRefSyntax, "invalid address reference %q: %s", f[1], problem)
			}
			op.Ref = &q
		} else {
			op.Address = f[1]
		}
		return op, nil

	case ArgTypeRef:
		if args == "" {
			return fail(diag.DirectiveArgs, "missing type reference")
		}
		if strings.ContainsAny(args, " \t") {
			return fail(diag.DirectiveArgs, "expects one type reference, got %q", args)
		}
		// generic instantiations are syntactically fine but unsupported.
		if i := strings.IndexByte(args, '['); i > 0 && strings.HasSuffix(args, "]") && !strings.HasPrefix(args, "map[") {
			return fail(diag.TypeRefUnsupported, "generic type reference %q is not supported", args)
		}
		q, problem := parseQualIdent(args)
		if problem != "" {
			return fail(diag.TypeRefSyntax, "invalid type reference %q: %s", args, problem)
		}
		return q, nil

	case ArgParam:
		f := strings.Fields(args)
		if len(f) == 0 {
			return fail(diag.DirectiveArgs, "missing parameter name")
		}
		name := f[0]
		desc := strings.TrimSpace(args[len(name):]) // args is trimmed, so it starts with name
		if !isParamName(name) {
			return fail(diag.DirectiveArgs, "invalid parameter name %q; must match [A-Za-z0-9_-]+", name)
		}
		return ParamArgs{Name: name, Description: desc}, nil

	case ArgList:
		var items []string
		for item := range strings.SplitSeq(args, ",") {
			item = strings.TrimSpace(item)
			if item == "" {
				return fail(diag.DirectiveArgs, "empty item in list %q", args)
			}
			items = append(items, item)
		}
		return items, nil

	case ArgJSON:
		raw, err := compactJSON(args)
		if err != nil {
			return fail(diag.DirectiveJSON, "invalid JSON: %v", err)
		}
		return raw, nil

	case ArgEnum:
		if args == "" {
			return fail(diag.DirectiveArgs, "missing values")
		}
		if strings.HasPrefix(args, "[") {
			var vals []json.RawMessage
			if err := json.Unmarshal([]byte(args), &vals); err != nil {
				return fail(diag.DirectiveJSON, "invalid JSON array: %v", err)
			}
			if len(vals) == 0 {
				return fail(diag.DirectiveArgs, "enum needs at least one value")
			}
			for i, v := range vals {
				vals[i], _ = compactJSON(string(v))
			}
			return EnumArgs{JSON: true, Values: vals}, nil
		}
		v, d := parseArgs(Spec{Name: spec.Name, Args: ArgList}, args, pos)
		if d != nil {
			return nil, d
		}
		return EnumArgs{Items: v.([]string)}, nil

	case ArgNumber:
		dec := json.NewDecoder(strings.NewReader(args))
		dec.UseNumber()
		var n any
		if err := dec.Decode(&n); err != nil || dec.More() {
			return fail(diag.DirectiveArgs, "expects a number, got %q", args)
		}
		num, ok := n.(json.Number)
		if !ok {
			return fail(diag.DirectiveArgs, "expects a number, got %q", args)
		}
		return num, nil

	case ArgNonNegInt:
		n, err := strconv.Atoi(args)
		if err != nil || n < 0 {
			return fail(diag.DirectiveArgs, "expects a non-negative integer, got %q", args)
		}
		return n, nil

	case ArgSchemaType:
		if !slices.Contains(SchemaTypes, args) {
			return fail(diag.DirectiveArgs, "invalid type %q; want one of %s", args, strings.Join(SchemaTypes, ", "))
		}
		return args, nil
	}
	panic(fmt.Sprintf("directive: unknown ArgKind %d", spec.Args))
}

// compactJSON validates s as a single JSON value and compacts it, preserving
// object key order.
func compactJSON(s string) (json.RawMessage, error) {
	if strings.TrimSpace(s) == "" {
		return nil, fmt.Errorf("missing value")
	}
	if !json.Valid([]byte(s)) {
		var v any
		err := json.Unmarshal([]byte(s), &v)
		if err == nil {
			err = fmt.Errorf("not a single JSON value")
		}
		return nil, err
	}
	var b bytes.Buffer
	if err := json.Compact(&b, []byte(s)); err != nil {
		return nil, err
	}
	return json.RawMessage(b.Bytes()), nil
}

// parseQualIdent parses Ident | Pkg.Ident | ImportPath.Ident. It
// returns a problem description on failure.
func parseQualIdent(s string) (QualIdent, string) {
	switch {
	case s == "":
		return QualIdent{}, "empty"
	case strings.HasPrefix(s, "*"):
		return QualIdent{}, "pointers are not allowed; reference the type itself"
	case strings.HasPrefix(s, "[") || strings.HasPrefix(s, "map[") || strings.HasPrefix(s, "chan ") || strings.HasPrefix(s, "func("):
		return QualIdent{}, "composite types are not allowed; reference a named type"
	}
	if slash := strings.LastIndexByte(s, '/'); slash >= 0 {
		dot := strings.LastIndexByte(s, '.')
		if dot < slash {
			return QualIdent{}, "import path must be followed by .Name"
		}
		path, ident := s[:dot], s[dot+1:]
		if !token.IsIdentifier(ident) {
			return QualIdent{}, fmt.Sprintf("%q is not a Go identifier", ident)
		}
		if strings.ContainsAny(path, " \t\"'`\\") || strings.HasPrefix(path, "/") || strings.HasSuffix(path, "/") || strings.Contains(path, "//") {
			return QualIdent{}, fmt.Sprintf("%q is not a valid import path", path)
		}
		return QualIdent{ImportPath: path, Ident: ident}, ""
	}
	parts := strings.Split(s, ".")
	for _, p := range parts {
		if !token.IsIdentifier(p) {
			return QualIdent{}, fmt.Sprintf("%q is not a Go identifier", p)
		}
	}
	switch len(parts) {
	case 1:
		return QualIdent{Ident: parts[0]}, ""
	case 2:
		return QualIdent{Pkg: parts[0], Ident: parts[1]}, ""
	}
	return QualIdent{}, "too many dots; use Name, pkg.Name or import/path.Name"
}

func isParamName(s string) bool {
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return s != ""
}
