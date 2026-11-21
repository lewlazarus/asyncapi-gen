package directive

import "unicode"

// DefaultOperationID returns the default operation ID for a declaration name:
// the leading run of uppercase letters is lowercased; if the run is
// longer than one letter and followed by a lowercase letter, its last letter
// stays uppercase.
//
//	OnUserCreated → onUserCreated
//	HTTPHandler   → httpHandler
//	ID            → id
//	GetURL        → getURL
func DefaultOperationID(name string) string {
	r := []rune(name)
	n := 0
	for n < len(r) && unicode.IsUpper(r[n]) {
		n++
	}
	if n > 1 && n < len(r) && unicode.IsLower(r[n]) {
		n--
	}
	for i := range n {
		r[i] = unicode.ToLower(r[i])
	}
	return string(r)
}
