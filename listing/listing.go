// Package listing defines the pagination and sort contract shared by list endpoints.
package listing

import (
	"errors"
	"fmt"
	"strings"
)

// ErrInvalidInput identifies a bad page or sort request.
var ErrInvalidInput = errors.New("invalid input")

// Input is the common Huma query input. Embed it alongside resource-specific filters.
type Input struct {
	Q       string `query:"q,omitempty"`
	Page    int32  `query:"page,omitempty"     minimum:"1"`
	PerPage int32  `query:"per_page,omitempty" minimum:"1" maximum:"1000"`
	Sort    string `query:"sort,omitempty"`
}

// Params converts a 1-based page number to a zero-based index. An omitted
// page selects the first page.
func (in Input) Params() Params {
	return Normalize(Params{
		Q:         in.Q,
		PageIndex: max(1, in.Page) - 1,
		PageSize:  in.PerPage,
		Sort:      in.Sort,
	})
}

// Page holds one page of results and the total number of matching items.
type Page[T any] struct {
	Items []T `json:"items" nullable:"false"`
	Count int `json:"count"`
}

// Params describes a zero-based page and an optional sort key such as name.desc.
type Params struct {
	Q         string
	PageIndex int32
	PageSize  int32
	Sort      string
}

// Normalize trims the search and sort fields and defaults the page size to 50.
func Normalize(p Params) Params {
	p.Q = strings.TrimSpace(p.Q)
	p.Sort = strings.TrimSpace(p.Sort)
	if p.PageSize == 0 {
		p.PageSize = 50
	}
	return p
}

// Validate checks the bounds of normalized pagination parameters.
func Validate(p Params) error {
	if p.PageIndex < 0 || p.PageSize < 1 || p.PageSize > 1000 {
		return fmt.Errorf("%w: invalid pagination", ErrInvalidInput)
	}
	return nil
}

// NormalizeValues splits repeated and comma-separated filter values, keeping
// the first occurrence of each non-empty trimmed value.
func NormalizeValues[T ~string](values []T) []T {
	out := make([]T, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		for item := range strings.SplitSeq(string(value), ",") {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			if _, ok := seen[item]; ok {
				continue
			}
			seen[item] = struct{}{}
			out = append(out, T(item))
		}
	}
	return out
}
