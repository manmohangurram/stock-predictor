package repo

import (
	"database/sql"
	"time"

	"stock-predictor/internal/tstamp"
)

type FundHolding struct {
	ID     string
	Symbol string
}

func (w *Watchlist) DeleteBySymbol(symbol string) (int64, error) {
	res, err := w.db.Exec("DELETE FROM watchlist WHERE symbol = ?", symbol)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (w *Watchlist) IDBySymbol(symbol string) (string, error) {
	var id string
	err := w.db.QueryRow("SELECT id FROM watchlist WHERE symbol = ?", symbol).Scan(&id)
	return id, err
}

func (r *Instruments) CreateFund(id, symbol, name string) (string, error) {
	var out string
	err := r.db.QueryRow(
		`INSERT INTO instruments (id, symbol, class, name, currency, active)
         VALUES (?, ?, 'mutual_fund', ?, 'INR', 0) RETURNING id`, id, symbol, name,
	).Scan(&out)
	return out, err
}

func (r *Instruments) InsertIfAbsent(id, symbol, class, name string) (int64, error) {
	res, err := r.db.Exec(
		"INSERT OR IGNORE INTO instruments (id, symbol, class, name, currency) VALUES (?, ?, ?, ?, 'INR')",
		id, symbol, class, name)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (p *Positions) DistinctFundHoldings() ([]FundHolding, error) {
	rows, err := p.db.Query(
		`SELECT DISTINCT i.id, i.symbol FROM positions p
         JOIN instruments i ON i.id = p.instrument_id
         WHERE i.class = 'mutual_fund'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FundHolding{}
	for rows.Next() {
		var h FundHolding
		if err := rows.Scan(&h.ID, &h.Symbol); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (p *Positions) LongFundNames() ([]string, error) {
	rows, err := p.db.Query(
		`SELECT i.name FROM positions p JOIN instruments i ON i.id = p.instrument_id
         WHERE p.mode = 'long' AND p.state <> 'closed' AND i.class = 'mutual_fund'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

func (p *Positions) OpenCount(instrumentID string) (int64, error) {
	var n int64
	err := p.db.QueryRow(
		"SELECT COUNT(*) FROM positions WHERE instrument_id = ? AND state = 'open'", instrumentID,
	).Scan(&n)
	return n, err
}

type LedgerRow struct {
	ID              string
	Symbol          string
	Name            string
	Class           string
	Qty             float64
	AvgCost         float64
	Stop            sql.NullFloat64
	Target          sql.NullFloat64
	TargetProfitPct sql.NullFloat64
	State           string
	LTP             sql.NullFloat64
}

func (p *Positions) LedgerRows(mode string) ([]LedgerRow, error) {
	rows, err := p.db.Query(
		`SELECT p.id AS id, i.symbol AS symbol, i.name AS name, i.class AS class, p.qty AS qty,
                p.avg_cost AS avg_cost, p.stop AS stop, p.target AS target,
                i.target_profit_pct AS target_profit_pct, p.state AS state,
                (SELECT b.close FROM bars b WHERE b.instrument_id = p.instrument_id
                 ORDER BY b.ts DESC LIMIT 1) AS ltp
         FROM positions p JOIN instruments i ON i.id = p.instrument_id
         WHERE p.mode = ? AND i.active = 1 AND p.state IN ('open', 'closed')
         ORDER BY p.id DESC`,
		mode,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LedgerRow{}
	for rows.Next() {
		var r LedgerRow
		if err := rows.Scan(&r.ID, &r.Symbol, &r.Name, &r.Class, &r.Qty, &r.AvgCost,
			&r.Stop, &r.Target, &r.TargetProfitPct, &r.State, &r.LTP); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Signals) CountFundProposals(reasonLike, since string) (int64, error) {
	var n int64
	err := s.db.QueryRow(
		`SELECT COUNT(*) FROM signals WHERE kind = 'fundscan' AND reason_json LIKE ? AND created_at >= ?`,
		reasonLike, since,
	).Scan(&n)
	return n, err
}

func (s *Signals) InsertFundProposal(id, instrumentID string, nav float64, validUntil, reasonJSON, createdAt string) error {
	_, err := s.db.Exec(
		`INSERT INTO signals (id, instrument_id, action, qty, entry, valid_until, reason_json,
            created_at, confidence, mode, kind, status)
         VALUES (?, ?, 'BUY', NULL, ?, ?, ?, ?, NULL, 'long', 'fundscan', 'pending')`,
		id, instrumentID, nav, validUntil, reasonJSON, createdAt,
	)
	return err
}

func (s *Settings) Update(key, value string) error {
	_, err := s.db.Exec("UPDATE settings SET value = ? WHERE key = ?", value, key)
	return err
}

type APIKeyRow struct {
	ID         string
	Name       string
	Scope      string
	Prefix     string
	CreatedAt  string
	ExpiresAt  sql.NullString
	LastUsedAt sql.NullString
	RevokedAt  sql.NullString
}

type APIKeys struct{ db *sql.DB }

func NewAPIKeys(db *sql.DB) *APIKeys { return &APIKeys{db: db} }

func (a *APIKeys) Insert(k APIKeyRow, hash string) error {
	_, err := a.db.Exec(
		`INSERT INTO api_keys (id, name, scope, key_hash, prefix, created_at, expires_at)
         VALUES (?, ?, ?, ?, ?, ?, ?)`,
		k.ID, k.Name, k.Scope, hash, k.Prefix, k.CreatedAt, k.ExpiresAt,
	)
	return err
}

func (a *APIKeys) ByHash(hash string) (APIKeyRow, error) {
	var k APIKeyRow
	err := a.db.QueryRow(
		`SELECT id, name, scope, prefix, created_at, expires_at, last_used_at, revoked_at
           FROM api_keys WHERE key_hash = ?`, hash,
	).Scan(&k.ID, &k.Name, &k.Scope, &k.Prefix, &k.CreatedAt, &k.ExpiresAt, &k.LastUsedAt, &k.RevokedAt)
	return k, err
}

func (a *APIKeys) Touch(id, at string) error {
	_, err := a.db.Exec("UPDATE api_keys SET last_used_at = ? WHERE id = ?", at, id)
	return err
}

func (a *APIKeys) List() ([]APIKeyRow, error) {
	rows, err := a.db.Query(
		`SELECT id, name, scope, prefix, created_at, expires_at, last_used_at, revoked_at
           FROM api_keys ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIKeyRow{}
	for rows.Next() {
		var k APIKeyRow
		if err := rows.Scan(&k.ID, &k.Name, &k.Scope, &k.Prefix, &k.CreatedAt, &k.ExpiresAt,
			&k.LastUsedAt, &k.RevokedAt); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (a *APIKeys) Revoke(id, at string) (bool, error) {
	res, err := a.db.Exec(
		"UPDATE api_keys SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL", at, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

type PlanCandidateRow struct {
	Symbol string
	Name   string
	Close  float64
	Ret5   float64
	DMA50  sql.NullFloat64
	DMA200 sql.NullFloat64
	Slice  string
}

type PlanCandidates struct{ db *sql.DB }

func NewPlanCandidates(db *sql.DB) *PlanCandidates { return &PlanCandidates{db: db} }

func (p *PlanCandidates) ForDay(day string) ([]PlanCandidateRow, error) {
	rows, err := p.db.Query(
		"SELECT symbol, name, close, ret5, dma50, dma200, slice FROM plan_candidates WHERE day = ? ORDER BY slice, ret5 DESC", day)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlanCandidateRow{}
	for rows.Next() {
		var r PlanCandidateRow
		if err := rows.Scan(&r.Symbol, &r.Name, &r.Close, &r.Ret5, &r.DMA50, &r.DMA200, &r.Slice); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (p *PlanCandidates) Store(day string, c PlanCandidateRow, addedAt string) error {
	_, err := p.db.Exec(
		`INSERT INTO plan_candidates (day, symbol, name, close, ret5, dma50, dma200, slice, added_at)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
         ON CONFLICT(day, symbol) DO NOTHING`,
		day, c.Symbol, c.Name, c.Close, c.Ret5, c.DMA50, c.DMA200, c.Slice, addedAt,
	)
	return err
}

type Notifications struct{ db *sql.DB }

func NewNotifications(db *sql.DB) *Notifications { return &Notifications{db: db} }

func (n *Notifications) IDByDedupeKey(key string) (string, error) {
	var id string
	err := n.db.QueryRow("SELECT id FROM notifications WHERE dedupe_key = ?", key).Scan(&id)
	return id, err
}

func (n *Notifications) Insert(id string, signalID *string, sentAt, channel, dedupeKey string) error {
	_, err := n.db.Exec(
		"INSERT INTO notifications (id, signal_id, sent_at, channel, dedupe_key) VALUES (?, ?, ?, ?, ?)",
		id, signalID, sentAt, channel, dedupeKey,
	)
	return err
}

type SignalWindow struct {
	Total    int64
	Pending  int64
	Approved int64
	Rejected int64
}

type HousekeepingTx struct{ tx *sql.Tx }

func NewHousekeepingTx(tx *sql.Tx) *HousekeepingTx { return &HousekeepingTx{tx: tx} }

func (h *HousekeepingTx) SettingValue(key string) (sql.NullString, error) {
	var v sql.NullString
	err := h.tx.QueryRow("SELECT value FROM settings WHERE key = ?", key).Scan(&v)
	return v, err
}

func (h *HousekeepingTx) PutSetting(key, value string, now time.Time) error {
	_, err := h.tx.Exec(
		`INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
         ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, tstamp.From(now))
	return err
}

func (h *HousekeepingTx) PruneNews(before string) (int64, error) {
	return h.affected("DELETE FROM news WHERE published_at < ?", before)
}

func (h *HousekeepingTx) ClearPairOnRejected(before string) (int64, error) {
	return h.affected(
		`UPDATE signals SET pair_id = NULL
          WHERE pair_id IN (SELECT id FROM signals WHERE status = 'rejected' AND created_at < ?)`,
		before)
}

func (h *HousekeepingTx) PruneRejectedNotifications(before string) (int64, error) {
	return h.affected(
		`DELETE FROM notifications
          WHERE signal_id IN (SELECT id FROM signals WHERE status = 'rejected' AND created_at < ?)`,
		before)
}

func (h *HousekeepingTx) PruneRejectedSignals(before string) (int64, error) {
	return h.affected("DELETE FROM signals WHERE status = 'rejected' AND created_at < ?", before)
}

func (h *HousekeepingTx) PruneCalls(before string) (int64, error) {
	return h.affected("DELETE FROM api_calls WHERE ts < ?", before)
}

func (h *HousekeepingTx) PruneRuns(before string) (int64, error) {
	return h.affected("DELETE FROM runs WHERE started_at < ?", before)
}

func (h *HousekeepingTx) PruneSearches(before string) (int64, error) {
	return h.affected("DELETE FROM search_results WHERE ts < ?", before)
}

func (h *HousekeepingTx) PruneMemos(before string) (int64, error) {
	return h.affected("DELETE FROM llm_memos WHERE decided_at < ?", before)
}

func (h *HousekeepingTx) PruneTrendBefore(day string) (int64, error) {
	return h.affected("DELETE FROM trend_candidates WHERE day < ?", day)
}

func (h *HousekeepingTx) PrunePlanCandidatesBefore(day string) (int64, error) {
	return h.affected("DELETE FROM plan_candidates WHERE day < ?", day)
}

func (h *HousekeepingTx) PruneNotificationsBefore(cut string) (int64, error) {
	return h.affected("DELETE FROM notifications WHERE sent_at < ?", cut)
}

func (h *HousekeepingTx) PruneExpiredWatchlist(at string) (int64, error) {
	return h.affected("DELETE FROM watchlist WHERE lease_until < ?", at)
}

func (h *HousekeepingTx) SignalWindow(from, until string) (SignalWindow, error) {
	var w SignalWindow
	err := h.tx.QueryRow(
		`SELECT COUNT(*),
		            COALESCE(SUM(CASE WHEN status = 'pending' THEN 1 ELSE 0 END), 0),
		            COALESCE(SUM(CASE WHEN status = 'approved' THEN 1 ELSE 0 END), 0),
		            COALESCE(SUM(CASE WHEN status = 'rejected' THEN 1 ELSE 0 END), 0)
		       FROM signals WHERE created_at >= ? AND created_at <= ?`,
		from, until).Scan(&w.Total, &w.Pending, &w.Approved, &w.Rejected)
	return w, err
}

func (h *HousekeepingTx) TopRejectReason(from, until string) (sql.NullString, int64, error) {
	var reason sql.NullString
	var n int64
	err := h.tx.QueryRow(
		`SELECT status_reason, COUNT(*) AS n
		       FROM signals
		      WHERE status = 'rejected' AND created_at >= ? AND created_at <= ?
		        AND TRIM(COALESCE(status_reason, '')) <> ''
		      GROUP BY status_reason
		      ORDER BY n DESC, status_reason ASC
		      LIMIT 1`, from, until).Scan(&reason, &n)
	if err != nil {
		return sql.NullString{}, 0, err
	}
	return reason, n, nil
}

func (h *HousekeepingTx) CountRejectedBefore(before string) (int64, error) {
	var n int64
	err := h.tx.QueryRow(
		`SELECT COUNT(*) FROM signals WHERE status = 'rejected' AND created_at < ?`, before).Scan(&n)
	return n, err
}

func (h *HousekeepingTx) InsertReviewRun(id string, now time.Time, summary string) error {
	_, err := h.tx.Exec(
		`INSERT INTO runs (id, prompt, trigger, status, started_at, finished_at, summary)
         VALUES (?, 'review', 'schedule', 'done', ?, ?, ?)`,
		id, tstamp.From(now), tstamp.From(now), summary)
	return err
}

func (h *HousekeepingTx) affected(q string, args ...any) (int64, error) {
	res, err := h.tx.Exec(q, args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}
