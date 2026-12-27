package pglist_test

import (
	"errors"
	"math"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/woodleighschool/goodies/listing"
	"github.com/woodleighschool/goodies/listing/pglist"
)

func TestSortKeys(t *testing.T) {
	q := pglist.Query{
		SelectSQL: "SELECT * FROM reports",
		OrderKeys: map[string]pglist.Order{
			"host.name": {SQL: "lower(name)"},
			"time":      {SQL: "observed_at", NullsLast: true},
		},
		DefaultOrder: []pglist.Order{{SQL: "observed_at", Descending: true, NullsLast: true}, {SQL: "id"}},
	}
	for _, tc := range []struct{ sort, want string }{
		{"", "observed_at DESC NULLS LAST, id ASC"},
		{"host.name", "lower(name) ASC, observed_at DESC NULLS LAST, id ASC"},
		{"host.name.desc", "lower(name) DESC, observed_at DESC NULLS LAST, id ASC"},
		{"time.asc", "observed_at ASC NULLS LAST, id ASC"},
	} {
		q.Params.Sort = tc.sort
		sql, _, err := q.Build()
		if err != nil || !strings.Contains(sql, "ORDER BY "+tc.want+"\n") {
			t.Errorf("sort %q returned %q, %v, want order %q", tc.sort, sql, err, tc.want)
		}
	}
	for _, key := range []string{"unknown", ".asc", "time.up", "time,host.name", "observed_at DESC"} {
		q.Params.Sort = key
		if _, _, err := q.Build(); !errors.Is(err, listing.ErrInvalidInput) {
			t.Errorf("sort %q returned %v, want invalid input", key, err)
		}
	}
}

func TestBuildRejectsInvalidPagination(t *testing.T) {
	for _, p := range []listing.Params{{PageIndex: -1}, {PageSize: -1}, {PageSize: 1001}} {
		q := pglist.Query{SelectSQL: "SELECT 1", Params: p}
		if _, _, err := q.Build(); !errors.Is(err, listing.ErrInvalidInput) {
			t.Errorf("page %+v returned %v, want invalid input", p, err)
		}
	}
}

func TestLargeOffset(t *testing.T) {
	q := pglist.Query{
		SelectSQL: "SELECT 1",
		Params:    listing.Params{PageIndex: math.MaxInt32, PageSize: 1000},
	}
	_, args, err := q.Build()
	if err != nil {
		t.Fatal(err)
	}
	if args[1] != int64(2_147_483_647_000) {
		t.Fatalf("offset = %v", args[1])
	}
}

func TestCollectGroupedPages(t *testing.T) {
	url := os.Getenv("LISTING_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("LISTING_TEST_DATABASE_URL is required for PostgreSQL tests")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	var where pglist.Where
	owner := where.Arg("O'Brien")
	where.Add("owner = " + owner + " OR delegate = " + owner)
	where.Addf("cost BETWEEN %s AND %s", 1, 10)
	filter, args := where.Build()
	q := pglist.Query{
		SelectSQL: `SELECT name, sum(cost) AS total FROM (VALUES
			('O''Brien', NULL, 'A', 3),
			('O''Brien', NULL, 'A', 4),
			('other', 'O''Brien', 'B', 7),
			('O''Brien', NULL, 'C', 9),
			('other', NULL, 'D', 10),
			('O''Brien', NULL, 'E', 99)
		) AS entries(owner, delegate, name, cost)`,
		WhereSQL: filter, Args: args,
		GroupBySQL:   "GROUP BY name",
		OrderKeys:    map[string]pglist.Order{"cost": {SQL: "total"}},
		DefaultOrder: []pglist.Order{{SQL: "name"}},
	}
	type item struct {
		Total int
		Name  string
	}
	for i, want := range [][]item{{{9, "C"}, {7, "A"}}, {{7, "B"}}, {}} {
		q.Params = listing.Input{Page: int32(i + 1), PerPage: 2, Sort: "cost.desc"}.Params()
		items, count, err := pglist.Collect[item](ctx, pool, q)
		if err != nil {
			t.Fatal(err)
		}
		if count != 3 || !slices.Equal(items, want) {
			t.Errorf("page %d returned %v of %d, want %v of 3", i+1, items, count, want)
		}
	}
}
