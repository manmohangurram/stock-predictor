package rules

import (
	"strings"
	"testing"
	"time"

	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/secrets"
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

// The complete proxy URL may carry a password, so it is sealed like one and the API only ever
// shows the host.
func TestTheCompleteProxyURLIsStoredSealed(t *testing.T) {
	p := pool(t)
	if err := Seed(p); err != nil {
		t.Fatal(err)
	}
	url := "http://mohan:p%40ss@10.0.0.2:3128"
	if err := SetSettings(p, SettingsPatch{Proxy: &url}); err != nil {
		t.Fatal(err)
	}
	stored, err := repo.For(p).Settings.All()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := stored["proxy"]; ok {
		t.Fatal("the URL was written to a plain settings row")
	}
	for key, value := range stored {
		if strings.Contains(value, "mohan") || strings.Contains(value, "p%40ss") || strings.Contains(value, "p@ss") {
			t.Fatalf("%s holds the proxy credentials in the clear: %q", key, value)
		}
	}
	if !secrets.IsEncrypted(stored["proxy_url"]) {
		t.Fatalf("proxy_url is %q, not sealed", stored["proxy_url"])
	}

	rt, err := LoadRuntime(p)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Proxy == nil || *rt.Proxy != "http://10.0.0.2:3128" {
		t.Fatalf("proxy %v", rt.Proxy)
	}
	if rt.ProxyUser == nil || *rt.ProxyUser != "mohan" {
		t.Fatalf("proxy user %v", rt.ProxyUser)
	}
	if rt.ProxyPass == nil || *rt.ProxyPass != "p@ss" {
		t.Fatalf("proxy pass %v", rt.ProxyPass)
	}
	s, err := GetSettings(p)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Runtime.ProxyConfigured || s.Runtime.ProxyHost != "10.0.0.2:3128" {
		t.Fatalf("view %+v", s.Runtime)
	}

	empty := ""
	if err := SetSettings(p, SettingsPatch{Proxy: &empty}); err != nil {
		t.Fatal(err)
	}
	rt, err = LoadRuntime(p)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Proxy != nil {
		t.Fatalf("a cleared proxy is still set: %v", *rt.Proxy)
	}
}

func TestEnablingAProviderNeedsItsFields(t *testing.T) {
	p := pool(t)
	on := true
	if err := SetSettings(p, SettingsPatch{PushgoEnabled: &on}); err == nil {
		t.Fatal("PushGo enabled with no channel")
	}
	channel := "chan-1"
	if err := SetSettings(p, SettingsPatch{PushgoChannel: &channel}); err != nil {
		t.Fatal(err)
	}
	if err := SetSettings(p, SettingsPatch{PushgoEnabled: &on}); err == nil {
		t.Fatal("PushGo enabled with no password")
	}
	pass := "password-1"
	if err := SetSettings(p, SettingsPatch{PushgoPassword: &pass}); err != nil {
		t.Fatal(err)
	}
	if err := SetSettings(p, SettingsPatch{PushgoEnabled: &on}); err != nil {
		t.Fatalf("PushGo refused: %v", err)
	}
	cfg, err := NotificationConfigFor(p)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.PushgoEnabled || cfg.PushgoChannel != channel || cfg.PushgoPassword != pass {
		t.Fatalf("cfg %+v", cfg)
	}
	if err := SetSettings(p, SettingsPatch{NtfyEnabled: &on}); err == nil {
		t.Fatal("ntfy enabled with no topic")
	}
	topic := "stock-predictor-abc"
	if err := SetSettings(p, SettingsPatch{NtfyTopic: &topic, NtfyEnabled: &on}); err != nil {
		t.Fatalf("ntfy refused: %v", err)
	}
	cfg, err = NotificationConfigFor(p)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.NtfyEnabled || cfg.NtfyTopic != topic {
		t.Fatalf("cfg %+v", cfg)
	}
}

func TestTheProviderKeyIsSealedWhenSaved(t *testing.T) {
	p := pool(t)
	if err := Seed(p); err != nil {
		t.Fatal(err)
	}
	key := "sk-live-provider-key"
	if err := SetSettings(p, SettingsPatch{DeepseekKey: &key}); err != nil {
		t.Fatal(err)
	}
	stored, err := repo.For(p).Settings.All()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored["deepseek_key"], key) || !secrets.IsEncrypted(stored["deepseek_key"]) {
		t.Fatalf("deepseek_key is not sealed: %q", stored["deepseek_key"])
	}
}
