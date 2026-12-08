// Package ledger answers what the holdings tables show.
//
// A position that has been sold down to zero is still part of the record, so it stays in the
// ledger until its instrument is archived — the row then reads 0 units instead of disappearing
// the moment the last unit is sold.
package ledger

import (
	"database/sql"
	"strings"

	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/models"
)

type PositionRow struct {
	ID              string   `json:"id"`
	Symbol          string   `json:"symbol"`
	Name            string   `json:"name"`
	Class           string   `json:"class"`
	Qty             float64  `json:"qty"`
	AvgCost         float64  `json:"avg_cost"`
	LTP             *float64 `json:"ltp"`
	Value           *float64 `json:"value"`
	Stop            *float64 `json:"stop"`
	Target          *float64 `json:"target"`
	TargetProfitPct *float64 `json:"target_profit_pct"`
	State           string   `json:"state"`
	TimingNote      string   `json:"timing_note"`
}

// Positions returns open and closed rows. Archiving an instrument is the only thing that
// removes a row from the ledger; a full sale only flips its state.
func Positions(pool *sql.DB, mode models.Mode) ([]PositionRow, error) {
	rows, err := repo.For(pool).Positions.LedgerRows(string(mode))
	if err != nil {
		return nil, err
	}

	out := []PositionRow{}
	for _, r := range rows {
		row := PositionRow{
			ID: r.ID, Symbol: r.Symbol, Name: r.Name, Qty: r.Qty, AvgCost: r.AvgCost, State: r.State,
		}
		class, err := models.ParseAssetClass(r.Class)
		if err != nil {
			class = models.ClassStock
		}
		row.Class = string(class)
		row.TimingNote = class.TimingNote()
		if r.Stop.Valid {
			row.Stop = &r.Stop.Float64
		}
		if r.Target.Valid {
			row.Target = &r.Target.Float64
		}
		if r.TargetProfitPct.Valid {
			row.TargetProfitPct = &r.TargetProfitPct.Float64
		}
		if r.LTP.Valid {
			row.LTP = &r.LTP.Float64
			value := r.LTP.Float64 * r.Qty
			row.Value = &value
		}
		out = append(out, row)
	}
	return out, nil
}

// OpenPositionFor finds the live holding for a symbol in either pot, which is what an
// instrument page needs: the same name can be held long-term or short-term.
func OpenPositionFor(pool *sql.DB, symbol string) (*PositionRow, error) {
	for _, mode := range []models.Mode{models.ModeLong, models.ModeTrade} {
		rows, err := Positions(pool, mode)
		if err != nil {
			return nil, err
		}
		for i := range rows {
			if strings.EqualFold(rows[i].Symbol, symbol) && rows[i].State == "open" {
				return &rows[i], nil
			}
		}
	}
	return nil, nil
}
