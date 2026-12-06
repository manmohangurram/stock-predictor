package news

import "testing"

func targets() []Target {
	return []Target{
		{InstrumentID: "a", Symbol: "INDIGO.NS", Name: "InterGlobe Aviation"},
		{InstrumentID: "b", Symbol: "BHARTIARTL.NS", Name: "Bharti Airtel"},
		{InstrumentID: "c", Symbol: "HDFCBANK.NS", Name: "HDFC Bank"},
		{InstrumentID: "d", Symbol: "ICICIBANK.NS", Name: "ICICI Bank"},
	}
}

func TestTheFullNameMatches(t *testing.T) {
	got := Match("InterGlobe Aviation gains 2% as SpiceJet groundings deepen", targets())
	if len(got) != 1 || got[0] != "a" {
		t.Fatalf("want the one InterGlobe id, got %v", got)
	}
}

func TestADistinctiveFirstWordMatches(t *testing.T) {
	got := Match("Bharti Airtel loses 2.4 million active users", targets())
	if len(got) != 1 || got[0] != "b" {
		t.Fatalf("want the Airtel id, got %v", got)
	}
}

func TestAGenericWordMatchesNobody(t *testing.T) {
	got := Match("Sensex falls for a third session; banks lead the decline", targets())
	if len(got) != 0 {
		t.Fatalf("a generic market sentence named %v", got)
	}
}

func TestTheSymbolIsAWholeWordOnly(t *testing.T) {
	every := []Target{{InstrumentID: "e", Symbol: "ITC.NS", Name: "ITC"}}
	if got := Match("The switch to index funds", every); len(got) != 0 {
		t.Fatalf("ITC was found inside %q: %v", "switch", got)
	}
	if got := Match("ITC beats estimates", every); len(got) != 1 {
		t.Fatalf("ITC was not found as a word: %v", got)
	}
}

// Two tracked companies share a word; a headline naming one must not link the other through its
// ticker.
func TestATickerSharedWithAnotherNameLinksOnlyTheNamedOne(t *testing.T) {
	every := []Target{
		{InstrumentID: "airline", Symbol: "INDIGO.NS", Name: "InterGlobe Aviation"},
		{InstrumentID: "paints", Symbol: "INDIGOPNTS.NS", Name: "Indigo Paints"},
	}
	got := Match("Indigo Paints falls 4% after a block deal", every)
	if len(got) != 1 || got[0] != "paints" {
		t.Fatalf("want only the paints id, got %v", got)
	}
}

func TestAWordTwoTrackedNamesShareLinksNeither(t *testing.T) {
	every := []Target{
		{InstrumentID: "airline", Symbol: "INDIGO.NS", Name: "InterGlobe Aviation"},
		{InstrumentID: "paints", Symbol: "INDIGOPNTS.NS", Name: "Indigo Paints"},
	}
	got := Match("IndiGo grounds thirty flights", every)
	if len(got) != 0 {
		t.Fatalf("an ambiguous word linked %v", got)
	}
}

func TestTheCompanySuffixIsNotRequired(t *testing.T) {
	every := []Target{{InstrumentID: "f", Symbol: "ICIL.NS", Name: "Indo Count Industries Limited"}}
	got := Match("Indo Count Industries rises 3% on a strong quarter", every)
	if len(got) != 1 || got[0] != "f" {
		t.Fatalf("want the one id, got %v", got)
	}
}

func TestUnderCap(t *testing.T) {
	cases := []struct {
		count, cap int64
		want       bool
	}{
		{0, 10, true},
		{9, 10, true},
		{10, 10, false},
		{11, 10, false},
		{0, 0, false},
	}
	for _, c := range cases {
		if got := underCap(c.count, c.cap); got != c.want {
			t.Fatalf("underCap(%d, %d) = %v, want %v", c.count, c.cap, got, c.want)
		}
	}
}

func TestTheCountResetsWhenTheDayRollsOver(t *testing.T) {
	cases := []struct {
		storedDay   string
		storedCount int64
		today       string
		want        int64
	}{
		{"2026-12-04", 7, "2026-12-04", 7},
		{"2026-12-03", 7, "2026-12-04", 0},
		{"", 7, "2026-12-04", 0},
	}
	for _, c := range cases {
		if got := effectiveCount(c.storedDay, c.storedCount, c.today); got != c.want {
			t.Fatalf("effectiveCount(%q, %d, %q) = %d, want %d",
				c.storedDay, c.storedCount, c.today, got, c.want)
		}
	}
}
