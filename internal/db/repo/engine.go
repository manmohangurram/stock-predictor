package repo

import (
	"database/sql"
	"time"

	"stock-predictor/internal/ids"
	"stock-predictor/internal/models"
	"stock-predictor/internal/tstamp"
)

func (r *Instruments) AllTargets() ([]NewsTarget, error) {
	rows, err := r.db.Query(`SELECT id, symbol, name FROM instruments`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NewsTarget{}
	for rows.Next() {
		var t NewsTarget
		if err := rows.Scan(&t.InstrumentID, &t.Symbol, &t.Name); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r *Instruments) InstrumentName(symbol string) (string, error) {
	var name string
	err := r.db.QueryRow("SELECT name FROM instruments WHERE symbol = ?", symbol).Scan(&name)
	return name, err
}

func (r *Instruments) MutualFundSymbols() ([]string, error) {
	rows, err := r.db.Query("SELECT symbol FROM instruments WHERE class = 'mutual_fund'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

type FundCandidate struct {
	Symbol string
	Name   string
	Last   *float64
	Prev   *float64
}

func (r *Instruments) FundCandidates(fund int) ([]FundCandidate, error) {
	rows, err := r.db.Query(
		`SELECT i.symbol AS symbol, i.name AS name,
                (SELECT b.close FROM bars b WHERE b.instrument_id = i.id
                 ORDER BY b.ts DESC LIMIT 1) AS last,
                (SELECT b.close FROM bars b WHERE b.instrument_id = i.id
                 ORDER BY b.ts DESC LIMIT 1 OFFSET 1) AS prev
         FROM instruments i
         WHERE i.active = 1 AND (i.class = 'mutual_fund') = ?
           AND NOT EXISTS (SELECT 1 FROM positions p
                           WHERE p.instrument_id = i.id AND p.state = 'open')
         ORDER BY i.symbol`, fund,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FundCandidate{}
	for rows.Next() {
		var c FundCandidate
		var last, prev sql.NullFloat64
		if err := rows.Scan(&c.Symbol, &c.Name, &last, &prev); err != nil {
			return nil, err
		}
		c.Last = nullableFloatPtr(last)
		c.Prev = nullableFloatPtr(prev)
		out = append(out, c)
	}
	return out, rows.Err()
}

type ActiveInstrument struct {
	ID       string
	Symbol   string
	Class    string
	Name     string
	Currency string
	Active   bool
}

func (r *Instruments) Active() ([]ActiveInstrument, error) {
	rows, err := r.db.Query(
		"SELECT id, symbol, class, name, currency, active FROM instruments WHERE active = 1 ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ActiveInstrument{}
	for rows.Next() {
		var i ActiveInstrument
		var active int64
		if err := rows.Scan(&i.ID, &i.Symbol, &i.Class, &i.Name, &i.Currency, &active); err != nil {
			return nil, err
		}
		i.Active = active != 0
		out = append(out, i)
	}
	return out, rows.Err()
}

func (r *Instruments) TargetProfitPct(id string) (*float64, error) {
	var v sql.NullFloat64
	err := r.db.QueryRow("SELECT target_profit_pct FROM instruments WHERE id = ?", id).Scan(&v)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return nullableFloatPtr(v), nil
}

func (b *Bars) Stored(instrumentID string, limit int) ([]models.Bar, error) {
	rows, err := b.db.Query(
		`SELECT ts, COALESCE(open, close), COALESCE(high, close), COALESCE(low, close), close,
                COALESCE(volume, 0)
         FROM bars WHERE instrument_id = ? AND resolution = 'daily' ORDER BY ts DESC LIMIT ?`, instrumentID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Bar{}
	for rows.Next() {
		var bar models.Bar
		if err := rows.Scan(&bar.Ts, &bar.Open, &bar.High, &bar.Low, &bar.Close, &bar.Volume); err != nil {
			return nil, err
		}
		out = append(out, bar)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, rows.Err()
}

func (b *Bars) DailyBySymbol(symbol string) ([]models.Bar, error) {
	rows, err := b.db.Query(
		`SELECT b.ts, COALESCE(b.open, b.close), COALESCE(b.high, b.close),
		        COALESCE(b.low, b.close), b.close, COALESCE(b.volume, 0)
		   FROM bars b JOIN instruments i ON i.id = b.instrument_id
		  WHERE i.symbol = ? AND (b.resolution = 'daily' OR b.resolution IS NULL)
		  ORDER BY b.ts DESC LIMIT 200`, symbol)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Bar{}
	for rows.Next() {
		var bar models.Bar
		if err := rows.Scan(&bar.Ts, &bar.Open, &bar.High, &bar.Low, &bar.Close, &bar.Volume); err != nil {
			return nil, err
		}
		out = append(out, bar)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, rows.Err()
}

type TradeExit struct {
	InstrumentID string
	Symbol       string
	Name         string
	Qty          float64
	AvgCost      float64
	Stop         *float64
	Target       *float64
	Close        *float64
	Daily        int
	SMA10        *float64
	Expired      bool
}

func (p *Positions) TradeExits(now time.Time) ([]TradeExit, error) {
	rows, err := p.db.Query(
		`SELECT p.instrument_id, i.symbol, i.name, p.qty, p.avg_cost, p.stop, p.target,
                (SELECT b.close FROM bars b WHERE b.instrument_id = p.instrument_id
                 ORDER BY b.ts DESC LIMIT 1) AS close,
                (SELECT COUNT(*) FROM bars b WHERE b.instrument_id = p.instrument_id
                   AND b.resolution = 'daily') AS daily,
                (SELECT AVG(b.close) FROM bars b
                  WHERE b.instrument_id = p.instrument_id AND b.resolution = 'daily'
                    AND b.ts >= COALESCE((SELECT b2.ts FROM bars b2
                                           WHERE b2.instrument_id = p.instrument_id
                                             AND b2.resolution = 'daily'
                                           ORDER BY b2.ts DESC LIMIT 1 OFFSET 9), '')) AS sma10,
                EXISTS (
                    SELECT 1 FROM signals s
                     WHERE s.instrument_id = p.instrument_id
                       AND s.mode = 'trade' AND s.action = 'BUY'
                       AND s.status = 'approved'
                       AND s.valid_until IS NOT NULL
                       AND s.valid_until <= ?) AS expired
           FROM positions p
           JOIN instruments i ON i.id = p.instrument_id
          WHERE p.mode = 'trade' AND p.state = 'open'
            AND NOT EXISTS (
                SELECT 1 FROM signals s2
                 WHERE s2.instrument_id = p.instrument_id
                   AND s2.mode = 'trade' AND s2.action = 'SELL'
                   AND s2.status = 'pending')`, tstamp.From(now),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TradeExit{}
	for rows.Next() {
		var e TradeExit
		var close, stop, target, sma10 sql.NullFloat64
		if err := rows.Scan(&e.InstrumentID, &e.Symbol, &e.Name, &e.Qty, &e.AvgCost,
			&stop, &target, &close, &e.Daily, &sma10, &e.Expired); err != nil {
			return nil, err
		}
		e.Stop = nullableFloatPtr(stop)
		e.Target = nullableFloatPtr(target)
		e.Close = nullableFloatPtr(close)
		e.SMA10 = nullableFloatPtr(sma10)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (p *Positions) SetStop(id string, stop float64) error {
	_, err := p.db.Exec("UPDATE positions SET stop = ? WHERE id = ?", stop, id)
	return err
}

func (p *Positions) LongExposure(instrumentID string) (float64, error) {
	var sum sql.NullFloat64
	err := p.db.QueryRow(
		`SELECT SUM(qty * avg_cost) FROM positions
         WHERE instrument_id = ? AND mode = 'long' AND state <> 'closed'`, instrumentID,
	).Scan(&sum)
	return sum.Float64, err
}

func (p *Positions) OpenFor(instrumentID, mode string) (*models.Position, error) {
	var row models.Position
	var stop, target sql.NullFloat64
	err := p.db.QueryRow(
		`SELECT id, instrument_id, qty, avg_cost, stop, target, state FROM positions
         WHERE instrument_id = ? AND mode = ? AND state = 'open' ORDER BY id DESC LIMIT 1`,
		instrumentID, mode,
	).Scan(&row.ID, &row.InstrumentID, &row.Qty, &row.AvgCost, &stop, &target, &row.State)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	row.Stop = nullableFloatPtr(stop)
	row.Target = nullableFloatPtr(target)
	return &row, nil
}

type PositionEntry struct {
	Qty      float64
	AvgCost  float64
	OpenedAt string
	State    string
}

func (p *Positions) RecentSince(instrumentID string, since time.Time) ([]PositionEntry, error) {
	rows, err := p.db.Query(
		`SELECT qty, avg_cost, opened_at, state FROM positions
         WHERE instrument_id = ? AND opened_at >= ? ORDER BY opened_at DESC`, instrumentID, tstamp.From(since),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PositionEntry{}
	for rows.Next() {
		var e PositionEntry
		if err := rows.Scan(&e.Qty, &e.AvgCost, &e.OpenedAt, &e.State); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

type InstrumentRef struct {
	ID     string
	Symbol string
}

func (p *Positions) HeldActiveStocks(mode string) ([]InstrumentRef, error) {
	rows, err := p.db.Query(
		`SELECT i.id, i.symbol FROM positions p JOIN instruments i ON i.id = p.instrument_id
         WHERE p.state = 'open' AND p.mode = ? AND i.active = 1 AND i.class = 'stock'`, mode)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []InstrumentRef{}
	for rows.Next() {
		var h InstrumentRef
		if err := rows.Scan(&h.ID, &h.Symbol); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

type HeldLine struct {
	Symbol  string
	Name    string
	Qty     float64
	AvgCost float64
	Stop    *float64
	Target  *float64
	LTP     *float64
}

func (p *Positions) HoldingLines(mode string) ([]HeldLine, error) {
	rows, err := p.db.Query(
		`SELECT i.symbol, i.name, p.qty, p.avg_cost, p.stop, p.target,
                (SELECT b.close FROM bars b WHERE b.instrument_id = p.instrument_id
                 ORDER BY b.ts DESC LIMIT 1) AS ltp
         FROM positions p JOIN instruments i ON i.id = p.instrument_id
         WHERE p.state = 'open' AND p.mode = ?`, mode,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HeldLine{}
	for rows.Next() {
		var h HeldLine
		var stop, target, ltp sql.NullFloat64
		if err := rows.Scan(&h.Symbol, &h.Name, &h.Qty, &h.AvgCost, &stop, &target, &ltp); err != nil {
			return nil, err
		}
		h.Stop = nullableFloatPtr(stop)
		h.Target = nullableFloatPtr(target)
		h.LTP = nullableFloatPtr(ltp)
		out = append(out, h)
	}
	return out, rows.Err()
}

func (n *NSEIssues) Count() (int, error) {
	var cached int
	err := n.db.QueryRow("SELECT COUNT(*) FROM nse_ipos").Scan(&cached)
	return cached, err
}

type Memos struct{ db *sql.DB }

func NewMemos(db *sql.DB) *Memos { return &Memos{db: db} }

func (m *Memos) LastPrice(instrumentID string) (sql.NullFloat64, error) {
	var price sql.NullFloat64
	err := m.db.QueryRow("SELECT last_price FROM llm_memos WHERE instrument_id = ?", instrumentID).Scan(&price)
	return price, err
}

type Signals struct{ db *sql.DB }

func NewSignals(db *sql.DB) *Signals { return &Signals{db: db} }

type PlanLeg struct {
	Action       string
	Qty          *float64
	Entry        *float64
	Stop         *float64
	Target       *float64
	ValidUntil   time.Time
	ReasonJSON   string
	CreatedAt    time.Time
	Confidence   *string
	Mode         string
	PlanID       *string
	Conversation *string
	Symbol       string
}

func (s *Signals) InsertPlanLeg(leg PlanLeg) (string, error) {
	var id string
	err := s.db.QueryRow(
		`INSERT INTO signals (id, instrument_id, action, qty, entry, stop, target, valid_until,
                reason_json, created_at, confidence, mode, kind, status, plan_id, conversation_id)
             SELECT ?, id, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'plan', 'pending', ?, ?
             FROM instruments WHERE symbol = ? RETURNING id`,
		ids.New(), leg.Action, leg.Qty, leg.Entry, leg.Stop, leg.Target, tstamp.From(leg.ValidUntil),
		leg.ReasonJSON, tstamp.From(leg.CreatedAt), leg.Confidence, leg.Mode, leg.PlanID,
		leg.Conversation, leg.Symbol,
	).Scan(&id)
	return id, err
}

func (s *Signals) SetPlanID(id, planID string) error {
	_, err := s.db.Exec("UPDATE signals SET plan_id = ? WHERE id = ?", planID, id)
	return err
}

func (s *Signals) SupersedePendingPlans(mode, keep string, now time.Time) error {
	_, err := s.db.Exec(
		`UPDATE signals SET status = 'rejected', status_at = ?, status_reason = ?
          WHERE status = 'pending' AND kind = 'plan' AND mode = ?
            AND (plan_id IS NULL OR plan_id <> ?)`,
		tstamp.From(now), "superseded by a newer plan", mode, keep)
	return err
}

type PlanRefusal struct {
	ValidUntil   time.Time
	ReasonJSON   string
	CreatedAt    time.Time
	Mode         string
	Conversation *string
	Fund         int
}

func (s *Signals) InsertPlanRefusal(r PlanRefusal) error {
	_, err := s.db.Exec(
		`INSERT INTO signals (id, instrument_id, action, qty, entry, valid_until, reason_json,
            created_at, mode, kind, status, conversation_id)
         SELECT ?, id, 'BLOCKED', 0, 0, ?, ?, ?, ?, 'plan', 'pending', ?
         FROM instruments WHERE (class = 'mutual_fund') = ? AND active = 1
         ORDER BY id LIMIT 1`,
		ids.New(), tstamp.From(r.ValidUntil), r.ReasonJSON, tstamp.From(r.CreatedAt), r.Mode,
		r.Conversation, r.Fund,
	)
	return err
}

type TradeExitSignal struct {
	InstrumentID string
	Qty          float64
	Entry        float64
	ValidUntil   time.Time
	ReasonJSON   string
	CreatedAt    time.Time
	Kind         string
}

func (s *Signals) InsertTradeExit(e TradeExitSignal) error {
	_, err := s.db.Exec(
		`INSERT INTO signals (id, instrument_id, action, qty, entry, valid_until, reason_json,
                created_at, mode, kind, status)
             VALUES (?, ?, 'SELL', ?, ?, ?, ?, ?, 'trade', ?, 'pending')`,
		ids.New(), e.InstrumentID, e.Qty, e.Entry, tstamp.From(e.ValidUntil), e.ReasonJSON,
		tstamp.From(e.CreatedAt), e.Kind,
	)
	return err
}

type SignalMemo struct {
	ID         string
	Entry      sql.NullFloat64
	ValidUntil sql.NullString
	ReasonJSON sql.NullString
}

func (s *Signals) LastForReuse(instrumentID string) (SignalMemo, bool, error) {
	var m SignalMemo
	err := s.db.QueryRow(
		`SELECT id, entry, valid_until, reason_json FROM signals
         WHERE instrument_id = ? AND action <> 'BLOCKED' ORDER BY id DESC LIMIT 1`, instrumentID,
	).Scan(&m.ID, &m.Entry, &m.ValidUntil, &m.ReasonJSON)
	if err == sql.ErrNoRows {
		return SignalMemo{}, false, nil
	}
	if err != nil {
		return SignalMemo{}, false, err
	}
	return m, true, nil
}

func (s *Signals) SetEntry(id string, entry float64) error {
	_, err := s.db.Exec("UPDATE signals SET entry = ? WHERE id = ?", entry, id)
	return err
}

type SignalRow struct {
	ID     string
	Action string
	Entry  *float64
	Stop   *float64
	Target *float64
}

func (s *Signals) Latest(instrumentID string) (SignalRow, bool, error) {
	var row SignalRow
	var entry, stop, target sql.NullFloat64
	err := s.db.QueryRow(
		`SELECT id, action, entry, stop, target FROM signals
         WHERE instrument_id = ? ORDER BY id DESC LIMIT 1`, instrumentID,
	).Scan(&row.ID, &row.Action, &entry, &stop, &target)
	if err == sql.ErrNoRows {
		return SignalRow{}, false, nil
	}
	if err != nil {
		return SignalRow{}, false, err
	}
	row.Entry = nullableFloatPtr(entry)
	row.Stop = nullableFloatPtr(stop)
	row.Target = nullableFloatPtr(target)
	return row, true, nil
}

type SignalInsert struct {
	InstrumentID string
	Action       string
	Qty          float64
	Entry        float64
	Stop         *float64
	Target       *float64
	ValidUntil   *string
	ReasonJSON   string
	CreatedAt    time.Time
	Confidence   *string
	Conversation *string
}

func (s *Signals) Insert(sig SignalInsert) (string, error) {
	var id string
	err := s.db.QueryRow(
		`INSERT INTO signals (id, instrument_id, action, qty, entry, stop, target, valid_until,
            reason_json, created_at, confidence, conversation_id)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		ids.New(), sig.InstrumentID, sig.Action, sig.Qty, sig.Entry, sig.Stop, sig.Target,
		sig.ValidUntil, sig.ReasonJSON, tstamp.From(sig.CreatedAt), sig.Confidence,
		sig.Conversation,
	).Scan(&id)
	return id, err
}

type BlockedSignal struct {
	InstrumentID string
	Qty          float64
	Entry        float64
	Stop         *float64
	Target       *float64
	ValidUntil   *string
	ReasonJSON   string
	CreatedAt    time.Time
	Conversation *string
}

func (s *Signals) InsertBlocked(b BlockedSignal) error {
	_, err := s.db.Exec(
		`INSERT INTO signals (id, instrument_id, action, qty, entry, stop, target, valid_until,
            reason_json, created_at, conversation_id)
         VALUES (?, ?, 'BLOCKED', ?, ?, ?, ?, ?, ?, ?, ?)`,
		ids.New(), b.InstrumentID, b.Qty, b.Entry, b.Stop, b.Target, b.ValidUntil, b.ReasonJSON,
		tstamp.From(b.CreatedAt), b.Conversation,
	)
	return err
}

type RefusedSignal struct {
	InstrumentID string
	Qty          *float64
	Entry        float64
	Stop         *float64
	Target       *float64
	ValidUntil   string
	ReasonJSON   string
	CreatedAt    time.Time
	Confidence   string
	Conversation *string
}

func (s *Signals) InsertRefused(r RefusedSignal) error {
	_, err := s.db.Exec(
		`INSERT INTO signals (id, instrument_id, action, qty, entry, stop, target, valid_until,
            reason_json, created_at, confidence, conversation_id)
         VALUES (?, ?, 'BLOCKED', ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ids.New(), r.InstrumentID, r.Qty, r.Entry, r.Stop, r.Target, r.ValidUntil, r.ReasonJSON,
		tstamp.From(r.CreatedAt), r.Confidence, r.Conversation,
	)
	return err
}

type DecisionRow struct {
	Action     string
	Entry      sql.NullFloat64
	CreatedAt  string
	ReasonJSON sql.NullString
}

func (s *Signals) LastDecision(instrumentID string) (DecisionRow, bool, error) {
	var row DecisionRow
	err := s.db.QueryRow(
		`SELECT action, entry, created_at, reason_json FROM signals
         WHERE instrument_id = ? ORDER BY id DESC LIMIT 1`, instrumentID,
	).Scan(&row.Action, &row.Entry, &row.CreatedAt, &row.ReasonJSON)
	if err == sql.ErrNoRows {
		return DecisionRow{}, false, nil
	}
	if err != nil {
		return DecisionRow{}, false, err
	}
	return row, true, nil
}

type RotationSell struct {
	Qty        float64
	Price      float64
	ValidUntil string
	ReasonJSON string
	CreatedAt  time.Time
	Confidence *string
	Symbol     string
}

func (s *Signals) InsertRotationSell(r RotationSell) (string, error) {
	var id string
	err := s.db.QueryRow(
		`INSERT INTO signals (id, instrument_id, action, qty, entry, valid_until, reason_json,
            created_at, confidence, mode, kind, status)
         SELECT ?, id, 'SELL', ?, ?, ?, ?, ?, ?, 'long', 'rotation', 'pending'
         FROM instruments WHERE symbol = ? RETURNING id`,
		ids.New(), r.Qty, r.Price, r.ValidUntil, r.ReasonJSON, tstamp.From(r.CreatedAt), r.Confidence,
		r.Symbol,
	).Scan(&id)
	return id, err
}

type RotationBuy struct {
	Qty        float64
	Price      float64
	Stop       *float64
	Target     *float64
	ValidUntil string
	ReasonJSON string
	CreatedAt  time.Time
	Confidence *string
	PairID     string
	Symbol     string
}

func (s *Signals) InsertRotationBuy(b RotationBuy) (string, error) {
	var id string
	err := s.db.QueryRow(
		`INSERT INTO signals (id, instrument_id, action, qty, entry, stop, target, valid_until,
            reason_json, created_at, confidence, mode, kind, status, pair_id)
         SELECT ?, id, 'BUY', ?, ?, ?, ?, ?, ?, ?, ?, 'long', 'rotation', 'pending', ?
         FROM instruments WHERE symbol = ? RETURNING id`,
		ids.New(), b.Qty, b.Price, b.Stop, b.Target, b.ValidUntil, b.ReasonJSON,
		tstamp.From(b.CreatedAt), b.Confidence, b.PairID, b.Symbol,
	).Scan(&id)
	return id, err
}
