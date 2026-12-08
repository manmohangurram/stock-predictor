// Package tape is the evidence a prompt reads about one name: how the volume compares with its own
// average, how old the event is, and which way the price came.
package tape

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"stock-predictor/internal/models"
)

const istOffset = 330 * time.Minute

func day(ts string) string {
	if len(ts) >= 10 {
		return ts[:10]
	}
	return ts
}

// FormatVolume renders a share count the way the prompt reads it: 11.2M, 1.23M, 842K.
func FormatVolume(v int64) string {
	switch {
	case v >= 10_000_000:
		return fmt.Sprintf("%.1fM", float64(v)/1_000_000)
	case v >= 1_000_000:
		return fmt.Sprintf("%.2fM", float64(v)/1_000_000)
	case v >= 1_000:
		return fmt.Sprintf("%.0fK", float64(v)/1_000)
	}
	return fmt.Sprint(v)
}

// EventWindow describes the newest dated headline and what the price did after it.
func EventWindow(bars []models.Bar, headlines []models.Headline, now time.Time) string {
	bars = upTo(bars, now)
	if len(headlines) == 0 {
		return "(no dated event in the last 7 days)"
	}
	h := newest(headlines)
	idx := eventIndex(bars, h.PublishedAt)
	label := fmt.Sprintf("Newest event: %q — %s, %s", clip(h.Title, 90), publisher(h), day(h.PublishedAt))
	switch {
	case idx < 0:
		return label + fmt.Sprintf("\nevent dated %s; no session since", day(h.PublishedAt))
	case idx == 0:
		return label + "\nnot enough history before the event to measure a gap"
	}
	prior := bars[idx-1].Close
	var b strings.Builder
	b.WriteString(label + "\n")
	line := fmt.Sprintf("session %s: gap %+.1f%%", day(bars[idx].Ts), (bars[idx].Open/prior-1)*100)
	if idx >= 20 {
		line += fmt.Sprintf(", volume %.1fx its 20-day average", multiple(bars[idx].Volume, bars[idx-20:idx]))
	}
	b.WriteString(line + "\n")
	b.WriteString("from the prior close: " + path(bars, idx, prior) + "\n")
	fmt.Fprintf(&b, "gap reclaimed: %s\n", yesNo(reclaimed(bars, idx, prior)))
	fmt.Fprintf(&b, "volume since: %s\n", volumeSince(bars))
	fmt.Fprintf(&b, "sessions since the event: %d", len(bars)-1-idx)
	return b.String()
}

// FormatDaily renders the daily bars the prompt reads: OHLCV, oldest first.
func FormatDaily(bars []models.Bar, days int) string {
	start := len(bars) - days
	if start < 0 {
		start = 0
	}
	if start >= len(bars) {
		return "(none)"
	}
	parts := make([]string, 0, len(bars)-start)
	for _, b := range bars[start:] {
		parts = append(parts, fmt.Sprintf("%s O %.2f H %.2f L %.2f C %.2f V %s",
			day(b.Ts), b.Open, b.High, b.Low, b.Close, FormatVolume(b.Volume)))
	}
	return strings.Join(parts, ", ")
}

// MarketContext is what the tape says about the newest event, plus the weekend block when it qualifies.
func MarketContext(bars []models.Bar, headlines []models.Headline, now time.Time) string {
	out := EventWindow(bars, headlines, now)
	if s, ok := WeekendEffect(bars); ok {
		out += "\n" + s.String()
	}
	return out
}

// VolumeNote is the latest session's volume against its own 20-day average.
func VolumeNote(bars []models.Bar) string {
	if len(bars) < 21 {
		return ""
	}
	m := multiple(bars[len(bars)-1].Volume, bars[len(bars)-21:len(bars)-1])
	if m <= 0 {
		return ""
	}
	return fmt.Sprintf("volume %.1fx its 20-day average", m)
}

// EventAgeText is the one-line answer to "how fresh is the newest event".
func EventAgeText(bars []models.Bar, publishedAt string, now time.Time) string {
	if strings.TrimSpace(publishedAt) == "" {
		return ""
	}
	bars = upTo(bars, now)
	idx := eventIndex(bars, publishedAt)
	if idx < 0 {
		return ""
	}
	return fmt.Sprintf("newest event %d sessions ago", len(bars)-1-idx)
}

// Stat is the Friday→Monday distribution for one instrument.
type Stat struct {
	N     int
	Mean  float64
	Up    float64
	Best  float64
	Worst float64
	stdev float64
}

// Significant reports whether the mean is distinguishable from zero at 95% on this sample.
func (s Stat) Significant() bool {
	if s.N < 60 {
		return false
	}
	return math.Abs(s.Mean) >= 1.96*s.stdev/math.Sqrt(float64(s.N))
}

