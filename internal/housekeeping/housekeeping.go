// Package housekeeping is one daily job with the windows written down in the design: it is the
// only place rows leave the database, and every window is a constant here so the intent is a list.
package housekeeping

import (
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	"stock-predictor/internal/ids"
	"stock-predictor/internal/schedule"
	"stock-predictor/internal/tstamp"
)

const (
	NewsWindow      = 7 * 24 * time.Hour
	RejectedWindow  = 7 * 24 * time.Hour
	CallsWindow     = 90 * 24 * time.Hour
	RunsWindow      = 90 * 24 * time.Hour
	SearchWindow    = 7 * 24 * time.Hour
	MemoWindow      = 30 * 24 * time.Hour
	TrendWindow     = 7 * 24 * time.Hour
	PlanWindow      = 30 * 24 * time.Hour
	NotifyWindow    = 30 * 24 * time.Hour
	housekeepingKey = "housekeeping_last"
	reviewKey       = "review_last"
	reviewWindow    = 7 * 24 * time.Hour
	dateFormat      = "2006-01-02"
)

// Report is what the daily prune removed, one number per window.
type Report struct {
	News        int64
	Rejected    int64
	Calls       int64
	Runs        int64
	Searches    int64
	Memos       int64
	Trend       int64
	Plans       int64
	Notify      int64
	WatchExpiry int64
	Reviews     int64
}

