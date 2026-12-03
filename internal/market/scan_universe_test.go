package market

import "testing"

func TestMergeConstituentsDedupesFirstWinsAndSorts(t *testing.T) {
	large := []Constituent{
		{Symbol: "TCS.NS", Name: "Tata Consultancy"},
		{Symbol: "SBIN.NS", Name: "State Bank"},
	}
	mid := []Constituent{
		{Symbol: "SBIN.NS", Name: "Duplicated"},
		{Symbol: "ABC.NS", Name: "ABC Ltd"},
	}
	got := mergeConstituents(large, mid)
	want := []Constituent{
		{Symbol: "ABC.NS", Name: "ABC Ltd"},
		{Symbol: "SBIN.NS", Name: "State Bank"},
		{Symbol: "TCS.NS", Name: "Tata Consultancy"},
	}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
