package llm

import (
	"fmt"
	"strings"
	"time"

	"stock-predictor/internal/models"
)

// One price series as a prompt reads it: the bars, the line above them, and whether a
// timestamp means a day rather than a minute.
type Series struct {
	Bars     []models.Bar
	Caption  string
	DateOnly bool
}

func (s Series) Text() string {
	if len(s.Bars) == 0 {
		return "(no series today)"
	}
	return FormatSeries(s.Bars, s.DateOnly)
}

// The horizon each book starts on: a year of weeks for the long book, a week of hours for
// the short one.
func FirstSeries(mode models.Mode) (interval, span string) {
	if mode == models.ModeTrade {
		return "60m", "7d"
	}
	return "1wk", "1y"
}

// What the one escalation buys: the same question over a longer horizon, coarser bars.
func DeepSeries(mode models.Mode) (interval, span string) {
	if mode == models.ModeTrade {
		return "1d", "3mo"
	}
	return "1mo", "3y"
}

func SeriesCaption(interval string) string {
	switch interval {
	case "1wk":
		return "Weekly bars, last year, oldest first"
	case "1mo":
		return "Monthly bars, last three years, oldest first"
	case "60m":
		return "Hourly bars, last week, oldest first"
	case "1d":
		return "Daily bars, last three months, oldest first"
	}
	return "Bars, oldest first"
}

func DateOnly(interval string) bool {
	return interval == "1d" || interval == "1wk" || interval == "1mo"
}

// Weekly folds daily bars into weeks: first open, highest high, lowest low, last close and
// the summed volume. A year of days becomes 52 lines instead of 250.
func Weekly(daily []models.Bar) []models.Bar {
	out := []models.Bar{}
	var cur models.Bar
	var key string
	flush := func() {
		if key != "" {
			out = append(out, cur)
		}
	}
	for _, b := range daily {
		k := weekKey(b.Ts)
		if k == "" {
			continue
		}
		if k != key {
			flush()
			key = k
			cur = b
			continue
		}
		if b.High > cur.High {
			cur.High = b.High
		}
		if b.Low < cur.Low {
			cur.Low = b.Low
		}
		cur.Close = b.Close
		cur.Volume += b.Volume
	}
	flush()
	return out
}

func weekKey(ts string) string {
	if t, err := time.Parse(time.RFC3339, ts); err == nil {
		y, w := t.ISOWeek()
		return fmt.Sprintf("%04d-W%02d", y, w)
	}
	if len(ts) >= 10 {
		return ts[:10]
	}
	return ""
}

// Tail keeps the newest n bars, or everything when the series is shorter.
func Tail(bars []models.Bar, n int) []models.Bar {
	if n <= 0 || len(bars) <= n {
		return bars
	}
	return bars[len(bars)-n:]
}

func FormatSeries(bars []models.Bar, dateOnly bool) string {
	ist := time.FixedZone("IST", 330*60)
	lines := make([]string, len(bars))
	for i, b := range bars {
		ts := b.Ts
		if parsed, err := time.Parse(time.RFC3339, b.Ts); err == nil {
			if dateOnly {
				ts = parsed.In(ist).Format("2006-01-02")
			} else {
				ts = parsed.In(ist).Format("01-02 15:04")
			}
		} else if dateOnly && len(ts) > 10 {
			ts = ts[:10]
		}
		lines[i] = fmt.Sprintf("%s %.2f %.2f %.2f %.2f %d",
			ts, b.Open, b.High, b.Low, b.Close, b.Volume)
	}
	return strings.Join(lines, "\n")
}
