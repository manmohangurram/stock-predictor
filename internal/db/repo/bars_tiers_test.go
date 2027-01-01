package repo_test

import (
	"path/filepath"
	"testing"
	"time"

	"stock-predictor/internal/db"
	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/models"
)

func barsPool(t *testing.T) (*repo.Repos, string) {
	t.Helper()
	pool, err := db.ConnectAndMigrate(t.Context(), filepath.Join(t.TempDir(), "bars.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	id := "01a1f000-0000-7000-8000-0000000000b9"
	if _, err := pool.Exec(
		`INSERT INTO instruments (id, symbol, class, name, currency, active)
         VALUES (?, 'BARS.NS', 'stock', 'Bars', 'INR', 1)`, id); err != nil {
		t.Fatal(err)
	}
	return repo.For(pool), id
}

func dayStamps(n int, start time.Time) []models.Bar {
	out := make([]models.Bar, n)
	for i := range out {
		out[i] = models.Bar{
			Ts:   start.AddDate(0, 0, i).Format("2006-01-02T15:04:05.000000000+00:00"),
			Open: 100 + float64(i), High: 101 + float64(i), Low: 99 + float64(i), Close: 100.5 + float64(i),
		}
	}
	return out
}

func TestStoredIgnoresBuckets(t *testing.T) {
	r, id := barsPool(t)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := r.Bars.UpsertAt(id, "daily", dayStamps(1, base)); err != nil {
		t.Fatal(err)
	}
	if err := r.Bars.UpsertAt(id, "bucket", dayStamps(1, base.AddDate(0, 0, -13))); err != nil {
		t.Fatal(err)
	}
	got, err := r.Bars.Stored(id, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Ts != dayStamps(1, base)[0].Ts {
		t.Fatalf("stored bars mixed resolutions: %+v", got)
	}
}

func TestDailyUpsertsFoldOnlyWholeBuckets(t *testing.T) {
	r, id := barsPool(t)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := r.Bars.Upsert(id, dayStamps(models.DailyFloor, base)); err != nil {
		t.Fatal(err)
	}
	if err := r.Bars.Upsert(id, dayStamps(models.DailyFloor+1, base)[models.DailyFloor:]); err != nil {
		t.Fatal(err)
	}
	daily, buckets, err := r.Bars.DailyWithBuckets(id, 1000, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(daily) != models.DailyFloor+1 || len(buckets) != 0 {
		t.Fatalf("one extra day folded early: %d daily, %d buckets", len(daily), len(buckets))
	}
	extra := dayStamps(models.DailyFloor+models.BucketSessions, base)[models.DailyFloor+1:]
	if err := r.Bars.Upsert(id, extra); err != nil {
		t.Fatal(err)
	}
	daily, buckets, err = r.Bars.DailyWithBuckets(id, 1000, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(daily) != models.DailyFloor || len(buckets) != 1 || buckets[0].Sessions != models.BucketSessions {
		t.Fatalf("a full bucket must fold: %d daily, %+v", len(daily), buckets)
	}
}

func TestBucketLimitTakesTheNewestBuckets(t *testing.T) {
	r, id := barsPool(t)
	base := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < models.BucketKeep; i++ {
		ts := base.AddDate(0, 0, i).Format("2006-01-02T15:04:05.000000000+00:00")
		if err := r.Bars.UpsertAt(id, "bucket", []models.Bar{
			{Ts: ts, Open: float64(i), High: float64(i), Low: float64(i), Close: float64(i), Volume: 13},
		}); err != nil {
			t.Fatal(err)
		}
	}
	bars, err := r.Bars.ChartSeries(id, "bucket", 12)
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 12 {
		t.Fatalf("got %d buckets", len(bars))
	}
	wantFirst := base.AddDate(0, 0, models.BucketKeep-12).Format("2006-01-02T15:04:05.000000000+00:00")
	wantLast := base.AddDate(0, 0, models.BucketKeep-1).Format("2006-01-02T15:04:05.000000000+00:00")
	if bars[0].Ts != wantFirst || bars[len(bars)-1].Ts != wantLast {
		t.Fatalf("expected buckets ending %s..%s, got %s..%s",
			wantFirst, wantLast, bars[0].Ts, bars[len(bars)-1].Ts)
	}
}
