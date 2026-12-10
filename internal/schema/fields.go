package schema

import (
	"cmp"
	"go/types"
	"reflect"
	"slices"
	"strings"
	"unicode"
)

// jsonField is a struct field as encoding/json sees it.
type jsonField struct {
	name      string
	tagged    bool
	index     []int
	typ       types.Type // declared field type (pointer kept, for nullability)
	v         *types.Var
	omitEmpty bool // omitempty or omitzero
	quoted    bool // ",string" on a bool/number/string field
}

// jsonFields returns the fields encoding/json would encode for st, in
// encoding order, following encoding/json's typeFields: embedded structs
// without a JSON name are flattened, the shallowest field wins, then the
// tagged one, otherwise conflicting fields are dropped.
func jsonFields(st *types.Struct) []jsonField {
	type item struct {
		st    *types.Struct
		index []int
	}
	var fields []jsonField
	current, next := []item{}, []item{{st: st}}
	var count map[*types.Struct]int
	nextCount := map[*types.Struct]int{}
	visited := map[*types.Struct]bool{}

	for len(next) > 0 {
		current, next = next, current[:0]
		count, nextCount = nextCount, map[*types.Struct]int{}
		for _, f := range current {
			if visited[f.st] {
				continue
			}
			visited[f.st] = true
			for i := range f.st.NumFields() {
				sf := f.st.Field(i)
				if sf.Embedded() {
					t := sf.Type()
					if p, ok := types.Unalias(t).(*types.Pointer); ok {
						t = p.Elem()
					}
					if !sf.Exported() && structOf(t) == nil {
						continue
					}
				} else if !sf.Exported() {
					continue
				}
				tag := reflect.StructTag(f.st.Tag(i)).Get("json")
				if tag == "-" {
					continue
				}
				name, opts, _ := strings.Cut(tag, ",")
				if !isValidTag(name) {
					name = ""
				}
				index := append(slices.Clone(f.index), i)

				ft := sf.Type()
				if p, ok := types.Unalias(ft).(*types.Pointer); ok {
					ft = p.Elem() // only unnamed pointers are followed, as in encoding/json
				}
				if name != "" || !sf.Embedded() || structOf(ft) == nil {
					jf := jsonField{
						name:      name,
						tagged:    name != "",
						index:     index,
						typ:       sf.Type(),
						v:         sf,
						omitEmpty: hasOpt(opts, "omitempty") || hasOpt(opts, "omitzero"),
						quoted:    hasOpt(opts, "string") && quotable(ft),
					}
					if jf.name == "" {
						jf.name = sf.Name()
					}
					fields = append(fields, jf)
					if count[f.st] > 1 {
						// Several embedded copies of the same struct at this depth
						// annihilate each other; keep a duplicate so they do.
						fields = append(fields, fields[len(fields)-1])
					}
					continue
				}
				inner := structOf(ft)
				nextCount[inner]++
				if nextCount[inner] == 1 {
					next = append(next, item{st: inner, index: index})
				}
			}
		}
	}

	slices.SortFunc(fields, func(a, b jsonField) int {
		if c := strings.Compare(a.name, b.name); c != 0 {
			return c
		}
		if c := cmp.Compare(len(a.index), len(b.index)); c != 0 {
			return c
		}
		if a.tagged != b.tagged {
			if a.tagged {
				return -1
			}
			return 1
		}
		return slices.Compare(a.index, b.index)
	})
	out := fields[:0:0]
	for i, advance := 0, 0; i < len(fields); i += advance {
		name := fields[i].name
		for advance = 1; i+advance < len(fields) && fields[i+advance].name == name; advance++ {
		}
		group := fields[i : i+advance]
		if len(group) > 1 && len(group[0].index) == len(group[1].index) && group[0].tagged == group[1].tagged {
			continue // ambiguous: dropped
		}
		out = append(out, group[0])
	}
	slices.SortFunc(out, func(a, b jsonField) int { return slices.Compare(a.index, b.index) })
	return out
}

// structOf returns the struct type underlying t, or nil.
func structOf(t types.Type) *types.Struct {
	st, _ := t.Underlying().(*types.Struct)
	return st
}

func quotable(t types.Type) bool {
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Info()&(types.IsBoolean|types.IsInteger|types.IsFloat|types.IsString) != 0
}

func hasOpt(opts, opt string) bool {
	for o := range strings.SplitSeq(opts, ",") {
		if o == opt {
			return true
		}
	}
	return false
}

// isValidTag mirrors encoding/json.
func isValidTag(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		switch {
		case strings.ContainsRune("!#$%&()*+-./:;<=>?@[]^_{|}~ ", c):
		case !unicode.IsLetter(c) && !unicode.IsDigit(c):
			return false
		}
	}
	return true
}
