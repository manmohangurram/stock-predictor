package llm

import (
	"database/sql"
	"sort"
	"strings"
	"time"

	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/models"
)

// Order-independent fingerprint of what the model would actually read: title + url. A
// re-published title under a new url is new information; the same url is not.
func Fingerprint(headlines []models.Headline) string {
	parts := make([]string, len(headlines))
	for i, h := range headlines {
		parts[i] = strings.TrimSpace(h.Title) + "\x1f" + strings.TrimSpace(h.URL)
	}
	sort.Strings(parts)
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p)
		b.WriteString("\n")
	}
	return hex(sha256sum(b.String()))
}

// True when the model has already answered for exactly this headline set.
func Unchanged(pool *sql.DB, instrumentID string, fp string) (bool, error) {
	stored, ok, err := repo.For(pool).Memos.Fingerprint(instrumentID)
	if err != nil || !ok {
		return false, err
	}
	return stored == fp, nil
}

// How the per-instrument call gate decides.
type CallGate struct {
	MinMove float64
}

func DefaultCallGate() CallGate {
	return CallGate{MinMove: 2.0}
}

// True when the model should be consulted for this instrument at this price and time.
func ShouldCall(pool *sql.DB, instrumentID string, price float64, now time.Time, gate CallGate, headlinesChanged bool) (bool, error) {
	if headlinesChanged {
		return true, nil
	}
	state, ok, err := repo.For(pool).Memos.State(instrumentID)
	if err != nil {
		return false, err
	}
	if !ok {
		return true, nil // never asked: ask
	}
	if !state.LastPrice.Valid {
		return true, nil
	}
	diff := price - state.LastPrice.Float64
	if diff < 0 {
		diff = -diff
	}
	return diff >= gate.MinMove, nil
}

// Recorded after every attempt, success or failure: a failing call must not loop every
// tick.
func RecordMemoCall(pool *sql.DB, instrumentID string, price float64, now time.Time, headlineFP string) error {
	return repo.For(pool).Memos.RecordCall(instrumentID, headlineFP, price, now)
}

func Remember(pool *sql.DB, instrumentID string, fp string) error {
	return repo.For(pool).Memos.Remember(instrumentID, fp, time.Now())
}
