// Package runs records what the scheduler (or a person) started and how it ended.
//
// A run is opened before the work and closed after it, so the audit page can answer "is it
// running?" — something api_calls cannot, because a call row only exists once the reply lands.
package runs

import (
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	"stock-predictor/internal/ids"
	"stock-predictor/internal/tstamp"
)

// What was run. The string is stored, so a new kind needs no migration.
type Prompt string

const (
	Poll      Prompt = "poll"
	PlanStock Prompt = "plan_stock"
	PlanFund  Prompt = "plan_fund"
	// The trade purse's plan: every two hours in session, replacing the old per-stock pass.
	PlanTrade Prompt = "plan_trade"
	// Historical: the per-stock short-term pass, replaced by PlanTrade. Old rows still read.
	Short  Prompt = "short"
	Decide Prompt = "decide"
	Wire   Prompt = "wire"
	// The daily pull of NSE's issue list.
	IPO Prompt = "ipo"
	// A buy that did not fit the cash, asking what to sell.
	Rotate Prompt = "rotate"
)

func ParsePrompt(raw string) (Prompt, bool) {
	switch p := Prompt(raw); p {
	case Poll, PlanStock, PlanFund, PlanTrade, Short, Decide, Rotate, Wire, IPO:
		return p, true
	}
	return "", false
}

type Trigger string

const (
	TriggerSchedule Trigger = "schedule"
	TriggerChange   Trigger = "change"
	TriggerManual   Trigger = "manual"
)

type Run struct {
	ID             string  `json:"id"`
	Prompt         string  `json:"prompt"`
	Trigger        string  `json:"trigger"`
	Status         string  `json:"status"`
	StartedAt      string  `json:"started_at"`
	FinishedAt     *string `json:"finished_at"`
	Summary        *string `json:"summary"`
	ConversationID *string `json:"conversation_id"`
	Error          *string `json:"error"`
}

// Open a run. It exists while the work is still going, which is the whole point.
func Start(pool *sql.DB, prompt Prompt, trigger Trigger, symbol *string) (string, error) {
	var summary *string
	if symbol != nil {
		s := *symbol + " only"
		summary = &s
	}
	id := ids.New()
	_, err := pool.Exec(
		`INSERT INTO runs (id, prompt, trigger, status, started_at, summary)
         VALUES (?, ?, ?, 'running', ?, ?)`,
		id, string(prompt), string(trigger), tstamp.Now(), summary,
	)
	if err == nil {
		slog.Info("run started", "id", id, "prompt", prompt, "trigger", trigger)
	}
	return id, err
}

// Attach points a run at the conversation its call used, so the run and the call can be found
// from each other and Finish's nil does not clear it.
func Attach(pool *sql.DB, id, conversationID string) error {
	_, err := pool.Exec("UPDATE runs SET conversation_id = ? WHERE id = ?", conversationID, id)
	return err
}

// Close a run with one line a person can read.
func Finish(pool *sql.DB, id string, summary string, conversationID *string) error {
	_, err := pool.Exec(
		`UPDATE runs SET status = 'done', finished_at = ?, summary = ?,
            conversation_id = COALESCE(?, conversation_id)
         WHERE id = ?`,
		tstamp.Now(), summary, conversationID, id,
	)
	if err == nil {
		slog.Info("run finished", "id", id, "summary", summary)
	}
	return err
}

// Close a run that broke. The error is kept: a run that failed is still a thing that happened.
func Fail(pool *sql.DB, id string, failure string) error {
	_, err := pool.Exec(
		"UPDATE runs SET status = 'failed', finished_at = ?, error = ? WHERE id = ?",
		tstamp.Now(), failure, id,
	)
	if err == nil {
		slog.Warn("run failed", "id", id, "error", failure)
	}
	return err
}

// A run still marked running when the process died is not running any more. Called at boot so
// the page never shows a spinner that will not stop.
func CloseOrphans(pool *sql.DB, now time.Time) (int64, error) {
	res, err := pool.Exec(
		`UPDATE runs SET status = 'failed', finished_at = ?,
            error = COALESCE(error, 'the process stopped before this finished')
         WHERE status = 'running'`,
		tstamp.From(now),
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Recent runs, newest first, optionally only one prompt's. A nil prompt is every kind.
func Recent(pool *sql.DB, prompt *string, limit int64) ([]Run, error) {
	query := `SELECT id, prompt, trigger, status, started_at, finished_at, summary,
                conversation_id, error
         FROM runs`
	args := []any{}
	if prompt != nil && *prompt != "" {
		query += ` WHERE prompt = ?`
		args = append(args, *prompt)
	}
	query += ` ORDER BY started_at DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := pool.Query(query, args...)
	if err != nil {
		return nil, err
	}
	return scanRuns(rows)
}

// How many runs started today (IST): the page asks for one run, not fifty, to show this.
func TodayCount(pool *sql.DB) (int64, error) {
	ist := time.Now().UTC().Add(330 * time.Minute)
	midnight := time.Date(ist.Year(), ist.Month(), ist.Day(), 0, 0, 0, 0, time.UTC).Add(-330 * time.Minute)
	var n int64
	err := pool.QueryRow("SELECT COUNT(*) FROM runs WHERE started_at >= ?", tstamp.From(midnight)).
		Scan(&n)
	return n, err
}

// The most recent run of each prompt — one row per scheduled kind, however long ago it ran.
//
// By started_at, not by MAX(id): the uuid rewrite gave every older run a random id, so the key
// was not a clock and "last ran" kept showing an older run after a successful one.
func LatestByPrompt(pool *sql.DB) ([]Run, error) {
	rows, err := pool.Query(
		`SELECT id, prompt, trigger, status, started_at, finished_at, summary,
                conversation_id, error
         FROM runs r
         WHERE r.id = (SELECT x.id FROM runs x WHERE x.prompt = r.prompt
                       ORDER BY x.started_at DESC, x.id DESC LIMIT 1)
         ORDER BY r.prompt`,
	)
	if err != nil {
		return nil, err
	}
	return scanRuns(rows)
}

func Running(pool *sql.DB) (int64, error) {
	var n int64
	err := pool.QueryRow("SELECT COUNT(*) FROM runs WHERE status = 'running'").Scan(&n)
	return n, err
}

func scanRuns(rows *sql.Rows) ([]Run, error) {
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		var r Run
		var finished, summary, conversation, errText sql.NullString
		if err := rows.Scan(&r.ID, &r.Prompt, &r.Trigger, &r.Status, &r.StartedAt,
			&finished, &summary, &conversation, &errText); err != nil {
			return nil, err
		}
		if finished.Valid {
			r.FinishedAt = &finished.String
		}
		if summary.Valid {
			r.Summary = &summary.String
		}
		if conversation.Valid {
			r.ConversationID = &conversation.String
		}
		if errText.Valid {
			r.Error = &errText.String
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// A request to run something now, sent from the API to the loop that owns the clients.
type Manual struct {
	Kind   ManualKind
	Symbol string
}

type ManualKind string

const (
	ManualPoll      ManualKind = "poll"
	ManualPlanStock ManualKind = "plan_stock"
	ManualPlanFund  ManualKind = "plan_fund"
	ManualPlanTrade ManualKind = "plan_trade"

	ManualWire ManualKind = "wire"
	// The daily pull of NSE's issue list.
	ManualIPO ManualKind = "ipo"
	// One instrument, asked on its own — the precise version of a poll.
	ManualDecide ManualKind = "decide"
)

func (m Manual) String() string {
	if m.Kind == ManualDecide {
		return fmt.Sprintf("decide %s", m.Symbol)
	}
	return string(m.Kind)
}
