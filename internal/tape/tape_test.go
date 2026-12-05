package tape

import (
	"strings"
	"testing"
	"time"

	"stock-predictor/internal/models"
)

func bar(d string, open, high, low, close float64, v int64) models.Bar {
	return models.Bar{Ts: d + "T00:00:00+00:00", Open: open, High: high, Low: low, Close: close, Volume: v}
}

func flat(start string, n int, close float64, v int64) []models.Bar {
	t, err := time.Parse("2006-01-02", start)
	if err != nil {
		panic(err)
	}
	out := make([]models.Bar, n)
	for i := range out {
		d := t.AddDate(0, 0, i).Format("2006-01-02")
		out[i] = bar(d, close, close, close, close, v)
	}
	return out
}

func headline(title string, publishedAt string) models.Headline {
	return models.Headline{ID: 1, Title: title, Publisher: "Reuters", PublishedAt: publishedAt}
}

func TestTheEventWindowShowsTheGapTheVolumeAndThePath(t *testing.T) {
	bars := flat("2023-12-18", 20, 900, 1_000_000)
	bars = append(bars,
		bar("2024-01-17", 824.4, 830, 820, 824.4, 7_000_000),
		bar("2024-01-18", 828, 830, 790, 797, 4_000_000),
		bar("2024-01-19", 795, 800, 780, 789, 3_000_000),
		bar("2024-01-22", 790, 792, 775, 780, 3_000_000),
		bar("2024-01-23", 781, 795, 778, 790, 2_500_000),
		bar("2024-01-24", 788, 792, 780, 785, 2_000_000),
	)
	got := EventWindow(bars, []models.Headline{headline("HDFC Bank Q3 net profit misses estimates", "2024-01-16T12:00:00Z")}, time.Time{})
	for _, want := range []string{
		"HDFC Bank Q3 net profit misses estimates",
		"session 2024-01-17: gap -8.4%",
		"volume 7.0x its 20-day average",
		"+1d -11.4%",
		"+3d -13.3%",
		"+5d -12.8%",
		"gap reclaimed: no",
		"sessions since the event: 5",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
}

func TestAGapThatIsReclaimedSaysSo(t *testing.T) {
	bars := flat("2023-12-18", 20, 900, 1_000_000)
	bars = append(bars,
		bar("2024-01-17", 855, 860, 850, 855, 3_000_000),
		bar("2024-01-18", 860, 905, 858, 902, 3_000_000),
	)
	got := EventWindow(bars, []models.Headline{headline("A result", "2024-01-16T12:00:00Z")}, time.Time{})
	if !strings.Contains(got, "gap reclaimed: yes") {
		t.Fatalf("expected a reclaim:\n%s", got)
	}
}

func TestAnEventWithNoSessionSince(t *testing.T) {
	bars := flat("2023-12-18", 21, 900, 1_000_000)
	got := EventWindow(bars, []models.Headline{headline("A late story", "2024-01-20T12:00:00Z")}, time.Time{})
	if !strings.Contains(got, "no session since") {
		t.Fatalf("expected no session:\n%s", got)
	}
}

func TestAPreOpenHeadlineMovesItsOwnSession(t *testing.T) {
	bars := flat("2023-12-18", 20, 900, 1_000_000)
	bars = append(bars,
		bar("2024-01-16", 900, 905, 895, 900, 1_000_000),
		bar("2024-01-17", 945, 950, 940, 945, 5_000_000),
	)
	// 02:30 UTC is 08:00 IST, before the 15:30 close, so the 17 Jan session carries it.
	got := EventWindow(bars, []models.Headline{headline("A pre-open result", "2024-01-17T02:30:00Z")}, time.Time{})
	if !strings.Contains(got, "session 2024-01-17: gap +5.0%") {
		t.Fatalf("expected the same session:\n%s", got)
	}
}

func TestAShortHistoryOmitsTheVolumeMultiple(t *testing.T) {
	bars := flat("2024-01-01", 5, 900, 1_000_000)
	bars = append(bars, bar("2024-01-08", 830, 835, 820, 830, 5_000_000))
	got := EventWindow(bars, []models.Headline{headline("Early days", "2024-01-07T12:00:00Z")}, time.Time{})
	if strings.Contains(got, "session 2024-01-08: gap -7.8%, volume") {
		t.Fatalf("volume multiple should be omitted:\n%s", got)
	}
	if !strings.Contains(got, "session 2024-01-08: gap -7.8%") {
		t.Fatalf("gap still reported:\n%s", got)
	}
}

func TestWeekendEffectSkipsAHolidayMonday(t *testing.T) {
	bars := []models.Bar{}
	base := time.Date(2023, 1, 6, 0, 0, 0, 0, time.UTC)
	for w := 0; w < 65; w++ {
		fri := base.AddDate(0, 0, 7*w)
		mon := fri.AddDate(0, 0, 3)
		bars = append(bars, bar(fri.Format("2006-01-02"), 100, 100, 100, 100, 1000))
		if w == 10 {
			continue
		}
		bars = append(bars, bar(mon.Format("2006-01-02"), 100.5, 100.5, 100.5, 100.5, 1000))
	}
	s, ok := WeekendEffect(bars)
	if !ok {
		t.Fatalf("a consistent +0.5%% weekend should be significant: %+v", s)
	}
	if s.N >= 65 {
		t.Fatalf("the holiday Monday must reduce the count: %d", s.N)
	}
}

func TestWeekendEffectIgnoresASampleTooSmallToBeSignificant(t *testing.T) {
	bars := []models.Bar{}
	base := time.Date(2023, 1, 6, 0, 0, 0, 0, time.UTC)
	for w := 0; w < 12; w++ {
		fri := base.AddDate(0, 0, 7*w)
		mon := fri.AddDate(0, 0, 3)
		bars = append(bars, bar(fri.Format("2006-01-02"), 100, 100, 100, 100, 1000))
		bars = append(bars, bar(mon.Format("2006-01-02"), 101, 101, 101, 101, 1000))
	}
	if _, ok := WeekendEffect(bars); ok {
		t.Fatal("twelve Mondays is not a significant sample")
	}
}

func TestWeekendEffectIgnoresANoisySample(t *testing.T) {
	bars := []models.Bar{}
	base := time.Date(2023, 1, 6, 0, 0, 0, 0, time.UTC)
	for w := 0; w < 65; w++ {
		fri := base.AddDate(0, 0, 7*w)
		mon := fri.AddDate(0, 0, 3)
		close := 101.0
		if w%2 == 1 {
			close = 99.0
		}
		bars = append(bars, bar(fri.Format("2006-01-02"), 100, 100, 100, 100, 1000))
		bars = append(bars, bar(mon.Format("2006-01-02"), close, close, close, close, 1000))
	}
	if _, ok := WeekendEffect(bars); ok {
		t.Fatal("a mean of zero on a wide sample is not a weekend effect")
	}
}

func TestFormatVolume(t *testing.T) {
	for in, want := range map[int64]string{
		11_200_000: "11.2M",
		1_230_000:  "1.23M",
		842_000:    "842K",
		930:        "930",
	} {
		if got := FormatVolume(in); got != want {
			t.Fatalf("%d: %q, want %q", in, got, want)
		}
	}
}
