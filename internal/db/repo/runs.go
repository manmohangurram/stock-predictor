package repo

import (
	"database/sql"
	"time"

	"stock-predictor/internal/tstamp"
)

type Run struct {
	ID             string
	Prompt         string
	Trigger        string
	Status         string
	StartedAt      string
	FinishedAt     *string
	Summary        *string
	ConversationID *string
	Error          *string
}

type Runs struct{ db *sql.DB }

func NewRuns(db *sql.DB) *Runs { return &Runs{db: db} }

func (r *Runs) Start(id, prompt, trigger string, now time.Time, summary *string) error {
	_, err := r.db.Exec(
		`INSERT INTO runs (id, prompt, trigger, status, started_at, summary)
         VALUES (?, ?, ?, 'running', ?, ?)`,
		id, prompt, trigger, tstamp.From(now), summary)
	return err
}

func (r *Runs) Attach(id, conversationID string) error {
	_, err := r.db.Exec("UPDATE runs SET conversation_id = ? WHERE id = ?", conversationID, id)
	return err
}

func (r *Runs) Finish(id, summary string, conversationID *string, now time.Time) error {
	_, err := r.db.Exec(
		`UPDATE runs SET status = 'done', finished_at = ?, summary = ?,
            conversation_id = COALESCE(?, conversation_id)
         WHERE id = ?`,
		tstamp.From(now), summary, conversationID, id)
	return err
}

func (r *Runs) Fail(id, failure string, now time.Time) error {
	_, err := r.db.Exec(
		"UPDATE runs SET status = 'failed', finished_at = ?, error = ? WHERE id = ?",
		tstamp.From(now), failure, id)
	return err
}

func (r *Runs) CloseOrphans(now time.Time) (int64, error) {
	res, err := r.db.Exec(
		`UPDATE runs SET status = 'failed', finished_at = ?,
            error = COALESCE(error, 'the process stopped before this finished')
         WHERE status = 'running'`,
		tstamp.From(now))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Recent is newest first, optionally only one prompt's; a nil prompt is every kind.
func (r *Runs) Recent(prompt *string, limit int64) ([]Run, error) {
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
	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	return scanRuns(rows)
}

func (r *Runs) CountSince(start time.Time) (int64, error) {
	var n int64
	err := r.db.QueryRow("SELECT COUNT(*) FROM runs WHERE started_at >= ?",
		tstamp.From(start)).Scan(&n)
	return n, err
}

// LatestByPrompt is the most recent run of each prompt, by started_at rather than by id: the uuid
// rewrite gave older runs random ids, so MAX(id) was not a clock.
func (r *Runs) LatestByPrompt() ([]Run, error) {
	rows, err := r.db.Query(
		`SELECT id, prompt, trigger, status, started_at, finished_at, summary,
                conversation_id, error
         FROM runs r
         WHERE r.id = (SELECT x.id FROM runs x WHERE x.prompt = r.prompt
                       ORDER BY x.started_at DESC, x.id DESC LIMIT 1)
         ORDER BY r.prompt`)
	if err != nil {
		return nil, err
	}
	return scanRuns(rows)
}

func (r *Runs) Running() (int64, error) {
	var n int64
	err := r.db.QueryRow("SELECT COUNT(*) FROM runs WHERE status = 'running'").Scan(&n)
	return n, err
}

func scanRuns(rows *sql.Rows) ([]Run, error) {
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		var run Run
		var finished, summary, conversation, errText sql.NullString
		if err := rows.Scan(&run.ID, &run.Prompt, &run.Trigger, &run.Status, &run.StartedAt,
			&finished, &summary, &conversation, &errText); err != nil {
			return nil, err
		}
		if finished.Valid {
			run.FinishedAt = &finished.String
		}
		if summary.Valid {
			run.Summary = &summary.String
		}
		if conversation.Valid {
			run.ConversationID = &conversation.String
		}
		if errText.Valid {
			run.Error = &errText.String
		}
		out = append(out, run)
	}
	return out, rows.Err()
}
