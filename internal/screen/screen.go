// Package screen decides whether a falling name has turned: the calm uptrend the watchlist exists
// to find. It is pure arithmetic over a close series, so it can be tested without a database or a
// network.
package screen

import "math"

// Sessions of history the twelve-month return needs.
const need = 252

// Result is the numbers behind the verdict, so a row can say why it is watched.
type Result struct {
	Steady      bool    `json:"steady"`
	Close       float64 `json:"close"`
	SMA50       float64 `json:"sma50"`
	SMA200      float64 `json:"sma200"`
	Rising      bool    `json:"rising"`
	Ret3m       float64 `json:"ret3m"`
	Ret6m       float64 `json:"ret6m"`
	Ret12m      float64 `json:"ret12m"`
	Drawdown    float64 `json:"drawdown"`
	UpWeeks     float64 `json:"up_weeks"`
	VolPct      float64 `json:"vol_pct"`
	AtrsAbove50 float64 `json:"atrs_above_50"`
	FromHigh    float64 `json:"from_high"`
	Sessions    int     `json:"sessions"`
	Score       float64 `json:"score"`
}

// Evaluate reads the last year of closes, oldest first. ok is false when there is not enough
// history to make the claim.
func Evaluate(closes []float64) (Result, bool) {
	if len(closes) < need {
		return Result{}, false
	}
	for _, c := range closes {
		if math.IsNaN(c) || math.IsInf(c, 0) || c <= 0 {
			return Result{}, false
		}
	}
	last := len(closes) - 1
	close := closes[last]
	sma50, ok1 := mean(closes, 50)
	sma200, ok2 := mean(closes, 200)
	prev200, ok3 := meanAt(closes, last-20, 200)
	if !ok1 || !ok2 || !ok3 {
		return Result{}, false
	}
	high, sessions := highAndSessions(closes, need)
	low := math.MaxFloat64
	for _, c := range closes[len(closes)-need:] {
		low = math.Min(low, c)
	}
	vol := meanAbsChange(closes, 20)
	r := Result{
		Close:       close,
		SMA50:       sma50,
		SMA200:      sma200,
		Rising:      sma200 > prev200,
		Ret3m:       closes[last]/closes[last-63] - 1,
		Ret6m:       closes[last]/closes[last-126] - 1,
		Ret12m:      close/closes[len(closes)-need] - 1,
		FromHigh:    close / high,
		Drawdown:    1 - close/high,
		UpWeeks:     upWeeks(closes, 52),
		VolPct:      vol / close * 100,
		AtrsAbove50: 0,
		Sessions:    sessions,
	}
	if r.VolPct > 0 {
		r.AtrsAbove50 = (close - sma50) / vol
		r.Score = r.Ret6m / (r.VolPct / 100)
	}
	r.Steady = r.Rising &&
		close > sma50 && sma50 > sma200 &&
		r.Ret3m > 0 && r.Ret6m > 0 && r.Ret12m > 0 &&
		r.FromHigh >= 0.75 && close/low >= 1.25 &&
		r.Drawdown <= 0.20 &&
		r.UpWeeks >= 0.54 &&
		r.VolPct <= 6 &&
		r.AtrsAbove50 <= 3
	return r, true
}

func mean(closes []float64, n int) (float64, bool) {
	return meanAt(closes, len(closes)-1, n)
}

func meanAt(closes []float64, end, n int) (float64, bool) {
	if n <= 0 || end+1 < n {
		return 0, false
	}
	sum := 0.0
	for _, c := range closes[end-n+1 : end+1] {
		sum += c
	}
	return sum / float64(n), true
}

// The highest close in the window and how many sessions ago it was.
func highAndSessions(closes []float64, n int) (float64, int) {
	high := 0.0
	at := len(closes) - 1
	for i := len(closes) - n; i < len(closes); i++ {
		if closes[i] > high {
			high = closes[i]
			at = i
		}
	}
	return high, len(closes) - 1 - at
}

// The share of the last weeks whose close rose over their own start.
func upWeeks(closes []float64, weeks int) float64 {
	up, total := 0, 0
	for end := len(closes) - 1; end-5 >= 0 && total < weeks; end -= 5 {
		if closes[end] > closes[end-5] {
			up++
		}
		total++
	}
	if total == 0 {
		return 0
	}
	return float64(up) / float64(total)
}

// Mean absolute day-over-day move, the volatility the ATR rules speak of without needing highs
// and lows.
func meanAbsChange(closes []float64, n int) float64 {
	if len(closes) < 2 {
		return 0
	}
	if n > len(closes)-1 {
		n = len(closes) - 1
	}
	sum := 0.0
	for i := len(closes) - n; i < len(closes); i++ {
		sum += math.Abs(closes[i] - closes[i-1])
	}
	return sum / float64(n)
}
