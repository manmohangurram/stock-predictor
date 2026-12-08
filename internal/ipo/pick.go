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

// SettleDue moves every issue whose listing day has arrived into Watching. A row with no quantity
// is a watch and leaves the tracker; a row that was applied for is kept so a late allotted click
// still writes its fill.
func SettleDue(pool *sql.DB, now time.Time) (bool, string, error) {
	due, err := pickDueRows(pool, now)
	if err != nil {
		return false, "", err
	}
	settled := 0
	for _, row := range due {
		if err := settle(pool, row, now); err != nil {
			return settled > 0, "", err
		}
		settled++
	}
	if settled == 0 {
		return false, "", nil
	}
	note := plural(settled, "one issue moved to Watching",
		fmt.Sprintf("%d issues moved to Watching", settled))
	return true, note, nil
}

// settle writes the watch row and then either drops the issue or marks it, in one transaction.
func settle(pool *sql.DB, row Row, now time.Time) error {
	symbol := yahoo(*row.Symbol)
	return repo.For(pool).IPOs.Settle(repo.SettleInput{
		IPOID:      row.ID,
		Symbol:     symbol,
		Name:       row.Name,
		Remove:     row.AppliedQty == 0,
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
		if r.Status == StatusAllotted || r.PickedAt != nil {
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
