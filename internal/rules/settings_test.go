package rules

import (
	"testing"
	"time"
)

// The Money tab sends the currency it loaded on every save. Once the ledger has entries that
// unchanged value tripped the lock, the write stopped there, and every field after it — the pause
// in particular — was lost with the error.
func TestSavingTheSameCurrencyDoesNotTripTheLock(t *testing.T) {
	p := pool(t)
	if err := Seed(p); err != nil {
		t.Fatal(err)
	}
	budget := 100000.0
	if err := SetSettings(p, SettingsPatch{Budget: &budget}); err != nil {
		t.Fatal(err)
	}
	if err := Record(p, NewCashEntry{Kind: CashBuy, Amount: -1, Reference: "test"}); err != nil {
		t.Fatal(err)
	}

	cur := "INR"
	from, to := "2026-12-02", "2026-12-09"
	if err := SetSettings(p, SettingsPatch{
		Currency: &cur,
		Pause: &PausePatch{Purses: map[string]PauseSpanPatch{
			PurseStock: {From: &from, To: &to},
		}},
	}); err != nil {
		t.Fatalf("re-saving the loaded currency was refused: %v", err)
	}
	w, err := PauseFor(p, time.Date(2026, 12, 5, 6, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if !w.Pauses(PurseStock) {
		t.Fatalf("the pause did not land: %+v", w)
	}

	other := "USD"
	if err := SetSettings(p, SettingsPatch{Currency: &other}); err == nil {
		t.Fatal("a different currency was accepted after the ledger had entries")
	}
}
