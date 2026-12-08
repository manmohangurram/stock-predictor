// Package housekeeping is one daily job with the windows written down in the design: it is the
// only place rows leave the database, and every window is a constant here so the intent is a list.
package housekeeping

import (
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	"stock-predictor/internal/db/repo"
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
	last, _ := repo.For(pool).Settings.Get(housekeepingKey)
	if last != nil && *last == day {
		return report, nil
	}

	tx, err := pool.Begin()
	if err != nil {
		return report, err
	}
	defer tx.Rollback()

	h := repo.NewHousekeepingTx(tx)
	cut := func(d time.Duration) string { return tstamp.From(now.Add(-d)) }
	dayCut := func(d time.Duration) string {
		return now.Add(-d).In(time.FixedZone("IST", 330*60)).Format(dateFormat)
	}

	if report.News, err = h.PruneNews(cut(NewsWindow)); err != nil {
		return report, err
	}

	// The weekly review reads the decisions past the kept window before their rejection is pruned.
	reviewDue := true
	reviewLast, _ := h.SettingValue(reviewKey)
	if reviewLast.Valid {
		today, _ := time.Parse(dateFormat, day)
		if last, perr := time.Parse(dateFormat, reviewLast.String); perr == nil {
			reviewDue = today.Sub(last) > reviewWindow
		}
	}
	if reviewDue {
		if report.Reviews, err = writeReview(h, now, cut(RejectedWindow)); err != nil {
			return report, err
		}
		if err = h.PutSetting(reviewKey, day, now); err != nil {
			return report, err
		}
	}
	// A rejected signal keeps its pair alive; the pair is the approved leg that depended on it.
	if _, err = h.ClearPairOnRejected(cut(RejectedWindow)); err != nil {
		return report, err
	}
	if _, err = h.PruneRejectedNotifications(cut(RejectedWindow)); err != nil {
		return report, err
	}
	if report.Rejected, err = h.PruneRejectedSignals(cut(RejectedWindow)); err != nil {
		return report, err
	}
	if report.Calls, err = h.PruneCalls(cut(CallsWindow)); err != nil {
		return report, err
	}
	if report.Runs, err = h.PruneRuns(cut(RunsWindow)); err != nil {
		return report, err
	}
	if report.Searches, err = h.PruneSearches(cut(SearchWindow)); err != nil {
		return report, err
	}
	if report.Memos, err = h.PruneMemos(cut(MemoWindow)); err != nil {
		return report, err
	}
	if report.Trend, err = h.PruneTrendBefore(dayCut(TrendWindow)); err != nil {
		return report, err
	}
	if report.Plans, err = h.PrunePlanCandidatesBefore(dayCut(PlanWindow)); err != nil {
		return report, err
	}
	if report.Notify, err = h.PruneNotificationsBefore(cut(NotifyWindow)); err != nil {
		return report, err
	}
	// The watchlist lease: a name nobody acted on leaves without a decision.
	if report.WatchExpiry, err = h.PruneExpiredWatchlist(tstamp.From(now)); err != nil {
		return report, err
	}

	if err = h.PutSetting(housekeepingKey, day, now); err != nil {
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

func writeReview(h *repo.HousekeepingTx, now time.Time, before string) (int64, error) {
	weekAgo := tstamp.From(now.Add(-reviewWindow))
	until := tstamp.From(now)
	window, err := h.SignalWindow(weekAgo, until)
	if err != nil {
		return 0, err
	}
	summary := fmt.Sprintf("weekly review: %d decisions in the last 7 days — %d pending, %d approved, %d rejected",
		window.Total, window.Pending, window.Approved, window.Rejected)
	if reason, n, rerr := h.TopRejectReason(weekAgo, until); rerr == nil && reason.Valid {
		summary += fmt.Sprintf("; top reason: %s (%d)", reason.String, n)
	}
	pruned, err := h.CountRejectedBefore(before)
	if err != nil {
		return 0, err
	}
	if pruned > 0 {
		summary += fmt.Sprintf("; %d rejected decisions older than a week are pruned", pruned)
	}
	if err := h.InsertReviewRun(ids.New(), now, summary); err != nil {
		return 0, err
	}
	return 1, nil
}
