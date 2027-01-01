package repo

import (
	"database/sql"
	"math"
	"strings"
	"time"

	"stock-predictor/internal/ids"
	"stock-predictor/internal/models"
	"stock-predictor/internal/tstamp"
)

type InternalError struct{ Err error }

func (e *InternalError) Error() string { return e.Err.Error() }

func (e *InternalError) Unwrap() error { return e.Err }

type DashboardTag struct {
	Signals     string
	Trades      string
	Ledger      string
	Positions   string
	Instruments string
	Bars        string
	Settings    string
	Pending     int64
}

type DecisionTag struct {
	MaxCreated string
	Pause      string
	CashMax    string
	Count      int64
	Pending    int64
	Approved   int64
	Rejected   int64
	CashSum    sql.NullFloat64
	IPOSum     sql.NullFloat64
}

type Fingerprints struct{ db *sql.DB }

func NewFingerprints(db *sql.DB) *Fingerprints { return &Fingerprints{db: db} }

func (f *Fingerprints) Dashboard(mode string) (DashboardTag, error) {
	var t DashboardTag
	err := f.db.QueryRow(
		`SELECT (SELECT COALESCE(MAX(created_at),'') || ':' || COUNT(*) FROM signals WHERE mode = ?) AS signals,
                (SELECT COUNT(*) FROM signals WHERE mode = ? AND status = 'pending') AS pending,
                (SELECT COALESCE(MAX(traded_at),'') || ':' || COUNT(*) || ':'
                        || COALESCE(SUM(qty * price), 0) || ':' || COALESCE(SUM(COALESCE(realised, 0)), 0)
                   FROM trades WHERE mode = ?) AS trades,
                (SELECT COALESCE(MAX(ts),'') || ':' || COUNT(*) || ':' || COALESCE(SUM(amount), 0)
                   FROM cash_ledger WHERE mode = ?) AS ledger,
                (SELECT COALESCE(group_concat(id || ':' || qty || ':' || avg_cost || ':'
                         || COALESCE(stop, '') || ':' || COALESCE(target, '') || ':' || state), '')
                   FROM positions WHERE mode = ?) AS positions,
                (SELECT COALESCE(group_concat(id || ':' || symbol || ':' || class || ':' || name || ':'
                         || active), '') FROM instruments) AS instruments,
                (SELECT COALESCE(MAX(ts),'') || ':' || COUNT(*) || ':' || COALESCE(SUM(close), 0)
                   FROM bars) AS bars,
                (SELECT COALESCE(group_concat(key || '=' || value), '') FROM settings) AS settings`,
		mode, mode, mode, mode, mode,
	).Scan(&t.Signals, &t.Pending, &t.Trades, &t.Ledger, &t.Positions, &t.Instruments,
		&t.Bars, &t.Settings)
	return t, err
}

func (f *Fingerprints) Decisions() (DecisionTag, error) {
	var t DecisionTag
	err := f.db.QueryRow(
		`SELECT COUNT(*), COALESCE(MAX(created_at), ''),
                COALESCE(SUM(CASE WHEN status = 'pending' THEN 1 ELSE 0 END), 0),
                COALESCE(SUM(CASE WHEN status = 'approved' THEN 1 ELSE 0 END), 0),
                COALESCE(SUM(CASE WHEN status = 'rejected' THEN 1 ELSE 0 END), 0)
         FROM signals`,
	).Scan(&t.Count, &t.MaxCreated, &t.Pending, &t.Approved, &t.Rejected)
	if err != nil {
		return t, err
	}
	if err := f.db.QueryRow(
		`SELECT COALESCE(MAX(ts), ''), COALESCE(SUM(amount), 0) FROM cash_ledger`,
	).Scan(&t.CashMax, &t.CashSum); err != nil {
		return t, err
	}
	if err := f.db.QueryRow(
		`SELECT COALESCE(SUM(amount), 0) FROM ipo_applications WHERE status = 'pending'`,
	).Scan(&t.IPOSum); err != nil {
		return t, err
	}
	err = f.db.QueryRow(
		`SELECT COALESCE(group_concat(key || '=' || value), '') FROM settings WHERE key LIKE 'pause%'`,
	).Scan(&t.Pause)
	return t, err
}

type InstrumentState struct {
	ID       string
	Active   int64
	Archived sql.NullString
}

type InstrumentDetail struct {
	ID           string
	Symbol       string
	Class        string
	Name         string
	Currency     string
	TargetProfit sql.NullFloat64
	Active       int64
	Archived     sql.NullString
}

type ArchivedInstrument struct {
	ID          string
	Symbol      string
	Name        string
	Class       string
	Fills       int64
	Decisions   int64
	LastFill    sql.NullString
	Realised    float64
	NetInvested float64
}

type RefundRow struct {
	Mode  string
	Spent float64
	Got   float64
}

func (r *Instruments) IDBySymbolExact(symbol string) (string, error) {
	var id string
	err := r.db.QueryRow("SELECT id FROM instruments WHERE symbol = ?", symbol).Scan(&id)
	return id, err
}

func (r *Instruments) IDAndClassBySymbol(symbol string) (string, string, error) {
	var id, class string
	err := r.db.QueryRow("SELECT id, class FROM instruments WHERE symbol = ?", symbol).Scan(&id, &class)
	return id, class, err
}

func (r *Instruments) StateBySymbol(symbol string) (InstrumentState, error) {
	var s InstrumentState
	err := r.db.QueryRow("SELECT id, active, archived_at FROM instruments WHERE symbol = ?", symbol).
		Scan(&s.ID, &s.Active, &s.Archived)
	return s, err
}

