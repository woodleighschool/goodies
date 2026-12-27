package listing_test

import (
	"slices"
	"testing"

	"github.com/woodleighschool/goodies/listing"
)

func TestInputParams(t *testing.T) {
	for _, tc := range []struct {
		in   listing.Input
		want listing.Params
	}{
		{listing.Input{}, listing.Params{PageSize: 50}},
		{listing.Input{Page: 1, PerPage: 1}, listing.Params{PageSize: 1}},
		{listing.Input{Page: 3, PerPage: 1000, Q: " red ", Sort: " name.desc "},
			listing.Params{PageIndex: 2, PageSize: 1000, Q: "red", Sort: "name.desc"}},
	} {
		if got := tc.in.Params(); got != tc.want || listing.Validate(got) != nil {
			t.Errorf("%+v produced %+v, want valid %+v", tc.in, got, tc.want)
		}
	}
}

func TestNormalizeValues(t *testing.T) {
	type label string
	got := listing.NormalizeValues([]label{" red, blue ", "", "red, ,blue", "green"})
	if !slices.Equal(got, []label{"red", "blue", "green"}) {
		t.Errorf("normalized filters = %q", got)
	}
}
