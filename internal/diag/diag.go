// Package diag defines diagnostics reported by asyncapi-gen and their printers.
package diag

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
)

// Severity of a diagnostic.
type Severity int

const (
	Warning Severity = iota
	Error
)

func (s Severity) String() string {
	if s == Error {
		return "error"
	}
	return "warning"
}

// MarshalJSON encodes the severity as its name.
func (s Severity) MarshalJSON() ([]byte, error) { return json.Marshal(s.String()) }

// Pos is a source position. File is relative to the config directory and uses
// forward slashes. Line and Column are 1-based; zero means unknown.
type Pos struct {
	File   string
	Line   int
	Column int
}

func (p Pos) String() string {
	switch {
	case p.File == "":
		return ""
	case p.Line == 0:
		return p.File
	case p.Column == 0:
		return fmt.Sprintf("%s:%d", p.File, p.Line)
	default:
		return fmt.Sprintf("%s:%d:%d", p.File, p.Line, p.Column)
	}
}

// Diagnostic is a single finding.
type Diagnostic struct {
	Code     Code
	Severity Severity
	Message  string
	Hint     string
	Pos      Pos
	Service  string
}

// New returns a diagnostic with the code's default severity.
func New(code Code, pos Pos, format string, args ...any) Diagnostic {
	return Diagnostic{Code: code, Severity: code.DefaultSeverity(), Message: fmt.Sprintf(format, args...), Pos: pos}
}

// WithHint returns a copy of d with the hint set.
func (d Diagnostic) WithHint(format string, args ...any) Diagnostic {
	d.Hint = fmt.Sprintf(format, args...)
	return d
}

// WithService returns a copy of d attributed to a service.
func (d Diagnostic) WithService(name string) Diagnostic {
	d.Service = name
	return d
}

func (d Diagnostic) String() string {
	var b strings.Builder
	if p := d.Pos.String(); p != "" {
		b.WriteString(p)
		b.WriteString(": ")
	}
	fmt.Fprintf(&b, "%s %s: %s", d.Severity, d.Code, d.Message)
	if d.Hint != "" {
		b.WriteString("\n\thint: ")
		b.WriteString(d.Hint)
	}
	return b.String()
}

// List is a collection of diagnostics.
type List []Diagnostic

// Add appends diagnostics.
func (l *List) Add(ds ...Diagnostic) { *l = append(*l, ds...) }

// HasErrors reports whether any diagnostic is an error.
func (l List) HasErrors() bool {
	return slices.ContainsFunc(l, func(d Diagnostic) bool { return d.Severity == Error })
}

// Counts returns the number of errors and warnings.
func (l List) Counts() (errors, warnings int) {
	for _, d := range l {
		if d.Severity == Error {
			errors++
		} else {
			warnings++
		}
	}
	return errors, warnings
}

// Strict promotes all warnings to errors (--strict).
func (l List) Strict() {
	for i := range l {
		l[i].Severity = Error
	}
}

// Sort orders diagnostics by file, line, column, code, message.
// Diagnostics without a file come first.
func (l List) Sort() {
	slices.SortStableFunc(l, func(a, b Diagnostic) int {
		return cmp.Or(
			cmp.Compare(a.Pos.File, b.Pos.File),
			cmp.Compare(a.Pos.Line, b.Pos.Line),
			cmp.Compare(a.Pos.Column, b.Pos.Column),
			cmp.Compare(a.Code, b.Code),
			cmp.Compare(a.Message, b.Message),
		)
	})
}

// WriteText prints at most max diagnostics (max <= 0: all) in the text format,
// followed by a summary line. Nothing is printed for an empty list.
func (l List) WriteText(w io.Writer, max int) error {
	if len(l) == 0 {
		return nil
	}
	shown := l
	if max > 0 && len(shown) > max {
		shown = shown[:max]
	}
	for _, d := range shown {
		if _, err := fmt.Fprintln(w, d.String()); err != nil {
			return err
		}
	}
	if len(shown) < len(l) {
		fmt.Fprintf(w, "... %d more diagnostics not shown\n", len(l)-len(shown))
	}
	errs, warns := l.Counts()
	_, err := fmt.Fprintf(w, "%d %s (%d %s, %d %s)\n",
		len(l), plural(len(l), "diagnostic", "diagnostics"),
		errs, plural(errs, "error", "errors"),
		warns, plural(warns, "warning", "warnings"))
	return err
}

type jsonDiagnostic struct {
	Code     Code     `json:"code"`
	Severity Severity `json:"severity"`
	Message  string   `json:"message"`
	Hint     string   `json:"hint,omitempty"`
	File     string   `json:"file,omitempty"`
	Line     int      `json:"line,omitempty"`
	Column   int      `json:"column,omitempty"`
	Service  string   `json:"service,omitempty"`
}

// WriteJSON prints at most max diagnostics (max <= 0: all) as a JSON array.
// An empty list prints "[]".
func (l List) WriteJSON(w io.Writer, max int) error {
	shown := l
	if max > 0 && len(shown) > max {
		shown = shown[:max]
	}
	out := make([]jsonDiagnostic, 0, len(shown))
	for _, d := range shown {
		out = append(out, jsonDiagnostic{
			Code: d.Code, Severity: d.Severity, Message: d.Message, Hint: d.Hint,
			File: d.Pos.File, Line: d.Pos.Line, Column: d.Pos.Column, Service: d.Service,
		})
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