// Symbol is the instrument's own symbol for a name the caller supplied loosely: an exact match
// first, then the NSE listing, then any other exchange holding that bare ticker — a watchlist row
// can name SPICEJET while the instrument it belongs to is SPICEJET.BSE.
func (r *Instruments) Symbol(symbol string) (string, error) {
	bare := models.NormalizeSymbol(symbol)
	if idx := strings.Index(bare, "."); idx >= 0 {
		bare = bare[:idx]
	}
	var found string
	err := r.db.QueryRow(
		`SELECT symbol FROM instruments
          WHERE symbol = ? OR substr(symbol, 1, ?) = ?
          ORDER BY CASE
                     WHEN symbol = ? THEN 0
                     WHEN symbol = ? || '.NS' THEN 1
                     WHEN symbol = ? || '.BO' THEN 2
                     ELSE 3
                   END, active DESC, id DESC
          LIMIT 1`,
		models.NormalizeSymbol(symbol), len(bare)+1, bare+".", bare, bare, bare,
	).Scan(&found)
	return found, err
}

func (r *Instruments) DetailBySymbol(symbol string) (InstrumentDetail, error) {
	var d InstrumentDetail
	err := r.db.QueryRow(
		`SELECT id, symbol, class, name, currency, target_profit_pct, active, archived_at
         FROM instruments WHERE symbol = ?`, symbol,
	).Scan(&d.ID, &d.Symbol, &d.Class, &d.Name, &d.Currency, &d.TargetProfit, &d.Active, &d.Archived)
	return d, err
}

func (r *Instruments) RefreshInfo(symbol string) (string, string, int64, error) {
	var id, class string
	var active int64
	err := r.db.QueryRow("SELECT id, class, active FROM instruments WHERE symbol = ?", symbol).
		Scan(&id, &class, &active)
	return id, class, active, err
}

func (r *Instruments) ArchivedAt(symbol string) (sql.NullString, error) {
	var archived sql.NullString
	err := r.db.QueryRow("SELECT archived_at FROM instruments WHERE symbol = ?", symbol).Scan(&archived)
	return archived, err
}

func (r *Instruments) HeldQty(id string) (float64, error) {
	var held float64
	err := r.db.QueryRow(
		`SELECT CAST(COALESCE(SUM(qty), 0) AS REAL) FROM positions
         WHERE instrument_id = ? AND state <> 'closed'`, id).Scan(&held)
	return held, err
}

