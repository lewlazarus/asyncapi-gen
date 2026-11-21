// Package directive scans Go comment groups for //<prefix>:<name> directives,
// classifies them by declaration context and parses their arguments.
//
// The package works on go/ast and go/token only; it must not import go/types.
package directive

import (
	"slices"
	"strings"
)

// Context is the kind of declaration a comment group is attached to.
type Context uint8

const (
	OperationContext Context = 1 << iota // funcs, methods, interface methods, var/const
	TypeContext                          // type declarations
	FieldContext                         // struct fields
)

func (c Context) String() string {
	switch c {
	case OperationContext:
		return "operation"
	case TypeContext:
		return "type"
	case FieldContext:
		return "field"
	}
	return "unknown"
}

// ArgKind selects how a directive's arguments are parsed.
type ArgKind uint8

const (
	ArgNone       ArgKind = iota // no arguments
	ArgText                      // non-empty free text → string
	ArgWord                      // exactly one token → string
	ArgOperation                 // <action> <address> → OperationArgs
	ArgTypeRef                   // TypeRef → QualIdent
	ArgParam                     // <name> [description] → ParamArgs
	ArgList                      // comma-separated non-empty items → []string
	ArgJSON                      // any JSON value → json.RawMessage
	ArgEnum                      // JSON array or comma list → EnumArgs
	ArgNumber                    // JSON number → json.Number
	ArgNonNegInt                 // non-negative integer → int
	ArgSchemaType                // JSON Schema type name → string
)

// Spec describes one directive.
type Spec struct {
	Name     string
	Contexts Context // allowed contexts (bit set)
	Repeat   bool    // n (true) or at most once per block/declaration (false)
	Args     ArgKind
	// Check optionally validates a parsed ArgWord/ArgText value; it returns a
	// problem description, or "" if the value is fine.
	Check func(string) string
}

// Registry is a set of directive specs.
type Registry struct {
	specs map[string]Spec
	names []string
}

// NewRegistry returns a registry with the given specs. Later specs with the
// same name replace earlier ones.
func NewRegistry(specs ...Spec) *Registry {
	r := &Registry{specs: map[string]Spec{}}
	for _, s := range specs {
		if _, ok := r.specs[s.Name]; !ok {
			r.names = append(r.names, s.Name)
		}
		r.specs[s.Name] = s
	}
	slices.Sort(r.names)
	return r
}

// Lookup returns the spec with the given name.
func (r *Registry) Lookup(name string) (Spec, bool) {
	s, ok := r.specs[name]
	return s, ok
}

// Suggest returns the closest known directive name within edit distance 2,
// or "".
func (r *Registry) Suggest(name string) string {
	best, bestDist := "", 3
	for _, n := range r.names {
		if d := levenshtein(strings.ToLower(name), strings.ToLower(n)); d < bestDist {
			best, bestDist = n, d
		}
	}
	return best
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}

// Directive names of the core (binding-independent) directives.
const (
	Operation   = "operation"
	ID          = "id"
	Message     = "message"
	Reply       = "reply"
	Summary     = "summary"
	Description = "description"
	Tags        = "tags"
	Param       = "param"

	Name        = "name"
	Title       = "title"
	ContentType = "contentType"
	Headers     = "headers"
	Example     = "example"

	Required = "required"
	Optional = "optional"
	Ignore   = "ignore"
	Nullable = "nullable"

	Type             = "type"
	Format           = "format"
	Pattern          = "pattern"
	Enum             = "enum"
	Default          = "default"
	Minimum          = "minimum"
	Maximum          = "maximum"
	ExclusiveMinimum = "exclusiveMinimum"
	ExclusiveMaximum = "exclusiveMaximum"
	MinLength        = "minLength"
	MaxLength        = "maxLength"
	MinItems         = "minItems"
	MaxItems         = "maxItems"
	Deprecated       = "deprecated"
)

// SchemaTypes are the values accepted by the `type` directive.
var SchemaTypes = []string{"string", "number", "integer", "boolean", "object", "array"}

// CoreSpecs returns the binding-independent directives.
func CoreSpecs() []Spec {
	const op, typ, fld = OperationContext, TypeContext, FieldContext
	return []Spec{
		// 5.1 operation context
		{Name: Operation, Contexts: op, Args: ArgOperation},
		{Name: ID, Contexts: op, Args: ArgWord, Check: checkID},
		{Name: Message, Contexts: op, Repeat: true, Args: ArgTypeRef},
		{Name: Reply, Contexts: op, Repeat: true, Args: ArgTypeRef},
		{Name: Summary, Contexts: op | typ, Args: ArgText},
		{Name: Description, Contexts: op, Repeat: true, Args: ArgText},
		{Name: Tags, Contexts: op, Repeat: true, Args: ArgList},
		{Name: Param, Contexts: op, Repeat: true, Args: ArgParam},

		// 5.2 type context
		{Name: Name, Contexts: typ, Args: ArgWord, Check: checkID},
		{Name: Title, Contexts: typ, Args: ArgText},
		{Name: ContentType, Contexts: typ, Args: ArgText, Check: checkMediaType},
		{Name: Headers, Contexts: typ, Args: ArgTypeRef},
		{Name: Example, Contexts: typ | fld, Repeat: true, Args: ArgJSON},

		// 5.3 field context
		{Name: Required, Contexts: fld, Args: ArgNone},
		{Name: Optional, Contexts: fld, Args: ArgNone},
		{Name: Ignore, Contexts: fld, Args: ArgNone},
		{Name: Nullable, Contexts: fld, Args: ArgNone},

		// 5.4 schema keywords
		{Name: Type, Contexts: typ | fld, Args: ArgSchemaType},
		{Name: Format, Contexts: typ | fld, Args: ArgWord},
		{Name: Pattern, Contexts: typ | fld, Args: ArgText},
		{Name: Enum, Contexts: typ | fld, Args: ArgEnum},
		{Name: Default, Contexts: typ | fld, Args: ArgJSON},
		{Name: Minimum, Contexts: typ | fld, Args: ArgNumber},
		{Name: Maximum, Contexts: typ | fld, Args: ArgNumber},
		{Name: ExclusiveMinimum, Contexts: typ | fld, Args: ArgNumber},
		{Name: ExclusiveMaximum, Contexts: typ | fld, Args: ArgNumber},
		{Name: MinLength, Contexts: typ | fld, Args: ArgNonNegInt},
		{Name: MaxLength, Contexts: typ | fld, Args: ArgNonNegInt},
		{Name: MinItems, Contexts: typ | fld, Args: ArgNonNegInt},
		{Name: MaxItems, Contexts: typ | fld, Args: ArgNonNegInt},
		{Name: Deprecated, Contexts: typ | fld, Args: ArgNone},
	}
}

// checkID validates operation IDs and component names: [A-Za-z0-9._-]+.
func checkID(s string) string {
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-') {
			return "must match [A-Za-z0-9._-]+"
		}
	}
	return ""
}

func checkMediaType(s string) string {
	typ, _, _ := strings.Cut(s, ";")
	main, sub, ok := strings.Cut(strings.TrimSpace(typ), "/")
	if !ok || main == "" || sub == "" || strings.ContainsAny(typ, " \t") {
		return "must be a media type such as application/json"
	}
	return ""
}
