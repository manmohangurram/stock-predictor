package ipo

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"stock-predictor/internal/ids"
	"stock-predictor/internal/models"
	"stock-predictor/internal/schedule"
	"stock-predictor/internal/tstamp"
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
	tx, err := pool.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if err := watchIn(tx, symbol, row.Name, now); err != nil {
		return err
	}
	if row.AppliedQty == 0 {
		if _, err := tx.Exec("DELETE FROM ipos WHERE id = ?", row.ID); err != nil {
			return err
		}
		return tx.Commit()
	}
	if _, err := tx.Exec(
		`UPDATE ipos SET outcome_reason = ?, picked_at = ?, updated_at = ? WHERE id = ?`,
		assumedReason, tstamp.From(now), tstamp.From(now), row.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func watchIn(tx *sql.Tx, symbol, name string, now time.Time) error {
	var instrumentID string
	err := tx.QueryRow("SELECT id FROM instruments WHERE symbol = ?", symbol).Scan(&instrumentID)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = tx.Exec(
			`INSERT INTO instruments (id, symbol, class, name, currency, active)
			 VALUES (?, ?, ?, ?, 'INR', 0)`,
			ids.New(), symbol, string(models.ClassStock), name)
	}
	if err != nil {
		return err
	}
	var watched string
	err = tx.QueryRow("SELECT id FROM watchlist WHERE symbol = ?", symbol).Scan(&watched)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, sql.ErrNoRows):
		_, err = tx.Exec(
			`INSERT INTO watchlist (id, symbol, name, class, added_by, added_at, lease_until, state)
			 VALUES (?, ?, ?, ?, 'user', ?, ?, 'watching')`,
			ids.New(), symbol, name, string(models.ClassStock), tstamp.From(now),
			tstamp.From(now.Add(watchlist.Lease)))
		return err
	default:
		return err
	}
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