func (r *Instruments) Archive(id string, now time.Time) error {
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("UPDATE instruments SET active = 0, archived_at = ? WHERE id = ?",
		tstamp.From(now), id); err != nil {
		return err
	}
	for _, q := range []string{
		"DELETE FROM bars WHERE instrument_id = ?",
		"DELETE FROM news WHERE instrument_id = ?",
		"DELETE FROM llm_memos WHERE instrument_id = ?",
	} {
		if _, err := tx.Exec(q, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *Instruments) DeleteRecords(id, symbol string, cash func(tx *sql.Tx, refunds []RefundRow) error) error {
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	rows, err := tx.Query(
		`SELECT mode,
                COALESCE(SUM(CASE WHEN side = 'buy' THEN qty * price ELSE 0 END), 0),
                COALESCE(SUM(CASE WHEN side = 'sell' THEN qty * price ELSE 0 END), 0)
           FROM trades WHERE instrument_id = ? GROUP BY mode`, id)
	if err != nil {
		return err
	}
	refunds := []RefundRow{}
	for rows.Next() {
		var refund RefundRow
		if err := rows.Scan(&refund.Mode, &refund.Spent, &refund.Got); err != nil {
			rows.Close()
			return err
		}
		refunds = append(refunds, refund)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if err := cash(tx, refunds); err != nil {
		return err
	}

	// Notifications and pair legs point at signals, so they go before the signals do.
	for _, q := range []string{
		`UPDATE signals SET pair_id = NULL
           WHERE pair_id IN (SELECT id FROM signals WHERE instrument_id = ?)`,
		`DELETE FROM notifications
           WHERE signal_id IN (SELECT id FROM signals WHERE instrument_id = ?)`,
		"DELETE FROM bars WHERE instrument_id = ?",
		"DELETE FROM news WHERE instrument_id = ?",
		"DELETE FROM llm_memos WHERE instrument_id = ?",
		"DELETE FROM search_results WHERE instrument_id = ?",
		"DELETE FROM trades WHERE instrument_id = ?",
		"DELETE FROM positions WHERE instrument_id = ?",
		"DELETE FROM ipo_applications WHERE instrument_id = ?",
		"DELETE FROM signals WHERE instrument_id = ?",
		"DELETE FROM instruments WHERE id = ?",
	} {
		if _, err := tx.Exec(q, id); err != nil {
			return err
		}
	}
	for _, q := range []string{
		"DELETE FROM trend_candidates WHERE symbol = ?",
		"DELETE FROM plan_candidates WHERE symbol = ?",
		"DELETE FROM fresh_listings WHERE symbol = ?",
		"DELETE FROM watchlist WHERE symbol = ?",
	} {
		if _, err := tx.Exec(q, symbol); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *Instruments) RestoreArchived(id string) (int64, error) {
	res, err := r.db.Exec(
		"UPDATE instruments SET active = 1, archived_at = NULL WHERE id = ? AND archived_at IS NOT NULL", id)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (r *Instruments) SetTargetProfit(id string, pct *float64) error {
	_, err := r.db.Exec("UPDATE instruments SET target_profit_pct = ? WHERE id = ?", pct, id)
	return err
}

func (r *Instruments) Promote(code, class, name string) error {
	_, err := r.db.Exec(
		`INSERT INTO instruments (id, symbol, class, name, currency, active)
         VALUES (?, ?, ?, ?, 'INR', 1)
         ON CONFLICT(symbol) DO UPDATE SET active = 1, class = excluded.class,
           name = CASE WHEN excluded.name <> '' AND excluded.name <> excluded.symbol
                       THEN excluded.name ELSE name END`, ids.New(), code, class, name)
	return err
}

func (r *Instruments) Archived() ([]ArchivedInstrument, error) {
	rows, err := r.db.Query(
		`SELECT i.id, i.symbol, i.name, i.class,
                (SELECT COUNT(*) FROM trades t WHERE t.instrument_id = i.id) AS fills,
                (SELECT COUNT(*) FROM signals s WHERE s.instrument_id = i.id) AS decisions,
                (SELECT MAX(t.traded_at) FROM trades t WHERE t.instrument_id = i.id) AS last_fill,
                (SELECT COALESCE(SUM(t.realised), 0) FROM trades t
                  WHERE t.instrument_id = i.id AND t.side = 'sell') AS realised,
                (SELECT COALESCE(SUM(CASE WHEN t.side = 'buy' THEN t.qty * t.price
                                          ELSE -t.qty * t.price END), 0)
                   FROM trades t WHERE t.instrument_id = i.id) AS net_invested
         FROM instruments i
         WHERE i.archived_at IS NOT NULL
         ORDER BY COALESCE(last_fill, i.archived_at) DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ArchivedInstrument{}
	for rows.Next() {
		var a ArchivedInstrument
		if err := rows.Scan(&a.ID, &a.Symbol, &a.Name, &a.Class, &a.Fills, &a.Decisions,
			&a.LastFill, &a.Realised, &a.NetInvested); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (b *Bars) LastStockTs() (sql.NullString, error) {
	var latest sql.NullString
	err := b.db.QueryRow(
		`SELECT MAX(b.ts) FROM bars b JOIN instruments i ON i.id = b.instrument_id
         WHERE i.class = 'stock'`).Scan(&latest)
	return latest, err
}

func (r *Instruments) ClassByID(id string) (string, error) {
	var class string
	err := r.db.QueryRow("SELECT class FROM instruments WHERE id = ?", id).Scan(&class)
	return class, err
}

type PositionInsert struct {
	InstrumentID string
	Qty          float64
	AvgCost      float64
	Stop         *float64
	Target       *float64
	Now          time.Time
}

type PositionPatch struct {
	Qty    *float64
	Stop   *float64
	Target *float64
	State  *string
}

func (p *Positions) Add(in PositionInsert, cash func(tx *sql.Tx) error) error {
	tx, err := p.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var existingID, state string
	var qty, avgCost float64
	err = tx.QueryRow(
		`SELECT id, qty, avg_cost, state FROM positions
		 WHERE instrument_id = ? AND mode = 'long' ORDER BY state = 'open' DESC, id DESC LIMIT 1`,
		in.InstrumentID,
	).Scan(&existingID, &qty, &avgCost, &state)
	switch {
	case err == sql.ErrNoRows:
		if _, err := tx.Exec(
			`INSERT INTO positions (id, instrument_id, qty, avg_cost, opened_at, stop, target, state)
         VALUES (?, ?, ?, ?, ?, ?, ?, 'open')`,
			ids.New(), in.InstrumentID, in.Qty, in.AvgCost, tstamp.From(in.Now), in.Stop, in.Target); err != nil {
			return err
		}
	case err != nil:
		return err
	case state == "open":
		newQty := qty + in.Qty
		newCost := (qty*avgCost + in.Qty*in.AvgCost) / newQty
		if _, err := tx.Exec(
			`UPDATE positions SET qty = ?, avg_cost = ?, stop = COALESCE(?, stop),
			 target = COALESCE(?, target) WHERE id = ?`,
			newQty, newCost, in.Stop, in.Target, existingID); err != nil {
			return err
		}
	default:
		if _, err := tx.Exec(
			`UPDATE positions SET qty = ?, avg_cost = ?, opened_at = ?, stop = ?, target = ?, state = 'open'
			 WHERE id = ?`,
			in.Qty, in.AvgCost, tstamp.From(in.Now), in.Stop, in.Target, existingID); err != nil {
			return err
		}
	}
	if err := cash(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Positions) QtyAndCost(id string) (float64, float64, error) {
	var qty, avgCost float64
	err := p.db.QueryRow("SELECT qty, avg_cost FROM positions WHERE id = ?", id).Scan(&qty, &avgCost)
	return qty, avgCost, err
}

func (p *Positions) PositionState(id string) (float64, string, error) {
	var qty float64
	var state string
	err := p.db.QueryRow("SELECT qty, state FROM positions WHERE id = ?", id).Scan(&qty, &state)
	return qty, state, err
}

func (p *Positions) DeleteClosed(id string) (int64, error) {
	res, err := p.db.Exec(
		"DELETE FROM positions WHERE id = ? AND state = 'closed' AND qty <= ?", id, 1e-9)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (p *Positions) Patch(id string, oldQty float64, patch PositionPatch,
	cash func(tx *sql.Tx, sold float64, class string, hasClass bool) error) error {
	tx, err := p.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if patch.Qty != nil {
		if _, err := tx.Exec("UPDATE positions SET qty = ? WHERE id = ?", *patch.Qty, id); err != nil {
			return err
		}
		sold := oldQty - *patch.Qty
		if math.Abs(sold) > 1e-9 {
			var instrumentID string
			if err := tx.QueryRow("SELECT instrument_id FROM positions WHERE id = ?", id).Scan(&instrumentID); err != nil {
				return err
			}
			class := ""
			hasClass := false
			var classRaw string
			if err := tx.QueryRow("SELECT class FROM instruments WHERE id = ?", instrumentID).Scan(&classRaw); err == nil {
				class, hasClass = classRaw, true
			}
			if err := cash(tx, sold, class, hasClass); err != nil {
				return err
			}
		}
	}
	if patch.Stop != nil {
		if _, err := tx.Exec("UPDATE positions SET stop = ? WHERE id = ?", *patch.Stop, id); err != nil {
			return err
		}
	}
	if patch.Target != nil {
		if _, err := tx.Exec("UPDATE positions SET target = ? WHERE id = ?", *patch.Target, id); err != nil {
			return err
		}
	}
	if patch.State != nil {
		if _, err := tx.Exec("UPDATE positions SET state = ? WHERE id = ?", *patch.State, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (p *Positions) ApplyExitTx(tx *sql.Tx, instrumentID, mode string, stop, target *float64) error {
	return applyExitTx(tx, instrumentID, mode, stop, target)
}

func applyExitTx(tx *sql.Tx, instrumentID, mode string, stop, target *float64) error {
	if stop == nil && target == nil {
		return nil
	}
	_, err := tx.Exec(
		`UPDATE positions SET stop = COALESCE(?, stop), target = COALESCE(?, target)
         WHERE id = (SELECT id FROM positions
                     WHERE instrument_id = ? AND mode = ? AND state = 'open'
                     ORDER BY id DESC LIMIT 1)`,
		stop, target, instrumentID, mode)
	return err
}

type ApprovalInput struct {
	InstrumentID string
	Action       string
	Mode         string
	Status       string
	Qty          sql.NullFloat64
	Entry        sql.NullFloat64
	Stop         sql.NullFloat64
	Target       sql.NullFloat64
}

type PlanLegPost struct {
	ID           string
	InstrumentID string
	Side         string
	Note         string
	Mode         string
	Qty          float64
	Price        float64
	Stop         *float64
	Target       *float64
}

type QueueSignal struct {
	ID             string
	Symbol         string
	Name           string
	Class          string
	Action         string
	CreatedAt      string
	Status         string
	Mode           string
	Qty            sql.NullFloat64
	Entry          sql.NullFloat64
	Stop           sql.NullFloat64
	Target         sql.NullFloat64
	FilledQty      sql.NullFloat64
	FilledPrice    sql.NullFloat64
	Confidence     sql.NullString
	ValidUntil     sql.NullString
	ReasonJSON     sql.NullString
	StatusReason   sql.NullString
	PlanID         sql.NullString
	ConversationID sql.NullString
}

type StatusCounts struct {
	Pending  int64
	Approved int64
	Rejected int64
}

type PlanLegRow struct {
	ID           string
	InstrumentID string
	Action       string
	Mode         string
	Qty          sql.NullFloat64
	Entry        sql.NullFloat64
	Stop         sql.NullFloat64
	Target       sql.NullFloat64
}

func (s *Signals) PendingLegs(plan string) ([]PlanLegRow, error) {
	rows, err := s.db.Query(
		`SELECT id, instrument_id, action, qty, entry, stop, target, mode FROM signals
         WHERE plan_id = ? AND status = 'pending'
         ORDER BY CASE action WHEN 'SELL' THEN 0 ELSE 1 END, id`, plan)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlanLegRow{}
	for rows.Next() {
		var leg PlanLegRow
		if err := rows.Scan(&leg.ID, &leg.InstrumentID, &leg.Action, &leg.Qty, &leg.Entry,
			&leg.Stop, &leg.Target, &leg.Mode); err != nil {
			return nil, err
		}
		out = append(out, leg)
	}
	return out, rows.Err()
}

func (s *Signals) PlanID(id string) (sql.NullString, error) {
	var planID sql.NullString
	err := s.db.QueryRow("SELECT plan_id FROM signals WHERE id = ?", id).Scan(&planID)
	return planID, err
}

func (s *Signals) ApprovalInput(id string) (ApprovalInput, error) {
	var a ApprovalInput
	err := s.db.QueryRow(
		`SELECT instrument_id, action, qty, entry, stop, target, mode, status
         FROM signals WHERE id = ?`, id,
	).Scan(&a.InstrumentID, &a.Action, &a.Qty, &a.Entry, &a.Stop, &a.Target, &a.Mode, &a.Status)
	return a, err
}

func (s *Signals) ApproveTx(tx *sql.Tx, id string, qty, price float64, now time.Time) (int64, error) {
	res, err := tx.Exec(
		`UPDATE signals SET status = 'approved', status_at = ?, filled_qty = ?, filled_price = ?
         WHERE id = ? AND status = 'pending'`, tstamp.From(now), qty, price, id)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Signals) RejectOne(id string, reason *string, now time.Time) (int64, error) {
	res, err := s.db.Exec(
		`UPDATE signals SET status = 'rejected', status_at = ?, status_reason = ?
             WHERE status = 'pending' AND id = ?`, tstamp.From(now), reason, id)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Signals) RejectWithPlan(id, planID string, reason *string, now time.Time) (int64, error) {
	res, err := s.db.Exec(
		`UPDATE signals SET status = 'rejected', status_at = ?, status_reason = ?
             WHERE status = 'pending' AND (id = ? OR plan_id = ?)`,
		tstamp.From(now), reason, id, planID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Signals) PostPlan(legs []PlanLegPost, when, now time.Time, mode string,
	record func(tx *sql.Tx, leg PlanLegPost) error) ([]string, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, &InternalError{Err: err}
	}
	defer tx.Rollback()
	posted := []string{}
	for _, leg := range legs {
		var already string
		err := tx.QueryRow("SELECT id FROM trades WHERE note = ? AND instrument_id = ?",
			leg.Note, leg.InstrumentID).Scan(&already)
		if err == sql.ErrNoRows {
			if err := record(tx, leg); err != nil {
				return nil, err
			}
		} else if err != nil {
			return nil, &InternalError{Err: err}
		}
		if _, err := tx.Exec(
			`UPDATE signals SET status = 'approved', status_at = ?, filled_qty = ?, filled_price = ?
             WHERE id = ?`, tstamp.From(now), leg.Qty, leg.Price, leg.ID); err != nil {
			return nil, &InternalError{Err: err}
		}
		if err := applyExitTx(tx, leg.InstrumentID, mode, leg.Stop, leg.Target); err != nil {
			return nil, &InternalError{Err: err}
		}
		posted = append(posted, leg.ID)
	}
	if err := tx.Commit(); err != nil {
		return nil, &InternalError{Err: err}
	}
	return posted, nil
}

func signalPredicate(status string) string {
	switch status {
	case "everything":
		return "1 = 1"
	case "all":
		return "s.action <> 'BLOCKED'"
	case "approved":
		return "s.action <> 'BLOCKED' AND s.status = 'approved'"
	case "rejected":
		return "s.action <> 'BLOCKED' AND s.status = 'rejected'"
	}
	return "s.action <> 'BLOCKED' AND s.status = 'pending'"
}

type QueueAnchor struct {
	CreatedAt string
	ID        string
}

// Anchor is where a focused queue page starts: a plan's newest leg, or the signal itself when the
// signal stands alone. Starting at the plan's newest leg keeps the whole plan card on one page.
func (s *Signals) Anchor(id string) (QueueAnchor, error) {
	var a QueueAnchor
	var plan sql.NullString
	if err := s.db.QueryRow("SELECT created_at, plan_id FROM signals WHERE id = ?", id).
		Scan(&a.CreatedAt, &plan); err != nil {
		return QueueAnchor{}, err
	}
	a.ID = id
	if !plan.Valid || plan.String == "" {
		return a, nil
	}
	err := s.db.QueryRow(
		`SELECT created_at, id FROM signals WHERE plan_id = ?
         ORDER BY created_at DESC, id DESC LIMIT 1`, plan.String).Scan(&a.CreatedAt, &a.ID)
	return a, err
}

func (s *Signals) ForInstrument(instrumentID string, limit int) ([]QueueSignal, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.Query(
		`SELECT s.id, i.symbol, i.name, i.class, s.action, s.qty, s.confidence, s.entry, s.stop,
                s.target, s.valid_until, s.reason_json, s.created_at, s.status, s.status_reason,
                s.filled_qty, s.filled_price, (SELECT p.id FROM signals p WHERE p.id = s.plan_id),
                s.conversation_id, s.mode
         FROM signals s JOIN instruments i ON i.id = s.instrument_id
         WHERE s.instrument_id = ? AND s.action <> 'BLOCKED'
         ORDER BY s.created_at DESC, s.id DESC LIMIT ?`, instrumentID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []QueueSignal{}
	for rows.Next() {
		var r QueueSignal
		if err := rows.Scan(&r.ID, &r.Symbol, &r.Name, &r.Class, &r.Action, &r.Qty, &r.Confidence,
			&r.Entry, &r.Stop, &r.Target, &r.ValidUntil, &r.ReasonJSON, &r.CreatedAt, &r.Status,
			&r.StatusReason, &r.FilledQty, &r.FilledPrice, &r.PlanID, &r.ConversationID, &r.Mode); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Signals) Page(mode models.Mode, status, cursorAt, cursorID string, limit int) ([]QueueSignal, error) {
	return s.page(mode, status, cursorAt, cursorID, false, limit)
}

// PageFrom is Page starting at the cursor row itself, for a link that opens one suggestion.
func (s *Signals) PageFrom(mode models.Mode, status, cursorAt, cursorID string, limit int) ([]QueueSignal, error) {
	return s.page(mode, status, cursorAt, cursorID, true, limit)
}

func (s *Signals) page(mode models.Mode, status, cursorAt, cursorID string, inclusive bool, limit int) ([]QueueSignal, error) {
	predicate := signalPredicate(status)
	args := []any{}
	if cursorAt != "" && cursorID != "" {
		if inclusive {
			predicate += " AND (s.created_at < ? OR (s.created_at = ? AND s.id <= ?))"
		} else {
			predicate += " AND (s.created_at < ? OR (s.created_at = ? AND s.id < ?))"
		}
		args = append(args, cursorAt, cursorAt, cursorID)
	}
	// The purse clause lands after the cursor in the SQL, so its argument is appended after it too.
	modeClause := "s.mode IN ('long', 'trade')"
	if mode != "all" {
		modeClause = "s.mode = ?"
		args = append(args, string(mode))
	}
	if limit <= 0 {
		limit = 50
	}
	args = append(args, limit)
	query := `SELECT s.id, i.symbol, i.name, i.class, s.action, s.qty, s.confidence, s.entry, s.stop,
                s.target, s.valid_until, s.reason_json, s.created_at, s.status, s.status_reason,
                s.filled_qty, s.filled_price, (SELECT p.id FROM signals p WHERE p.id = s.plan_id),
                s.conversation_id, s.mode
         FROM signals s JOIN instruments i ON i.id = s.instrument_id
         WHERE ` + predicate + ` AND ` + modeClause + `
         ORDER BY s.created_at DESC, s.id DESC LIMIT ?`
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []QueueSignal{}
	for rows.Next() {
		var r QueueSignal
		if err := rows.Scan(&r.ID, &r.Symbol, &r.Name, &r.Class, &r.Action, &r.Qty, &r.Confidence,
			&r.Entry, &r.Stop, &r.Target, &r.ValidUntil, &r.ReasonJSON, &r.CreatedAt, &r.Status,
			&r.StatusReason, &r.FilledQty, &r.FilledPrice, &r.PlanID, &r.ConversationID, &r.Mode); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Signals) Counts(mode models.Mode) (StatusCounts, error) {
	modeClause := "1 = 1"
	args := []any{}
	if mode != "all" {
		modeClause = "mode = ?"
		args = append(args, string(mode))
	}
	var c StatusCounts
	err := s.db.QueryRow(`SELECT
            COALESCE(SUM(CASE WHEN status = 'pending' THEN 1 ELSE 0 END), 0),
            COALESCE(SUM(CASE WHEN status = 'approved' THEN 1 ELSE 0 END), 0),
            COALESCE(SUM(CASE WHEN status = 'rejected' THEN 1 ELSE 0 END), 0)
         FROM signals WHERE action <> 'BLOCKED' AND `+modeClause, args...).
		Scan(&c.Pending, &c.Approved, &c.Rejected)
	return c, err
}

func (s *Signals) PendingNeeded(mode models.Mode) (float64, error) {
	modeClause := "1 = 1"
	args := []any{}
	if mode != "all" {
		modeClause = "mode = ?"
		args = append(args, string(mode))
	}
	var sum sql.NullFloat64
	err := s.db.QueryRow(`SELECT COALESCE(SUM(CASE WHEN net > 0 THEN net ELSE 0 END), 0) FROM (
            SELECT COALESCE(plan_id, id) AS grp,
                   SUM(CASE WHEN action = 'SELL' THEN -value ELSE value END) AS net
            FROM (
                SELECT id, plan_id, action,
                       COALESCE(
                           CASE WHEN reason_json IS NOT NULL AND json_valid(reason_json)
                                THEN json_extract(reason_json, '$.amount') END,
                           COALESCE(qty, 0) * COALESCE(entry, 0)) AS value
                FROM signals
                WHERE status = 'pending' AND action <> 'BLOCKED' AND `+modeClause+`
            )
            GROUP BY grp
         )`, args...).Scan(&sum)
	if err != nil {
		return 0, err
	}
	return sum.Float64, nil
}

func (s *Signals) SchemeCode(instrumentID string) (sql.NullString, error) {
	var stored sql.NullString
	err := s.db.QueryRow(
		`SELECT json_extract(reason_json, '$.scheme_code') FROM signals
             WHERE instrument_id = ? AND json_extract(reason_json, '$.scheme_code') IS NOT NULL
             ORDER BY id DESC LIMIT 1`, instrumentID).Scan(&stored)
	return stored, err
}

func (f *FillTx) TradedNote(note, instrumentID string) (string, bool, error) {
	var id string
	err := f.tx.QueryRow("SELECT id FROM trades WHERE note = ? AND instrument_id = ?",
		note, instrumentID).Scan(&id)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	return id, err == nil, err
}

type NewsHeadline struct {
	ID          string
	Title       string
	Publisher   sql.NullString
	PublishedAt string
	URL         string
}

func (n *News) Headlines(instrumentID string, limit int) ([]NewsHeadline, error) {
	rows, err := n.db.Query(
		`SELECT id, title, publisher, published_at, url FROM news
         WHERE instrument_id = ? ORDER BY published_at DESC LIMIT ?`, instrumentID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NewsHeadline{}
	for rows.Next() {
		var h NewsHeadline
		if err := rows.Scan(&h.ID, &h.Title, &h.Publisher, &h.PublishedAt, &h.URL); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

type NewsStory struct {
	ID          string
	PublishedAt string
	Title       string
	Publisher   string
	URL         string
	Body        string
}

func storyFilter(name string) string {
	switch name {
	case "book":
		return ` AND EXISTS (
            SELECT 1 FROM news_links l
              JOIN positions p ON p.instrument_id = l.instrument_id AND p.state <> 'closed'
             WHERE l.news_id = n.id)`
	case "watching":
		return ` AND EXISTS (
            SELECT 1 FROM news_links l
              JOIN instruments i ON i.id = l.instrument_id
              JOIN watchlist w ON w.symbol = i.symbol
             WHERE l.news_id = n.id)`
	}
	return " AND 1 = 1"
}

func (n *NewsStories) Page(filter string, limit, offset int64) ([]NewsStory, int64, error) {
	clause := storyFilter(filter)
	// The WHERE 1 = 1 anchor is load-bearing: without it the first clause lands in a JOIN's ON.
	var total int64
	if err := n.db.QueryRow("SELECT COUNT(*) FROM news n WHERE 1 = 1" + clause).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := n.db.Query(
		`SELECT n.id, n.published_at, n.title, COALESCE(n.publisher, ''), n.url,
                COALESCE(n.body, '')
         FROM news n WHERE 1 = 1`+clause+`
         ORDER BY n.published_at DESC, n.id DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []NewsStory{}
	for rows.Next() {
		var r NewsStory
		if err := rows.Scan(&r.ID, &r.PublishedAt, &r.Title, &r.Publisher, &r.URL, &r.Body); err != nil {
			return nil, 0, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

type NewsChip struct {
	Symbol string
	Name   string
	InBook bool
}

func (l *NewsLinks) Chips(ids []string) (map[string][]NewsChip, error) {
	out := map[string][]NewsChip{}
	if len(ids) == 0 {
		return out, nil
	}
	place := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := l.db.Query(
		`SELECT l.news_id, i.symbol, i.name,
                EXISTS (SELECT 1 FROM positions p
                         WHERE p.instrument_id = i.id AND p.state <> 'closed') AS in_book
         FROM news_links l JOIN instruments i ON i.id = l.instrument_id
         WHERE l.news_id IN (`+place+`)
         ORDER BY i.name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var newsID string
		var chip NewsChip
		if err := rows.Scan(&newsID, &chip.Symbol, &chip.Name, &chip.InBook); err != nil {
			return nil, err
		}
		out[newsID] = append(out[newsID], chip)
	}
	return out, rows.Err()
}

func (n *NSEIssues) SyncedAt() (sql.NullString, error) {
	var at sql.NullString
	err := n.db.QueryRow("SELECT MAX(synced_at) FROM nse_ipos").Scan(&at)
	return at, err
}

type CallFilter struct {
	Prompt       *string
	Call         *string
	Conversation *string
	Model        *string
	Review       *string
}

type CallRecord struct {
	ID               string
	Ts               string
	Endpoint         string
	Purpose          sql.NullString
	Round            sql.NullInt64
	PromptTokens     sql.NullInt64
	CompletionTokens sql.NullInt64
	Verdict          sql.NullString
	Error            sql.NullString
	Trigger          sql.NullString
	Template         sql.NullString
	DecisionID       sql.NullString
	DecisionStatus   sql.NullString
	DecisionAction   sql.NullString
	DecisionReason   sql.NullString
	InstrumentName   sql.NullString
	InstrumentSymbol sql.NullString
	PlanLegs         int64
}

type CallDetail struct {
	ID               string
	Ts               string
	Endpoint         string
	Purpose          sql.NullString
	Round            sql.NullInt64
	Trigger          sql.NullString
	Template         sql.NullString
	RequestJSON      sql.NullString
	ResponseJSON     sql.NullString
	PromptTokens     sql.NullInt64
	CompletionTokens sql.NullInt64
	Verdict          sql.NullString
	Error            sql.NullString
	DecisionReason   sql.NullString
	InstrumentName   sql.NullString
	InstrumentSymbol sql.NullString
	PlanLegs         int64
}

type APICalls struct{ db *sql.DB }

func NewAPICalls(db *sql.DB) *APICalls { return &APICalls{db: db} }

type callClause struct {
	sql  string
	bind *string
}

func callClauses(f CallFilter) []callClause {
	filters := []callClause{}
	if f.Prompt != nil {
		filters = append(filters, callClause{
			" AND (CASE WHEN instr(a.purpose, ' ') > 0 THEN substr(a.purpose, 1, instr(a.purpose, ' ') - 1) ELSE a.purpose END) = ?",
			f.Prompt})
	}
	if f.Call != nil {
		filters = append(filters, callClause{" AND a.endpoint = ?", f.Call})
	}
	if f.Conversation != nil {
		filters = append(filters, callClause{" AND a.conversation_id = ?", f.Conversation})
	}
	if f.Model != nil {
		filters = append(filters, callClause{" AND a.prompt_template = ?", f.Model})
	}
	if f.Review != nil {
		switch *f.Review {
		case "none":
			filters = append(filters, callClause{" AND d.id IS NULL", nil})
		case "blocked":
			filters = append(filters, callClause{" AND d.action = 'BLOCKED'", nil})
		default:
			filters = append(filters, callClause{" AND d.status = ?", f.Review})
		}
	}
	return filters
}

const callJoins = ` FROM api_calls a
         LEFT JOIN signals d ON d.id = (
             SELECT s.id FROM signals s WHERE s.conversation_id = a.conversation_id
             ORDER BY s.id DESC LIMIT 1)`

func (c *APICalls) Count(f CallFilter) (int64, error) {
	// The WHERE 1 = 1 anchor is load-bearing: without it the first filter lands in the JOIN's ON.
	args := []any{}
	var qb strings.Builder
	qb.WriteString("SELECT COUNT(*)" + callJoins + " WHERE 1 = 1")
	for _, clause := range callClauses(f) {
		qb.WriteString(clause.sql)
		if clause.bind != nil {
			args = append(args, *clause.bind)
		}
	}
	var total int64
	err := c.db.QueryRow(qb.String(), args...).Scan(&total)
	return total, err
}

func (c *APICalls) Page(f CallFilter, limit, offset int64) ([]CallRecord, error) {
	args := []any{}
	var page strings.Builder
	page.WriteString(`SELECT a.id AS id, a.ts AS ts, a.endpoint AS endpoint, a.purpose AS purpose,
                a.round AS round, a.prompt_tokens AS prompt_tokens,
                a.completion_tokens AS completion_tokens,
                a.validator_verdict AS validator_verdict, a.error AS error,
                a.trigger AS trigger, a.prompt_template AS prompt_template,
                d.id AS decision_id, d.status AS decision_status,
                d.action AS decision_action, d.reason_json AS decision_reason,
                COALESCE(i.name, pi.name) AS instrument_name,
                COALESCE(i.symbol, pi.symbol) AS instrument_symbol,
                (SELECT COUNT(*) FROM signals p
                  WHERE p.conversation_id = a.conversation_id AND p.kind = 'plan') AS plan_legs` + callJoins + `
         LEFT JOIN instruments i ON i.id = d.instrument_id
         LEFT JOIN instruments pi ON pi.symbol = trim(substr(a.purpose, instr(a.purpose, ' ') + 1))
         WHERE 1 = 1`)
	for _, clause := range callClauses(f) {
		page.WriteString(clause.sql)
		if clause.bind != nil {
			args = append(args, *clause.bind)
		}
	}
	// By the time the row shows, not by its key: the uuid rewrite gave every older call a random
	// id, so ordering on it shuffled the audit. The id only breaks ties inside one instant.
	page.WriteString(" ORDER BY a.ts DESC, a.id DESC LIMIT ? OFFSET ?")
	args = append(args, limit, offset)

	rows, err := c.db.Query(page.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CallRecord{}
	for rows.Next() {
		var r CallRecord
		if err := rows.Scan(&r.ID, &r.Ts, &r.Endpoint, &r.Purpose, &r.Round, &r.PromptTokens,
			&r.CompletionTokens, &r.Verdict, &r.Error, &r.Trigger, &r.Template, &r.DecisionID,
			&r.DecisionStatus, &r.DecisionAction, &r.DecisionReason, &r.InstrumentName,
			&r.InstrumentSymbol, &r.PlanLegs); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (c *APICalls) ByID(id string) (CallDetail, error) {
	var d CallDetail
	err := c.db.QueryRow(
		`SELECT a.id, a.ts, a.endpoint, a.purpose, a.round, a.trigger, a.prompt_template,
                a.request_json, a.response_json, a.prompt_tokens, a.completion_tokens,
                a.validator_verdict, a.error, d.reason_json AS decision_reason,
                COALESCE(i.name, pi.name) AS instrument_name,
                COALESCE(i.symbol, pi.symbol) AS instrument_symbol,
                (SELECT COUNT(*) FROM signals p
                  WHERE p.conversation_id = a.conversation_id AND p.kind = 'plan') AS plan_legs
         FROM api_calls a
         LEFT JOIN signals d ON d.id = (
             SELECT s.id FROM signals s WHERE s.conversation_id = a.conversation_id
             ORDER BY s.id DESC LIMIT 1)
         LEFT JOIN instruments i ON i.id = d.instrument_id
         LEFT JOIN instruments pi ON pi.symbol = trim(substr(a.purpose, instr(a.purpose, ' ') + 1))
         WHERE a.id = ?`, id,
	).Scan(&d.ID, &d.Ts, &d.Endpoint, &d.Purpose, &d.Round, &d.Trigger, &d.Template, &d.RequestJSON,
		&d.ResponseJSON, &d.PromptTokens, &d.CompletionTokens, &d.Verdict, &d.Error, &d.DecisionReason,
		&d.InstrumentName, &d.InstrumentSymbol, &d.PlanLegs)
	return d, err
}

func (c *APICalls) PlanNames(id string) (map[string]string, error) {
	rows, err := c.db.Query(
		`SELECT i.symbol, i.name FROM signals s JOIN instruments i ON i.id = s.instrument_id
         WHERE s.conversation_id = (SELECT conversation_id FROM api_calls WHERE id = ?)
           AND s.kind = 'plan'`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := map[string]string{}
	for rows.Next() {
		var symbol, name string
		if rows.Scan(&symbol, &name) == nil {
			names[symbol] = name
		}
	}
	return names, rows.Err()
}

func (c *APICalls) Prompts() []string {
	return c.distinct(`SELECT DISTINCT trim(substr(purpose, 1, instr(purpose, ' ') - 1)) AS v
             FROM api_calls WHERE purpose IS NOT NULL AND instr(purpose, ' ') > 0 ORDER BY v`)
}

func (c *APICalls) Endpoints() []string {
	return c.distinct("SELECT DISTINCT endpoint FROM api_calls ORDER BY endpoint")
}

func (c *APICalls) Templates() []string {
	return c.distinct(`SELECT DISTINCT prompt_template FROM api_calls
             WHERE prompt_template IS NOT NULL ORDER BY prompt_template`)
}

func (c *APICalls) distinct(q string) []string {
	rows, err := c.db.Query(q)
	if err != nil {
		return []string{}
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var v sql.NullString
		if rows.Scan(&v) == nil && v.Valid {
			out = append(out, v.String)
		}
	}
	return out
}

type McpCall struct {
	ID       string
	TS       string
	KeyID    string
	KeyName  string
	Prefix   string
	Tool     string
	ArgsJSON string
	Status   string
	Error    sql.NullString
	Millis   int64
}

type McpCallInsert struct {
	ID       string
	TS       string
	KeyID    string
	Tool     string
	ArgsJSON string
	Status   string
	Error    *string
	Millis   int64
}

type McpCalls struct{ db *sql.DB }

func NewMcpCalls(db *sql.DB) *McpCalls { return &McpCalls{db: db} }

func (m *McpCalls) Prune(offset int64) error {
	_, err := m.db.Exec(
		`DELETE FROM mcp_calls
          WHERE id < (SELECT id FROM mcp_calls ORDER BY id DESC LIMIT 1 OFFSET ?)`, offset)
	return err
}

func (m *McpCalls) Insert(c McpCallInsert) error {
	_, err := m.db.Exec(
		`INSERT INTO mcp_calls (id, ts, key_id, tool, args_json, status, error, ms)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.TS, c.KeyID, c.Tool, c.ArgsJSON, c.Status, c.Error, c.Millis)
	return err
}

func (m *McpCalls) List(limit int) ([]McpCall, error) {
	rows, err := m.db.Query(
		`SELECT c.id, c.ts, c.key_id, COALESCE(k.name, ''), COALESCE(k.prefix, ''),
                c.tool, c.args_json, c.status, c.error, c.ms
           FROM mcp_calls c
           LEFT JOIN api_keys k ON k.id = c.key_id
          ORDER BY c.ts DESC
          LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []McpCall{}
	for rows.Next() {
		var r McpCall
		if err := rows.Scan(&r.ID, &r.TS, &r.KeyID, &r.KeyName, &r.Prefix, &r.Tool,
			&r.ArgsJSON, &r.Status, &r.Error, &r.Millis); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
