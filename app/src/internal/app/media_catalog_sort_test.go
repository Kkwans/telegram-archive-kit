package app

import (
	"reflect"
	"testing"
)

func TestSortCatalogItemsAllOrders(t *testing.T) {
	base := []MediaItemDTO{
		{ID: "1", Name: "b_clip.mp4", Kind: "video", Size: 500, SentAt: 1700000100, Duration: 120, Rel: "media/1.mp4"},
		{ID: "2", Name: "a_photo.jpg", Kind: "image", Size: 900, SentAt: 1700000300, Duration: 0, Rel: "media/2.jpg"},
		{ID: "3", Name: "c_short.mp4", Kind: "video", Size: 200, SentAt: 1700000200, Duration: 15, Rel: "media/3.mp4"},
	}
	idsFor := func(order string) []string {
		cp := append([]MediaItemDTO(nil), base...)
		sortCatalogItems(cp, order)
		out := make([]string, len(cp))
		for i, item := range cp {
			out[i] = item.ID
		}
		return out
	}

	cases := []struct {
		order string
		want  []string
	}{
		{"newest", []string{"2", "3", "1"}},
		{"oldest", []string{"1", "3", "2"}},
		{"size-desc", []string{"2", "1", "3"}},
		{"size-asc", []string{"3", "1", "2"}},
		{"duration-desc", []string{"1", "3", "2"}}, // non-duration photo always last
		{"duration-asc", []string{"3", "1", "2"}},  // non-duration photo always last
		{"name-asc", []string{"2", "1", "3"}},
		{"name-desc", []string{"3", "1", "2"}},
	}
	for _, tc := range cases {
		if got := idsFor(tc.order); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("sort %q = %v, want %v", tc.order, got, tc.want)
		}
	}
}
