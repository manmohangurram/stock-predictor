package repo

import (
	"database/sql"
	"log/slog"

	"stock-predictor/internal/models"
)

const upsertBar = `INSERT INTO bars (instrument_id, ts, open, high, low, close, volume, resolution)
	 VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	 ON CONFLICT(instrument_id, ts) DO UPDATE SET
	   open = excluded.open, high = excluded.high, low = excluded.low,
	   close = excluded.close, volume = excluded.volume, resolution = excluded.resolution`

type Bars struct{ db *sql.DB }

func NewBars(db *sql.DB) *Bars { return &Bars{db: db} }

// Recent is the newest limit daily bars for one instrument, oldest first.
func (b *Bars) Recent(instrumentID string, limit int) ([]models.Bar, error) {
	return b.Series(instrumentID, "daily", limit)
}

// Upsert writes daily bars. One transaction per batch, and only the tail is written: rows at or
// after the newest stored ts, which keeps a poll's write at a fraction of a millisecond.
func (b *Bars) Upsert(instrumentID string, bars []models.Bar) error {
	return b.UpsertAt(instrumentID, "daily", bars)
}

// UpsertAt is Upsert with the resolution written explicitly, so a row says which series it belongs
// to without a second table.
func (b *Bars) UpsertAt(instrumentID, resolution string, bars []models.Bar) error {
	var last string
	err := b.db.QueryRow(
		"SELECT ts FROM bars WHERE instrument_id = ? AND resolution = ? ORDER BY ts DESC LIMIT 1",
		instrumentID, resolution,
	).Scan(&last)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	fresh := []models.Bar{}
	for _, bar := range bars {
		if bar.Ts >= last {
			fresh = append(fresh, bar)
		}
	}
	if len(fresh) == 0 {
		slog.Debug("bars unchanged", "instrument", instrumentID, "received", len(bars))
		return nil
	}
	slog.Debug("bars writing", "instrument", instrumentID, "fresh", len(fresh), "received", len(bars))
	tx, err := b.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, bar := range fresh {
		if _, err := tx.Exec(upsertBar,
			instrumentID, bar.Ts, bar.Open, bar.High, bar.Low, bar.Close, bar.Volume, resolution,
		); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// A daily write is the only moment the series grows, so it is the only place the fold has to
	// run: the dense tail is trimmed and everything older becomes a bucket.
	if resolution == "daily" {
		if _, _, err := b.Fold(instrumentID); err != nil {
			return err
		}
	}
	return nil
}

// Latest is the newest daily close for one instrument.
func (b *Bars) Latest(instrumentID string) (float64, bool) {
	var close float64
	err := b.db.QueryRow(
		`SELECT close FROM bars WHERE instrument_id = ? AND resolution = 'daily'
          ORDER BY ts DESC LIMIT 1`, instrumentID).Scan(&close)
	return close, err == nil
}

// LastN is the newest limit daily bars, newest first.
func (b *Bars) LastN(instrumentID string, limit int) ([]models.Bar, error) {
	rows, err := b.db.Query(
		`SELECT high, low, close FROM bars WHERE instrument_id = ? AND resolution = 'daily'
          ORDER BY ts DESC LIMIT ?`, instrumentID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Bar{}
	for rows.Next() {
		var bar models.Bar
		if err := rows.Scan(&bar.High, &bar.Low, &bar.Close); err != nil {
			return nil, err
		}
		out = append(out, bar)
	}
	return out, rows.Err()
}

// Series is one resolution as a plain series, oldest first.
func (b *Bars) Series(instrumentID, resolution string, limit int) ([]models.Bar, error) {
	rows, err := b.db.Query(
		`SELECT ts, COALESCE(open, close), COALESCE(high, close), COALESCE(low, close), close,
                COALESCE(volume, 0)
         FROM bars WHERE instrument_id = ? AND resolution = ? ORDER BY ts DESC LIMIT ?`,
		instrumentID, resolution, limit)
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

// ChartSeries is one resolution as a chart reads it: a bucket presents its mean as the close and
// its extremes as the range, so the chart draws it like any other row.
func (b *Bars) ChartSeries(instrumentID, resolution string, limit int) ([]models.Bar, error) {
	if resolution != "bucket" {
		return b.Series(instrumentID, resolution, limit)
	}
	buckets, err := b.buckets(instrumentID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]models.Bar, 0, len(buckets))
	for _, bucket := range buckets {
		out = append(out, models.Bar{
			Ts: bucket.EndsOn, Open: bucket.Mean, High: bucket.High, Low: bucket.Low,
			Close: bucket.Mean, Volume: int64(bucket.Sessions),
		})
	}
	return out, nil
}

// DailyWithBuckets is the folded series a stored fallback needs: the newest daily rows in full, and
// the buckets that carry everything older, oldest first.
func (b *Bars) DailyWithBuckets(instrumentID string, dailyLimit, bucketLimit int) ([]models.Bar, []models.Bucket, error) {
	daily, err := b.Series(instrumentID, "daily", dailyLimit)
	if err != nil {
		return nil, nil, err
	}
	buckets, err := b.buckets(instrumentID, bucketLimit)
	if err != nil {
		return nil, nil, err
	}
	return daily, buckets, nil
}

func (b *Bars) buckets(instrumentID string, limit int) ([]models.Bucket, error) {
	rows, err := b.db.Query(
		`SELECT ts, close, COALESCE(high, close), COALESCE(low, close), COALESCE(volume, 0)
         FROM bars WHERE instrument_id = ? AND resolution = 'bucket' ORDER BY ts DESC LIMIT ?`,
		instrumentID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Bucket{}
	for rows.Next() {
		var bucket models.Bucket
		var sessions float64
		if err := rows.Scan(&bucket.EndsOn, &bucket.Mean, &bucket.High, &bucket.Low, &sessions); err != nil {
			return nil, err
		}
		bucket.Sessions = int(sessions)
		out = append(out, bucket)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, rows.Err()
}

// Fold keeps the newest models.DailyFloor daily rows and folds everything older into buckets of
// models.BucketSessions, so the table holds one shape per period. Idempotent: a second run finds
// nothing above the floor and writes nothing.
func (b *Bars) Fold(instrumentID string) (kept, folded int, err error) {
	all, err := b.Series(instrumentID, "daily", 1_000_000)
	if err != nil {
		return 0, 0, err
	}
	if len(all) < models.DailyFloor+models.BucketSessions {
		return len(all), 0, nil
	}
	keepFrom := len(all) - models.DailyFloor
	older := all[:keepFrom]
	cut := all[keepFrom].Ts

	// Groups are taken from the newest end of the folded run, so the boundary next to the daily rows
	// is aligned; the remainder at the oldest end is one short bucket, far outside the windows.
	buckets := []models.Bucket{}
	for end := len(older); end > 0; {
		start := end - models.BucketSessions
		if start < 0 {
			start = 0
		}
		buckets = append(buckets, bucketOf(older[start:end]))
		end = start
	}

	tx, err := b.db.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(
		"DELETE FROM bars WHERE instrument_id = ? AND resolution = 'daily' AND ts < ?",
		instrumentID, cut,
	); err != nil {
		return 0, 0, err
	}
	for _, bucket := range buckets {
		if _, err := tx.Exec(upsertBar,
			instrumentID, bucket.EndsOn, bucket.Mean, bucket.High, bucket.Low, bucket.Mean,
			float64(bucket.Sessions), "bucket",
		); err != nil {
			return 0, 0, err
		}
	}
	if err := pruneBuckets(tx, instrumentID); err != nil {
		return 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	slog.Debug("bars folded", "instrument", instrumentID, "kept", models.DailyFloor,
		"buckets", len(buckets))
	return models.DailyFloor, len(older), nil
}

func bucketOf(run []models.Bar) models.Bucket {
	mean, high, low := 0.0, 0.0, 0.0
	for i, bar := range run {
		mean += bar.Close
		if i == 0 || bar.High > high {
			high = bar.High
		}
		if i == 0 || bar.Low < low {
			low = bar.Low
		}
	}
	return models.Bucket{
		EndsOn: run[len(run)-1].Ts, Sessions: len(run),
		Mean: mean / float64(len(run)), High: high, Low: low,
	}
}

func pruneBuckets(tx *sql.Tx, instrumentID string) error {
	var cut string
	err := tx.QueryRow(
		`SELECT ts FROM bars WHERE instrument_id = ? AND resolution = 'bucket'
         ORDER BY ts DESC LIMIT 1 OFFSET ?`, instrumentID, models.BucketKeep-1,
	).Scan(&cut)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(
		"DELETE FROM bars WHERE instrument_id = ? AND resolution = 'bucket' AND ts < ?",
		instrumentID, cut,
	)
	return err
}
