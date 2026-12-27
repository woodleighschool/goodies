// Package pglist builds and runs paginated PostgreSQL queries. Applications
// supply trusted SQL fragments and bind request values as arguments.
package pglist

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/woodleighschool/goodies/listing"
)

// Order is a trusted SQL expression. A requested sort supplies its own
// direction. Descending applies only in the default order.
type Order struct {
	SQL        string
	Descending bool
	NullsLast  bool
}

// Query describes a filtered result set. OrderKeys maps public sort keys to
// SQL expressions. End DefaultOrder with a unique key for stable pagination.
type Query struct {
	SelectSQL    string
	WhereSQL     string
	GroupBySQL   string
	Args         []any
	OrderKeys    map[string]Order
	DefaultOrder []Order
	Params       listing.Params
}

// BaseSQL returns the filtered and grouped rows before ordering or pagination.
// Reports can reuse this SQL and q.Args for their own aggregates.
func (q Query) BaseSQL() string {
	parts := []string{q.SelectSQL}
	if q.WhereSQL != "" {
		parts = append(parts, q.WhereSQL)
	}
	if q.GroupBySQL != "" {
		parts = append(parts, q.GroupBySQL)
	}
	return strings.Join(parts, "\n")
}

// Build returns one page. The requested sort takes precedence over matching
// default expressions and preserves the remaining tie-breakers.
func (q Query) Build() (string, []any, error) {
	p := listing.Normalize(q.Params)
	if err := listing.Validate(p); err != nil {
		return "", nil, err
	}
	order, err := q.orderBy(p.Sort)
	if err != nil {
		return "", nil, err
	}
	n := len(q.Args)
	sql := fmt.Sprintf("%s%s\nLIMIT $%d OFFSET $%d", q.BaseSQL(), order, n+1, n+2)
	args := append(slices.Clone(q.Args), p.PageSize, int64(p.PageIndex)*int64(p.PageSize))
	return sql, args, nil
}

// BuildCount counts matching rows after grouping, including when the
// requested page falls beyond the end of the result set.
func (q Query) BuildCount() (string, []any) {
	return "SELECT count(*) FROM (\n" + q.BaseSQL() + "\n) list_count", slices.Clone(q.Args)
}

func (q Query) orderBy(sort string) (string, error) {
	var parts, used []string
	add := func(order Order) {
		if slices.Contains(used, order.SQL) {
			return
		}
		used = append(used, order.SQL)
		expr := order.SQL + " ASC"
		if order.Descending {
			expr = order.SQL + " DESC"
		}
		if order.NullsLast {
			expr += " NULLS LAST"
		}
		parts = append(parts, expr)
	}
	if sort != "" {
		if strings.Contains(sort, ",") {
			return "", fmt.Errorf("%w: multi-column sort is not supported", listing.ErrInvalidInput)
		}
		key, desc := strings.CutSuffix(sort, ".desc")
		if !desc {
			key = strings.TrimSuffix(sort, ".asc")
		}
		order, ok := q.OrderKeys[key]
		if !ok || key == "" {
			return "", fmt.Errorf("%w: unknown sort key %q", listing.ErrInvalidInput, key)
		}
		order.Descending = desc
		add(order)
	}
	for _, order := range q.DefaultOrder {
		add(order)
	}
	if len(parts) == 0 {
		return "", nil
	}
	return "\nORDER BY " + strings.Join(parts, ", "), nil
}

// Collect decodes the requested page by column name and returns the total
// number of matches. The count and page are separate reads.
func Collect[T any](ctx context.Context, pool *pgxpool.Pool, q Query) ([]T, int, error) {
	sql, args, err := q.Build()
	if err != nil {
		return nil, 0, err
	}
	countSQL, countArgs := q.BuildCount()
	var count int
	if err := pool.QueryRow(ctx, countSQL, countArgs...).Scan(&count); err != nil {
		return nil, 0, err
	}
	rows, err := pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, 0, err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByName[T])
	return items, count, err
}
