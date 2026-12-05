package wire

import (
	"strings"
	"testing"
)

func TestTheSummaryNamesBothDirections(t *testing.T) {
	line := summaryLine(ReadResult{
		EventClass: "supply",
		Disrupted:  "crude",
		Items: []Item{
			{Symbol: "ONGC.NS", Direction: "up", EffectSessions: 4},
			{Symbol: "INDIGO.NS", Direction: "down", EffectSessions: 12},
		},
	})
	if !strings.Contains(line, "ONGC.NS up") || !strings.Contains(line, "INDIGO.NS down") {
		t.Fatalf("%q", line)
	}
	if !strings.Contains(line, "4 to 12 sessions") || !strings.Contains(line, "supply") {
		t.Fatalf("%q", line)
	}
}

func TestTwoReadsOfOneSymbolKeepTheStrongerMove(t *testing.T) {
	got := mergeItems(
		[]Item{{Symbol: "ONGC.NS", Direction: "up", MovePct: 2}},
		[]Item{{Symbol: "ONGC.NS", Direction: "up", MovePct: 6}, {Symbol: "BPCL.NS", MovePct: 1}},
	)
	if len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	if got[0].MovePct != 6 {
		t.Fatalf("%+v", got)
	}
}

func TestAWatchKeepsTheHigherConfidence(t *testing.T) {
	dst, i := mergeWatch(nil, Watch{Symbol: "INDIGO.NS", Confidence: "low", Note: "a"})
	dst, i = mergeWatch(dst, Watch{Symbol: "INDIGO.NS", Confidence: "medium", Note: "b"})
	if len(dst) != 1 || dst[i].Confidence != "medium" {
		t.Fatalf("%+v", dst)
	}
}

func TestTheAnswerIsCutOutOfAFence(t *testing.T) {
	if got := jsonBlock("```json\n{\"keep\":[]}\n```"); got != `{"keep":[]}` {
		t.Fatalf("%q", got)
	}
}
