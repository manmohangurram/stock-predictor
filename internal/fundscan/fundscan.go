// Package fundscan is best-fund discovery: a curated list of large equity funds, ranked by what
// they actually returned. A fund you already hold gets its NAV series stored; nothing is proposed
// without a model call. Runs once a day.
package fundscan

import (
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"time"

	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/market"
	"stock-predictor/internal/models"
	"stock-predictor/internal/schedule"
)

// Curated large-cap / flexi / ELSS equity funds, by AMFI scheme code. Extend this list to widen
// the universe; nothing else needs to change.
var Funds = [][2]string{
	{"122639", "Parag Parikh Flexi Cap Fund"},
	{"118955", "HDFC Flexi Cap Fund"},
	{"119723", "SBI ELSS Tax Saver Fund"},
	{"129046", "Motilal Oswal Flexi Cap Fund"},
	{"120843", "Quant Flexi Cap Fund"},
	{"119076", "DSP Flexi Cap Fund"},
	{"120503", "Axis ELSS Tax Saver Fund"},
	{"119292", "Union Flexi Cap Fund"},
	{"144546", "Tata Flexi Cap Fund"},
	{"118535", "Franklin India Flexi Cap Fund"},
}

type Report struct {
	Examined int
	Ranked   int
	Notes    []string
}

func Run(pool *sql.DB, client *http.Client, now time.Time) (Report, error) {
	report := Report{}
	today := schedule.ISTDay(now)
	last, err := repo.For(pool).Settings.Get("fundscan_last")
	if err != nil {
		return report, err
	}
	if last != nil && *last == today {
		return report, nil
	}

	type ranked struct {
		code    string
		name    string
		score   float64
		history market.FundHistory
	}
	histories := []ranked{}
	for _, fund := range Funds {
		code := fund[0]
		report.Examined++
		h, err := market.FetchFundHistory(client, code)
		if err != nil {
			slog.Warn("fund history unavailable", "code", code, "error", err)
			report.Notes = append(report.Notes, fmt.Sprintf("%s: %v", code, err))
			continue
		}
		if len(h.Navs) < 30 {
			slog.Debug("fund skipped: too little history", "code", code, "points", len(h.Navs))
			report.Notes = append(report.Notes, fmt.Sprintf("%s: only %d NAV points", code, len(h.Navs)))
			continue
		}
		if r3, ok := h.TrailingReturn(3.0); ok {
			histories = append(histories, ranked{code, h.Name, r3, h})
		} else if r1, ok := h.TrailingReturn(1.0); ok {
			histories = append(histories, ranked{code, h.Name, r1, h})
		}
	}

	sort.SliceStable(histories, func(i, j int) bool { return histories[i].score > histories[j].score })

	// Only a fund you hold gets a chart: storing 3,400 points for one is history nobody asked for.
	held := map[string]string{}
	funds, err := repo.For(pool).Positions.DistinctFundHoldings()
	if err != nil {
		return report, err
	}
	for _, f := range funds {
		held[f.Symbol] = f.ID
	}
	for _, h := range histories {
		if id, ok := held[h.code]; ok {
			if err := saveNAVHistory(pool, id, h.history); err != nil {
				return report, err
			}
		}
	}
	report.Ranked = len(histories)

	if err := repo.For(pool).Settings.Put("fundscan_last", today, now); err != nil {
		return report, err
	}
	slog.Info("fund scan complete", "examined", report.Examined, "ranked", report.Ranked, "day", today)
	return report, nil
}

// The NAV series as daily bars. A fund has no OHLC, so every price is the NAV and volume is 0.
func saveNAVHistory(pool *sql.DB, instrumentID string, h market.FundHistory) error {
	return repo.For(pool).Bars.Upsert(instrumentID, NAVBars(h))
}

func NAVBars(h market.FundHistory) []models.Bar {
	out := make([]models.Bar, 0, len(h.Navs))
	for _, p := range h.Navs {
		date, _ := p[0].(string)
		nav, _ := p[1].(float64)
		out = append(out, models.Bar{
			Ts: date + "T00:00:00Z", Open: nav, High: nav, Low: nav, Close: nav, Volume: 0,
		})
	}
	return out
}
