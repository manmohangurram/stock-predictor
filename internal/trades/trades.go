// Package trades records real fills: the history row, the position projection and the cash
// movement all move together or not at all.
package trades

import (
	"database/sql"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/models"
	"stock-predictor/internal/rules"
	"stock-predictor/internal/tstamp"
)

type Side string

const (
	SideBuy  Side = "buy"
	SideSell Side = "sell"
)

func ParseSide(s string) (Side, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "buy":
		return SideBuy, nil
	case "sell":
		return SideSell, nil
	}
	return "", fmt.Errorf("side must be buy or sell, got %q", s)
}

type Trade struct {
	ID          string   `json:"id"`
	Symbol      string   `json:"symbol"`
	Name        string   `json:"name"`
	Side        string   `json:"side"`
	Qty         float64  `json:"qty"`
	Price       float64  `json:"price"`
	Realised    *float64 `json:"realised"`
	TradedAt    string   `json:"traded_at"`
	Note        *string  `json:"note"`
	Mode        string   `json:"mode"`
	MarketClose *float64 `json:"market_close"`
}

// When a fill happened. A bare YYYY-MM-DD means that trading day, stamped at the 15:30 IST
// close, so a backfilled record sorts after the morning and before the next day.
func ParseWhen(input string, now time.Time) (time.Time, error) {
	raw := strings.TrimSpace(input)
	if raw == "" {
		return now, nil
	}
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		date, derr := time.Parse("2006-01-02", raw)
		if derr != nil {
			return time.Time{}, fmt.Errorf("date must be YYYY-MM-DD or RFC3339, got %q", raw)
		}
		// 15:30 IST == 10:00 UTC; NSE has no DST, so a fixed offset is exact.
		parsed = time.Date(date.Year(), date.Month(), date.Day(), 15, 30, 0, 0, time.FixedZone("IST", 330*60))
	}
	parsed = parsed.UTC()
	if parsed.After(now.Add(24 * time.Hour)) {
		return time.Time{}, fmt.Errorf("cannot record a fill in the future")
	}
	if parsed.Before(time.Date(1990, 1, 1, 0, 0, 0, 0, time.UTC)) {
		return time.Time{}, fmt.Errorf("that date is before any market this app knows about")
	}
	return parsed, nil
}