// Run prunes once per IST day. The order matters: a rejected signal's notifications go before the
// signal, and any surviving pair pointing at it is nulled, because the pair is a live choice.
func Run(pool *sql.DB, now time.Time) (Report, error) {
	report := Report{}
	day := schedule.ISTDay(now)
	var last sql.NullString
	_ = pool.QueryRow("SELECT value FROM settings WHERE key = ?", housekeepingKey).Scan(&last)
	if last.Valid && last.String == day {
		return report, nil
	}

	tx, err := pool.Begin()
	if err != nil {
		return report, err
	}
	defer tx.Rollback()

	exec := func(q string, args ...any) (int64, error) {
		res, err := tx.Exec(q, args...)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		return n, nil
	}
	cut := func(d time.Duration) string { return tstamp.From(now.Add(-d)) }
	dayCut := func(d time.Duration) string {
		return now.Add(-d).In(time.FixedZone("IST", 330*60)).Format(dateFormat)
	}

	if report.News, err = exec("DELETE FROM news WHERE published_at < ?", cut(NewsWindow)); err != nil {
		return report, err
	}

	// The weekly review reads the decisions past the kept window before their rejection is pruned.
	reviewDue := true
	var reviewLast sql.NullString
	_ = tx.QueryRow("SELECT value FROM settings WHERE key = ?", reviewKey).Scan(&reviewLast)
	if reviewLast.Valid {
		today, _ := time.Parse(dateFormat, day)
		if last, perr := time.Parse(dateFormat, reviewLast.String); perr == nil {
			reviewDue = today.Sub(last) > reviewWindow
		}
	}
	if reviewDue {
		if report.Reviews, err = writeReview(tx, now, cut(RejectedWindow)); err != nil {
			return report, err
		}
		if _, err = tx.Exec(
			`INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
	         ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
			reviewKey, day, tstamp.From(now)); err != nil {
			return report, err
		}
	}
	// A rejected signal keeps its pair alive; the pair is the approved leg that depended on it.
	if _, err = exec(
		`UPDATE signals SET pair_id = NULL
          WHERE pair_id IN (SELECT id FROM signals WHERE status = 'rejected' AND created_at < ?)`,
		cut(RejectedWindow)); err != nil {
		return report, err
	}
	if _, err = exec(
		`DELETE FROM notifications
          WHERE signal_id IN (SELECT id FROM signals WHERE status = 'rejected' AND created_at < ?)`,
		cut(RejectedWindow)); err != nil {
		return report, err
	}
	if report.Rejected, err = exec(
		"DELETE FROM signals WHERE status = 'rejected' AND created_at < ?", cut(RejectedWindow)); err != nil {
		return report, err
	}
	if report.Calls, err = exec("DELETE FROM api_calls WHERE ts < ?", cut(CallsWindow)); err != nil {
		return report, err
	}
	if report.Runs, err = exec("DELETE FROM runs WHERE started_at < ?", cut(RunsWindow)); err != nil {
		return report, err
	}
	if report.Searches, err = exec("DELETE FROM search_results WHERE ts < ?", cut(SearchWindow)); err != nil {
		return report, err
	}
	if report.Memos, err = exec("DELETE FROM llm_memos WHERE decided_at < ?", cut(MemoWindow)); err != nil {
		return report, err
	}
	if report.Trend, err = exec("DELETE FROM trend_candidates WHERE day < ?", dayCut(TrendWindow)); err != nil {
		return report, err
	}
	if report.Plans, err = exec("DELETE FROM plan_candidates WHERE day < ?", dayCut(PlanWindow)); err != nil {
		return report, err
	}
	if report.Notify, err = exec("DELETE FROM notifications WHERE sent_at < ?", cut(NotifyWindow)); err != nil {
		return report, err
	}
	// The watchlist lease: a name nobody acted on leaves without a decision.
	if report.WatchExpiry, err = exec("DELETE FROM watchlist WHERE lease_until < ?", tstamp.From(now)); err != nil {
		return report, err
	}

	if _, err = tx.Exec(
		`INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
         ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		housekeepingKey, day, tstamp.From(now)); err != nil {
		return report, err
	}
	if err := tx.Commit(); err != nil {
		return report, err
	}
	slog.Info("housekeeping", "day", day, "news", report.News, "rejected", report.Rejected,
		"calls", report.Calls, "runs", report.Runs, "watch_expiry", report.WatchExpiry,
		"reviews", report.Reviews)
	return report, nil
}

func writeReview(tx *sql.Tx, now time.Time, before string) (int64, error) {
	weekAgo := tstamp.From(now.Add(-reviewWindow))
	until := tstamp.From(now)
	var total, pending, approved, rejected int
	if err := tx.QueryRow(
		`SELECT COUNT(*),
		            COALESCE(SUM(CASE WHEN status = 'pending' THEN 1 ELSE 0 END), 0),
		            COALESCE(SUM(CASE WHEN status = 'approved' THEN 1 ELSE 0 END), 0),
		            COALESCE(SUM(CASE WHEN status = 'rejected' THEN 1 ELSE 0 END), 0)
		       FROM signals WHERE created_at >= ? AND created_at <= ?`,
		weekAgo, until).Scan(&total, &pending, &approved, &rejected); err != nil {
		return 0, err
	}
	summary := fmt.Sprintf("weekly review: %d decisions in the last 7 days — %d pending, %d approved, %d rejected",
		total, pending, approved, rejected)
	var reason sql.NullString
	var n int
	if err := tx.QueryRow(
		`SELECT status_reason, COUNT(*) AS n
		       FROM signals
		      WHERE status = 'rejected' AND created_at >= ? AND created_at <= ?
		        AND TRIM(COALESCE(status_reason, '')) <> ''
		      GROUP BY status_reason
		      ORDER BY n DESC, status_reason ASC
		      LIMIT 1`, weekAgo, until).Scan(&reason, &n); err == nil && reason.Valid {
		summary += fmt.Sprintf("; top reason: %s (%d)", reason.String, n)
	}
	var pruned int
	if err := tx.QueryRow(
		`SELECT COUNT(*) FROM signals WHERE status = 'rejected' AND created_at < ?`, before).
		Scan(&pruned); err != nil {
		return 0, err
	}
	if pruned > 0 {
		summary += fmt.Sprintf("; %d rejected decisions older than a week are pruned", pruned)
	}
	if _, err := tx.Exec(
		`INSERT INTO runs (id, prompt, trigger, status, started_at, finished_at, summary)
         VALUES (?, 'review', 'schedule', 'done', ?, ?, ?)`,
		ids.New(), tstamp.From(now), tstamp.From(now), summary); err != nil {
		return 0, err
	}
	return 1, nil
}
