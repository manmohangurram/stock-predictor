package repo

import (
	"database/sql"
	"time"

	"stock-predictor/internal/ids"
	"stock-predictor/internal/tstamp"
)

type CashEntry struct {
	Kind   string
	Amount float64
	Ref    string
	Mode   string
	Bucket string
}

type SettingKV struct {
	Key   string
	Value string
}

type CashLedger struct{ db *sql.DB }

func NewCashLedger(db *sql.DB) *CashLedger { return &CashLedger{db: db} }

func (c *CashLedger) BudgetTotal(mode string) (float64, error) {
	var sum sql.NullFloat64
	err := c.db.QueryRow(
		"SELECT SUM(amount) FROM cash_ledger WHERE kind = 'budget' AND mode = ?", mode,
	).Scan(&sum)
	return sum.Float64, err
}

func (c *CashLedger) SumInBucket(mode, bucket string) (float64, error) {
	var sum sql.NullFloat64
	err := c.db.QueryRow(
		"SELECT SUM(amount) FROM cash_ledger WHERE mode = ? AND COALESCE(bucket, '') = ?",
		mode, bucket,
	).Scan(&sum)
	return sum.Float64, err
}

func (c *CashLedger) HasEntries() (bool, error) {
	var n int64
	err := c.db.QueryRow("SELECT COUNT(*) FROM cash_ledger WHERE kind <> 'budget'").Scan(&n)
	return n > 0, err
}

func (c *CashLedger) Insert(e CashEntry, ts string) error {
	_, err := c.db.Exec(
		"INSERT INTO cash_ledger (ts, kind, amount, ref, mode, bucket) VALUES (?, ?, ?, ?, ?, ?)",
		ts, e.Kind, e.Amount, e.Ref, e.Mode, e.Bucket,
	)
	return err
}

