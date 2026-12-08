package rules

import (
	"database/sql"
	"strings"
	"time"

	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/schedule"
)

// The three purses a pause can name, in the order the settings page shows them.
const (
	PurseStock = "stock"
	PurseFund  = "mf"
	PurseTrade = "trade"
)

var Purses = []string{PurseStock, PurseFund, PurseTrade}

// One purse's window. It is active inside its own dates and lapses on its own.
type PauseSpan struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Active bool   `json:"active"`
}

// The pause is per purse: long-term stocks can be self-funded while the short-term book keeps
// buying with new money. The dates are IST calendar days, the unit the scheduler already uses.
type PauseWindow struct {
	Reason string               `json:"reason"`
	Purses map[string]PauseSpan `json:"purses"`
	Active bool                 `json:"active"`
}

// Whether this purse is inside its window. A purse with no dates is free to buy.
func (w PauseWindow) Pauses(purse string) bool {
	span, ok := w.Purses[purse]
	return ok && span.Active
}

const pauseDay = "2006-01-02"

func pauseKey(purse, edge string) string {
	return "pause_" + purse + "_" + edge
}

func PauseFor(pool *sql.DB, now time.Time) (PauseWindow, error) {
	reason, err := Setting(pool, "pause_reason")
	if err != nil {
		return PauseWindow{}, err
	}
	w := PauseWindow{Reason: strings.TrimSpace(orEmpty(reason)), Purses: map[string]PauseSpan{}}
	today := schedule.ISTDay(now)
	for _, purse := range Purses {
		from, err := Setting(pool, pauseKey(purse, "from"))
		if err != nil {
			return PauseWindow{}, err
		}
		to, err := Setting(pool, pauseKey(purse, "to"))
		if err != nil {
			return PauseWindow{}, err
		}
		span := PauseSpan{From: strings.TrimSpace(orEmpty(from)), To: strings.TrimSpace(orEmpty(to))}
		if span.From != "" && span.To != "" {
			span.Active = span.From <= today && today <= span.To
		}
		w.Purses[purse] = span
		w.Active = w.Active || span.Active
	}
	return w, nil
}

// The patch a settings write carries. A purse it does not name is left alone.
type PauseSpanPatch struct {
	From *string `json:"from"`
	To   *string `json:"to"`
}

type PausePatch struct {
	Reason *string                   `json:"reason"`
	Purses map[string]PauseSpanPatch `json:"purses"`
}

func SetPause(pool *sql.DB, patch PausePatch) error {
	if patch.Reason != nil {
		if v := strings.TrimSpace(*patch.Reason); v == "" {
			if err := deleteSetting(pool, "pause_reason"); err != nil {
				return SettingsError{Code: ErrInvalidAmount}
			}
		} else if err := putSetting(pool, "pause_reason", v); err != nil {
			return SettingsError{Code: ErrInvalidAmount}
		}
	}
	for purse, span := range patch.Purses {
		if !validPurse(purse) {
			return SettingsError{Message: "a pause names stock, mf or trade, not " + purse}
		}
		if span.From != nil {
			if err := writeDay(pool, pauseKey(purse, "from"), *span.From); err != nil {
				return err
			}
		}
		if span.To != nil {
			if err := writeDay(pool, pauseKey(purse, "to"), *span.To); err != nil {
				return err
			}
		}
		// A half-written window is no window: it would sit in the table looking like a rule.
		from, err := Setting(pool, pauseKey(purse, "from"))
		if err != nil {
			return SettingsError{Code: ErrInvalidAmount}
		}
		to, err := Setting(pool, pauseKey(purse, "to"))
		if err != nil {
			return SettingsError{Code: ErrInvalidAmount}
		}
		f, t := strings.TrimSpace(orEmpty(from)), strings.TrimSpace(orEmpty(to))
		if f == "" || t == "" {
			for _, edge := range []string{"from", "to"} {
				if err := deleteSetting(pool, pauseKey(purse, edge)); err != nil {
					return SettingsError{Code: ErrInvalidAmount}
				}
			}
			continue
		}
		if t < f {
			return SettingsError{Message: purse + ": pause end is before its start"}
		}
	}
	return nil
}

func writeDay(pool *sql.DB, key, raw string) error {
	v := strings.TrimSpace(raw)
	if v == "" {
		if err := deleteSetting(pool, key); err != nil {
			return SettingsError{Code: ErrInvalidAmount}
		}
		return nil
	}
	if _, err := time.Parse(pauseDay, v); err != nil {
		return SettingsError{Message: key + " must be a date (YYYY-MM-DD)"}
	}
	if err := putSetting(pool, key, v); err != nil {
		return SettingsError{Code: ErrInvalidAmount}
	}
	return nil
}

func validPurse(purse string) bool {
	for _, known := range Purses {
		if purse == known {
			return true
		}
	}
	return false
}

func orEmpty(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func deleteSetting(pool *sql.DB, key string) error {
	return repo.For(pool).Settings.Delete(key)
}