func (s Stat) String() string {
	return fmt.Sprintf("weekend: Fri→Mon over %d Mondays — mean %+.2f%%, up %.0f%%, worst %.1f%%",
		s.N, s.Mean, s.Up*100, s.Worst)
}

// WeekendEffect measures the Friday-to-Monday return over the bars it is given.
func WeekendEffect(bars []models.Bar) (Stat, bool) {
	rets := []float64{}
	for i := 1; i < len(bars); i++ {
		d, err := time.Parse("2006-01-02", day(bars[i].Ts))
		if err != nil {
			continue
		}
		pd, err := time.Parse("2006-01-02", day(bars[i-1].Ts))
		if err != nil {
			continue
		}
		if d.Weekday() != time.Monday || pd.Weekday() != time.Friday || d.Sub(pd) != 72*time.Hour {
			continue
		}
		if bars[i-1].Close <= 0 {
			continue
		}
		rets = append(rets, (bars[i].Close/bars[i-1].Close-1)*100)
	}
	if len(rets) == 0 {
		return Stat{}, false
	}
	s := Stat{N: len(rets), Best: rets[0], Worst: rets[0]}
	sum := 0.0
	up := 0
	for _, r := range rets {
		sum += r
		if r > 0 {
			up++
		}
		s.Best = math.Max(s.Best, r)
		s.Worst = math.Min(s.Worst, r)
	}
	s.Mean = sum / float64(len(rets))
	s.Up = float64(up) / float64(len(rets))
	sq := 0.0
	for _, r := range rets {
		sq += (r - s.Mean) * (r - s.Mean)
	}
	s.stdev = math.Sqrt(sq / float64(len(rets)))
	return s, s.Significant()
}

func upTo(bars []models.Bar, now time.Time) []models.Bar {
	if now.IsZero() || len(bars) == 0 {
		return bars
	}
	today := now.UTC().Add(istOffset).Format("2006-01-02")
	n := len(bars)
	for n > 0 && day(bars[n-1].Ts) > today {
		n--
	}
	return bars[:n]
}

func newest(headlines []models.Headline) models.Headline {
	out := append([]models.Headline(nil), headlines...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].PublishedAt > out[j].PublishedAt })
	return out[0]
}

// A headline before the 15:30 IST close moves that session; anything later moves the next one.
func eventIndex(bars []models.Bar, publishedAt string) int {
	d := day(publishedAt)
	if t, err := time.Parse(time.RFC3339, publishedAt); err == nil {
		ist := t.UTC().Add(istOffset)
		if ist.Format("2006-01-02") == d && ist.Hour()*60+ist.Minute() < 15*60+30 {
			for i := len(bars) - 1; i >= 0; i-- {
				if day(bars[i].Ts) == d {
					return i
				}
			}
		}
	}
	for i := range bars {
		if day(bars[i].Ts) > d {
			return i
		}
	}
	return -1
}

func multiple(v int64, prior []models.Bar) float64 {
	if len(prior) == 0 {
		return 0
	}
	sum := 0.0
	for _, b := range prior {
		sum += float64(b.Volume)
	}
	if sum == 0 {
		return 0
	}
	return float64(v) / (sum / float64(len(prior)))
}

func path(bars []models.Bar, idx int, prior float64) string {
	parts := make([]string, 0, 3)
	for _, k := range []int{1, 3, 5} {
		if idx+k < len(bars) {
			parts = append(parts, fmt.Sprintf("+%dd %+.1f%%", k, (bars[idx+k].Close/prior-1)*100))
		} else {
			parts = append(parts, fmt.Sprintf("+%dd no bar yet", k))
		}
	}
	return strings.Join(parts, ", ")
}

func reclaimed(bars []models.Bar, idx int, prior float64) bool {
	for _, b := range bars[idx+1:] {
		if b.Close >= prior {
			return true
		}
	}
	return false
}

func volumeSince(bars []models.Bar) string {
	if len(bars) < 6 {
		return "not enough history"
	}
	last3 := meanVolume(bars[len(bars)-3:])
	prev3 := meanVolume(bars[len(bars)-6 : len(bars)-3])
	trend := "flat"
	switch {
	case prev3 > 0 && last3 > prev3*1.1:
		trend = "rising"
	case prev3 > 0 && last3 < prev3*0.9:
		trend = "falling"
	}
	start := len(bars) - 20
	if start < 0 {
		start = 0
	}
	base := meanVolume(bars[start:])
	if base == 0 {
		return trend
	}
	return fmt.Sprintf("%.1fx the 20-day average, %s", last3/base, trend)
}

func meanVolume(bars []models.Bar) float64 {
	if len(bars) == 0 {
		return 0
	}
	sum := 0.0
	for _, b := range bars {
		sum += float64(b.Volume)
	}
	return sum / float64(len(bars))
}

func publisher(h models.Headline) string {
	if strings.TrimSpace(h.Publisher) == "" {
		return "unknown"
	}
	return h.Publisher
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func yesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}