func (c *CashLedger) PostMonth(entries []CashEntry, markers []SettingKV, now time.Time) error {
	tx, err := c.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stamp := tstamp.From(now)
	for _, e := range entries {
		if _, err := tx.Exec(
			"INSERT INTO cash_ledger (ts, kind, amount, ref, mode, bucket) VALUES (?, ?, ?, ?, ?, ?)",
			stamp, e.Kind, e.Amount, e.Ref, e.Mode, e.Bucket,
		); err != nil {
			return err
		}
	}
	for _, m := range markers {
		if _, err := tx.Exec(
			"INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at",
			m.Key, m.Value, stamp,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type CashLedgerTx struct{ tx *sql.Tx }

func NewCashLedgerTx(tx *sql.Tx) *CashLedgerTx { return &CashLedgerTx{tx: tx} }

func (c *CashLedgerTx) SumInBucket(mode, bucket string) (float64, error) {
	var sum sql.NullFloat64
	err := c.tx.QueryRow(
		"SELECT SUM(amount) FROM cash_ledger WHERE mode = ? AND COALESCE(bucket, '') = ?",
		mode, bucket,
	).Scan(&sum)
	return sum.Float64, err
}

func (c *CashLedgerTx) Insert(e CashEntry, ts string) error {
	_, err := c.tx.Exec(
		"INSERT INTO cash_ledger (ts, kind, amount, ref, mode, bucket) VALUES (?, ?, ?, ?, ?, ?)",
		ts, e.Kind, e.Amount, e.Ref, e.Mode, e.Bucket,
	)
	return err
}

func (p *Positions) CommittedCost(mode string) (float64, error) {
	var sum sql.NullFloat64
	err := p.db.QueryRow(
		"SELECT SUM(qty * avg_cost) FROM positions WHERE state <> 'closed' AND mode = ?", mode,
	).Scan(&sum)
	return sum.Float64, err
}

type IPOApplications struct{ db *sql.DB }

func NewIPOApplications(db *sql.DB) *IPOApplications { return &IPOApplications{db: db} }

func (a *IPOApplications) PendingTotal() (float64, error) {
	var sum sql.NullFloat64
	err := a.db.QueryRow(
		"SELECT SUM(amount) FROM ipo_applications WHERE status = 'pending'",
	).Scan(&sum)
	return sum.Float64, err
}

func (a *IPOApplications) Reserve(instrumentID string, qty, amount float64, now time.Time) error {
	_, err := a.db.Exec(
		"INSERT INTO ipo_applications (instrument_id, qty, amount, status, applied_at) VALUES (?, ?, ?, 'pending', ?)",
		instrumentID, qty, tstamp.From(now),
	)
	return err
}

func (s *Settings) All() (map[string]string, error) {
	rows, err := s.db.Query("SELECT key, value FROM settings")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		m[k] = v
	}
	return m, rows.Err()
}

type MemoState struct {
	LastPrice  sql.NullFloat64
	LastCallAt sql.NullString
}

func (m *Memos) Fingerprint(instrumentID string) (string, bool, error) {
	var stored string
	err := m.db.QueryRow(
		"SELECT headline_fp FROM llm_memos WHERE instrument_id = ?", instrumentID,
	).Scan(&stored)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return stored, true, nil
}

func (m *Memos) State(instrumentID string) (MemoState, bool, error) {
	var s MemoState
	err := m.db.QueryRow(
		"SELECT last_price, last_call_at FROM llm_memos WHERE instrument_id = ?", instrumentID,
	).Scan(&s.LastPrice, &s.LastCallAt)
	if err == sql.ErrNoRows {
		return MemoState{}, false, nil
	}
	if err != nil {
		return MemoState{}, false, err
	}
	return s, true, nil
}

func (m *Memos) RecordCall(instrumentID, headlineFP string, price float64, now time.Time) error {
	_, err := m.db.Exec(
		`INSERT INTO llm_memos (instrument_id, headline_fp, decided_at, last_price, last_call_at)
         VALUES (?, ?, ?, ?, ?)
         ON CONFLICT(instrument_id) DO UPDATE SET
             headline_fp = excluded.headline_fp,
             last_price = excluded.last_price, last_call_at = excluded.last_call_at`,
		instrumentID, headlineFP, tstamp.From(now), price, tstamp.From(now),
	)
	return err
}

func (m *Memos) Remember(instrumentID, headlineFP string, now time.Time) error {
	_, err := m.db.Exec(
		`INSERT INTO llm_memos (instrument_id, headline_fp, decided_at) VALUES (?, ?, ?)
         ON CONFLICT(instrument_id) DO UPDATE SET headline_fp = excluded.headline_fp,
             decided_at = excluded.decided_at`,
		instrumentID, headlineFP, tstamp.From(now),
	)
	return err
}

type APICallRecord struct {
	ConversationID   *string
	Round            *int64
	Endpoint         string
	Trigger          *string
	Purpose          *string
	PromptTemplate   *string
	PromptHash       *string
	RequestJSON      *string
	ResponseJSON     *string
	HTTPStatus       *int64
	PromptTokens     *int64
	CompletionTokens *int64
	LatencyMS        *int64
	ValidatorVerdict *string
	Error            *string
}

func (c *APICalls) Record(row APICallRecord, now time.Time) error {
	_, err := c.db.Exec(
		`INSERT INTO api_calls (id, ts, conversation_id, round, endpoint, purpose, prompt_template,
            prompt_hash, request_json, response_json, http_status, prompt_tokens,
            completion_tokens, latency_ms, validator_verdict, error, trigger)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ids.New(), tstamp.From(now), row.ConversationID, row.Round, row.Endpoint, row.Purpose,
		row.PromptTemplate, row.PromptHash, row.RequestJSON, row.ResponseJSON, row.HTTPStatus,
		row.PromptTokens, row.CompletionTokens, row.LatencyMS, row.ValidatorVerdict, row.Error,
		row.Trigger,
	)
	return err
}

func (c *APICalls) PruneBefore(cutoff string) (int64, error) {
	res, err := c.db.Exec("DELETE FROM api_calls WHERE ts < ?", cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (c *APICalls) ChatCountSince(start string) (int64, error) {
	var n int64
	err := c.db.QueryRow(
		"SELECT COUNT(*) FROM api_calls WHERE endpoint = 'chat' AND ts >= ?", start,
	).Scan(&n)
	return n, err
}
