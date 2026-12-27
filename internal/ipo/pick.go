package ipo

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/schedule"
	"stock-predictor/internal/watchlist"
)

const (
	assumedReason = "assumed not allotted — the listing day arrived with no outcome recorded"
	watchReason   = "followed as a watch, so it lists straight into Watching"
)

// SettleDue settles every issue whose listing day has arrived: watches and not-allotted rows move
// to Watching and leave the tracker, allotted rows are deleted, applied rows wait for a late click.
func SettleDue(pool *sql.DB, now time.Time) (bool, string, error) {
	due, err := pickDueRows(pool, now)
	if err != nil {
		return false, "", err
	}
	settled, watched := 0, 0
	for _, row := range due {
		if err := settle(pool, row, now); err != nil {
			return settled > 0, "", err
		}
		settled++
		if row.Status != StatusAllotted {
			watched++
		}
	}
	if settled == 0 {
		return false, "", nil
	}
	switch {
	case watched == 0:
		return true, plural(settled, "one issue left the tracker",
			fmt.Sprintf("%d issues left the tracker", settled)), nil
	case watched == settled:
		return true, plural(watched, "one issue moved to Watching",
			fmt.Sprintf("%d issues moved to Watching", watched)), nil
	default:
		return true, fmt.Sprintf("%d issues settled, %d moved to Watching", settled, watched), nil
	}
}

// settle writes the watch row and then either drops the issue or marks it, in one transaction.
func settle(pool *sql.DB, row Row, now time.Time) error {
	if row.Status == StatusAllotted {
		_, err := repo.For(pool).IPOs.DeleteByID(row.ID)
		return err
	}
	symbol := yahoo(*row.Symbol)
	return repo.For(pool).IPOs.Settle(repo.SettleInput{
		IPOID:      row.ID,
		Symbol:     symbol,
		Name:       row.Name,
		Remove:     row.AppliedQty == 0 || row.Status == StatusNotAllotted,
		Reason:     assumedReason,
		LeaseUntil: now.Add(watchlist.Lease),
		Now:        now,
	})
}

// pickDueRows is every issue whose listing day has arrived and which nothing has settled yet.
func pickDueRows(pool *sql.DB, now time.Time) ([]Row, error) {
	rows, err := List(pool)
	if err != nil {
		return nil, err
	}
	today := schedule.ISTDay(now)
	out := []Row{}
	for _, r := range rows {
		if r.PickedAt != nil && r.Status == StatusApplied {
			continue
		}
		if r.ListsAt > today || r.Symbol == nil || strings.TrimSpace(*r.Symbol) == "" {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
