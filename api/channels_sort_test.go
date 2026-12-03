package api

import (
	"slices"
	"testing"

	"git.jonis.com.br/jmaurin/fd-airband/config"
)

// TestSortedChannels: frequency first, then the name (label, else id; case ignored), then the id; the input is untouched.
func TestSortedChannels(t *testing.T) {
	in := []config.Channel{
		{ID: "z", FreqHz: 134_000_000, Label: "Centro 3"},
		{ID: "b2", FreqHz: 118_000_000, Label: "torre"},
		{ID: "a1", FreqHz: 118_000_000, Label: "Torre"},
		{ID: "c", FreqHz: 118_000_000, Label: "Apron"},
		{ID: "d", FreqHz: 121_500_000},
		{ID: "a0", FreqHz: 118_000_000, Label: "Torre"},
	}
	got := config.SortedChannels(in)
	var ids []string
	for _, c := range got {
		ids = append(ids, c.ID)
	}
	if want := []string{"c", "a0", "a1", "b2", "d", "z"}; !slices.Equal(ids, want) {
		t.Errorf("order = %v, want %v", ids, want)
	}
	if in[0].ID != "z" {
		t.Error("the configuration slice was reordered")
	}
}