func Record(pool *sql.DB, instrumentID string, side Side, qty, price float64, note *string, at *time.Time, mode models.Mode) error {
	err := repo.For(pool).Fills.Record(func(tx *sql.Tx) error {
		if err := RecordOn(tx, instrumentID, side, qty, price, note, at, mode); err != nil {
			slog.Warn("fill refused", "instrument", instrumentID, "side", side, "qty", qty,
				"price", price, "mode", mode, "error", err)
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	slog.Info("fill recorded", "instrument", instrumentID, "side", side, "qty", qty,
		"price", price, "mode", mode, "note", note)
	return nil
}

func RecordOn(tx *sql.Tx, instrumentID string, side Side, qty, price float64, note *string, at *time.Time, mode models.Mode) error {
	q := repo.NewFillTx(tx)
	if !finite(qty) || qty <= 0 {
		return fmt.Errorf("qty must be positive")
	}
	if !finite(price) || price <= 0 {
		return fmt.Errorf("price must be positive")
	}

	// A mutual fund has no intraday exit, so it cannot be a trading-pot fill.
	classRaw, err := q.Class(instrumentID)
	if err != nil {
		return err
	}
	class, err := models.ParseAssetClass(classRaw)
	if err != nil {
		return err
	}
	if !class.PotAllowed(mode) {
		return fmt.Errorf("%s cannot be held in the trading pot — mutual funds are long-term only", class)
	}

	when := time.Now().UTC()
	if at != nil {
		when = *at
	}
	stamp := tstamp.From(when)

	pos, hasOpen, err := q.OpenPosition(instrumentID, string(mode))
	if err != nil {
		return err
	}

	// The position, the trade row and the cash row are written in that order; all or nothing.
	switch side {
	case SideBuy:
		value := qty * price
		purse := rules.BucketFor(class)
		available, err := rules.CashInBucketOn(tx, mode, purse)
		if err != nil {
			return err
		}
		if value > available+1e-9 {
			return fmt.Errorf("cost %.2f exceeds available cash %.2f", value, available)
		}

		if hasOpen {
			newQty := pos.Qty.Float64 + qty
			newCost := (pos.Qty.Float64*pos.Cost.Float64 + value) / newQty
			opened := when
			if pos.OpenedAt.Valid {
				if parsed, err := time.Parse(time.RFC3339, pos.OpenedAt.String); err == nil {
					opened = parsed.UTC()
				}
			}
			started := opened
			if when.Before(started) {
				started = when
			}
			if err := q.AddToPosition(pos.ID, newQty, newCost, started); err != nil {
				return err
			}
		} else if closedID, hasClosed, err := q.ClosedPosition(instrumentID, string(mode)); err != nil {
			return err
		} else if hasClosed {
			if err := q.ReopenPosition(closedID, qty, price, when); err != nil {
				return err
			}
		} else {
			if err := q.CreatePosition(instrumentID, qty, price, when, string(mode)); err != nil {
				return err
			}
		}

		// A fill is a holding: discovery writes active = 0 for a symbol it has only met, and the
		// ledger shows active instruments only.
		if err := q.ActivateInstrument(instrumentID); err != nil {
			return err
		}

		if err := q.InsertFill(instrumentID, string(side), qty, price, sql.NullFloat64{}, when,
			noteColumn(note), string(mode)); err != nil {
			return err
		}
		ref := fmt.Sprintf("buy %v @ %v", qty, price)
		return rules.RecordOn(tx, rules.NewCashEntry{
			Kind: rules.CashBuy, Amount: -value, Reference: ref, Bucket: purse,
		}, stamp, mode)

	case SideSell:
		if !hasOpen {
			return fmt.Errorf("nothing is held to sell")
		}
		if qty > pos.Qty.Float64+1e-9 {
			return fmt.Errorf("cannot sell %v, only %v held", qty, pos.Qty.Float64)
		}
		if pos.OpenedAt.Valid {
			if opened, err := time.Parse(time.RFC3339, pos.OpenedAt.String); err == nil && when.Before(opened.UTC()) {
				return fmt.Errorf("sell date is before the position was opened (%s)", pos.OpenedAt.String)
			}
		}

		realised := qty * (price - pos.Cost.Float64)
		remaining := pos.Qty.Float64 - qty
		if remaining <= 1e-9 {
			// A full exit keeps the row at 0 units and flips the state: the ledger still
			// shows that this holding existed, and the trade history stays whole.
			if err := q.ClosePosition(pos.ID); err != nil {
				return err
			}
		} else {
			if err := q.SetPositionQty(pos.ID, remaining); err != nil {
				return err
			}
		}

		if err := q.InsertFill(instrumentID, string(side), qty, price,
			sql.NullFloat64{Float64: realised, Valid: true}, when, noteColumn(note), string(mode)); err != nil {
			return err
		}
		ref := fmt.Sprintf("sell %v @ %v", qty, price)
		return rules.RecordOn(tx, rules.NewCashEntry{
			Kind: rules.CashSell, Amount: qty * price, Reference: ref, Bucket: rules.BucketFor(class),
		}, stamp, mode)
	}
	return fmt.Errorf("unknown side %q", side)
}

// Edit corrects a recorded fill.
//
// The trade row is rewritten, the position moves by the difference, and the cash difference
// is posted as its own adjust entry — the ledger stays append-only, so a correction is a
// visible event rather than a silent rewrite of history.
//
// An edit on an archived instrument brings it back into the book: correcting a fill is working
// the name again, and leaving it archived would hide the very row that was just corrected.
func Edit(pool *sql.DB, id string, qty, price *float64, at *time.Time) error {
	err := repo.For(pool).Fills.Edit(func(tx *sql.Tx) error {
		if err := EditOn(tx, id, qty, price, at); err != nil {
			slog.Warn("fill edit refused", "id", id, "error", err)
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	slog.Info("fill edited", "id", id)
	return nil
}

func EditOn(tx *sql.Tx, id string, qty, price *float64, at *time.Time) error {
	q := repo.NewFillTx(tx)
	fill, err := q.FillForEdit(id)
	if err == sql.ErrNoRows {
		return fmt.Errorf("no fill %s", id)
	}
	if err != nil {
		return err
	}
	mode, err := models.ParseMode(fill.Mode)
	if err != nil {
		return err
	}
	side, err := ParseSide(fill.Side)
	if err != nil {
		return err
	}
	newQty, newPrice := fill.Qty, fill.Price
	if qty != nil {
		newQty = *qty
	}
	if price != nil {
		newPrice = *price
	}
	if !finite(newQty) || newQty <= 0 {
		return fmt.Errorf("qty must be positive")
	}
	if !finite(newPrice) || newPrice <= 0 {
		return fmt.Errorf("price must be positive")
	}
	when := time.Now().UTC()
	if at != nil {
		when = *at
	} else if parsed, err := time.Parse(time.RFC3339, fill.TradedAt); err == nil {
		when = parsed.UTC()
	}

	class, err := instrumentClass(q, fill.InstrumentID)
	if err != nil {
		return err
	}
	pos, err := q.PositionForFill(fill.InstrumentID, string(mode))
	if err != nil {
		return err
	}

	oldValue := fill.Qty * fill.Price
	newValue := newQty * newPrice
	// A fill is a movement of units and of money; an edit moves the difference.
	var deltaUnits, deltaCash float64
	if side == SideBuy {
		deltaUnits = newQty - fill.Qty
		deltaCash = oldValue - newValue
	} else {
		deltaUnits = fill.Qty - newQty
		deltaCash = newValue - oldValue
	}
	if pos.Qty.Float64+deltaUnits < -1e-9 {
		return fmt.Errorf("that edit would leave %.3f units held, which is less than nothing", pos.Qty.Float64+deltaUnits)
	}

	if pos.ID != "" {
		newHeld := pos.Qty.Float64 + deltaUnits
		newCost := pos.Cost.Float64
		if side == SideBuy && newHeld > 1e-9 {
			basis := pos.Qty.Float64*pos.Cost.Float64 + newValue - oldValue
			newCost = math.Max(basis/newHeld, 0)
		}
		state := "closed"
		if newHeld > 1e-9 {
			state = "open"
		}
		if err := q.SetPositionTotals(pos.ID, newHeld, newCost, state); err != nil {
			return err
		}
	}

	var realised *float64
	if side == SideSell {
		r := newQty * (newPrice - pos.Cost.Float64)
		realised = &r
	}
	if err := q.CorrectFill(id, newQty, newPrice, floatColumn(realised), when); err != nil {
		return err
	}

	if math.Abs(deltaCash) > 1e-9 {
		// Money back when the fill was overstated, more when it was understated.
		if err := rules.RecordOn(tx, rules.NewCashEntry{
			Kind: rules.CashAdjust, Amount: deltaCash, Reference: fmt.Sprintf("correct fill %s", id),
			Bucket: rules.BucketFor(class),
		}, tstamp.From(when), mode); err != nil {
			return err
		}
	}

	// Correcting a fill means the book is being worked again, so the instrument comes back.
	if err := q.RestoreInstrument(fill.InstrumentID); err != nil {
		return err
	}
	return nil
}

// Delete removes a fill entirely: the position moves back by exactly what the fill moved it,
// the money difference is posted as its own adjust entry, and a decision the fill satisfied
// returns to pending.
func Delete(pool *sql.DB, id string) error {
	err := repo.For(pool).Fills.Delete(func(tx *sql.Tx) error {
		if err := DeleteOn(tx, id); err != nil {
			slog.Warn("fill delete refused", "id", id, "error", err)
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	slog.Info("fill deleted", "id", id)
	return nil
}

func instrumentClass(q *repo.FillTx, instrumentID string) (models.AssetClass, error) {
	raw, err := q.Class(instrumentID)
	if err != nil {
		return "", err
	}
	return models.ParseAssetClass(raw)
}

func DeleteOn(tx *sql.Tx, id string) error {
	q := repo.NewFillTx(tx)
	fill, err := q.FillForDelete(id)
	if err == sql.ErrNoRows {
		return fmt.Errorf("no fill %s", id)
	}
	if err != nil {
		return err
	}
	mode, err := models.ParseMode(fill.Mode)
	if err != nil {
		return err
	}
	side, err := ParseSide(fill.Side)
	if err != nil {
		return err
	}
	class, err := instrumentClass(q, fill.InstrumentID)
	if err != nil {
		return err
	}
	value := fill.Qty * fill.Price

	pos, err := q.PositionForFill(fill.InstrumentID, string(mode))
	if err != nil {
		return err
	}

	// Undo: a buy gives its units back, a sell returns the units it took.
	deltaUnits := -fill.Qty
	if side == SideSell {
		deltaUnits = fill.Qty
	}
	if pos.Qty.Float64+deltaUnits < -1e-9 {
		return fmt.Errorf("deleting this fill would leave %.3f units held — sell or correct the later fills first", pos.Qty.Float64+deltaUnits)
	}

	if pos.ID != "" {
		newHeld := pos.Qty.Float64 + deltaUnits
		newCost := pos.Cost.Float64
		if side == SideBuy && newHeld > 1e-9 {
			basis := pos.Qty.Float64*pos.Cost.Float64 - value
			newCost = math.Max(basis/newHeld, 0)
		}
		state := "closed"
		if newHeld > 1e-9 {
			state = "open"
		}
		if err := q.SetPositionTotals(pos.ID, newHeld, newCost, state); err != nil {
			return err
		}
	}

	// The money comes back the way it went out: a deleted buy refunds, a deleted sell charges.
	cash := value
	if side == SideSell {
		cash = -value
	}
	if math.Abs(cash) > 1e-9 {
		if err := rules.RecordOn(tx, rules.NewCashEntry{
			Kind: rules.CashAdjust, Amount: cash, Reference: fmt.Sprintf("delete fill %s", id),
			Bucket: rules.BucketFor(class),
		}, tstamp.Now(), mode); err != nil {
			return err
		}
	}

	if err := q.DeleteFill(id); err != nil {
		return err
	}

	// A fill that satisfied a decision no longer exists, so the decision is pending again.
	if fill.Note.Valid {
		if rest, ok := strings.CutPrefix(fill.Note.String, "decision "); ok {
			if decision := strings.TrimSpace(rest); decision != "" {
				if err := q.ReopenSignal(decision); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// History is the ledger list. A mode of nil means every book; the dashboard asks for one book, so
// its recent fills are already the ones the reader is looking at.
func History(pool *sql.DB, instrumentID *string, mode *models.Mode, limit int64) ([]Trade, error) {
	var modeArg *string
	if mode != nil {
		m := string(*mode)
		modeArg = &m
	}
	stored, err := repo.For(pool).Fills.History(instrumentID, modeArg, limit)
	if err != nil {
		return nil, err
	}
	out := []Trade{}
	for _, row := range stored {
		t := Trade{
			ID: row.ID, Symbol: row.Symbol, Name: row.Name, Side: row.Side, Qty: row.Qty,
			Price: row.Price, TradedAt: row.TradedAt, Mode: row.Mode,
		}
		if row.Realised.Valid {
			v := row.Realised.Float64
			t.Realised = &v
		}
		if row.Note.Valid {
			v := row.Note.String
			t.Note = &v
		}
		if row.MarketClose.Valid {
			v := row.MarketClose.Float64
			t.MarketClose = &v
		}
		out = append(out, t)
	}
	return out, nil
}

func RealisedIn(pool *sql.DB, mode models.Mode) (float64, error) {
	return repo.For(pool).Fills.RealisedTotal(string(mode))
}

func noteColumn(note *string) sql.NullString {
	if note == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: *note, Valid: true}
}

func floatColumn(v *float64) sql.NullFloat64 {
	if v == nil {
		return sql.NullFloat64{}
	}
	return sql.NullFloat64{Float64: *v, Valid: true}
}

func finite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}
