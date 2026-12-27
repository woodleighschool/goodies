package pglist

import (
	"fmt"
	"slices"
	"strings"
)

// Where combines trusted predicates with AND and numbers their arguments
// across the whole query. Each predicate is grouped so an OR cannot bypass
// a separate filter. The zero value is ready to use.
type Where struct {
	clauses []string
	args    []any
}

// Add appends a non-empty SQL predicate, without the WHERE keyword.
func (w *Where) Add(clause string) {
	if clause != "" {
		w.clauses = append(w.clauses, clause)
	}
}

// Addf replaces each %s in a trusted format with a parameter placeholder.
// The values are bound separately when the query runs.
func (w *Where) Addf(format string, args ...any) {
	placeholders := make([]any, len(args))
	for i, arg := range args {
		placeholders[i] = w.Arg(arg)
	}
	w.Add(fmt.Sprintf(format, placeholders...))
}

// Arg binds a value and returns a placeholder that can be reused in SQL.
func (w *Where) Arg(value any) string {
	w.args = append(w.args, value)
	return fmt.Sprintf("$%d", len(w.args))
}

// Build returns the WHERE clause, if any, and all bound arguments.
func (w *Where) Build() (string, []any) {
	if len(w.clauses) == 0 {
		return "", slices.Clone(w.args)
	}
	return "WHERE (" + strings.Join(w.clauses, ") AND (") + ")", slices.Clone(w.args)
}
