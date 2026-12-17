package notify

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"stock-predictor/internal/db"
	"stock-predictor/internal/models"
	"stock-predictor/internal/rules"
)

func pool(t *testing.T) *sql.DB {
	t.Helper()
	p, err := db.ConnectAndMigrate(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

func f64(v float64) *float64 { return &v }

func TestASellSaysWhichExitFired(t *testing.T) {
	stop := 90.0
	n := FromCandidate("INFY.NS", "Infosys", "INR", models.Candidate{
		Action: models.ActionSell, Qty: 10, Entry: 89, Stop: &stop,
		TimingNote: "limit order, intraday or next open",
	})
	if n == nil {
		t.Fatal("no notification")
	}
	if n.Priority != PriorityHigh || !strings.Contains(n.Title, "SELL") {
		t.Fatalf("%+v", n)
	}
	if !strings.Contains(n.Body, "stop 90.00 hit") {
		t.Fatalf("%q", n.Body)
	}
}

func TestABuyShowsBothExitsAndTheCost(t *testing.T) {
	stop, target := 90.0, 120.0
	n := FromCandidate("INFY.NS", "Infosys", "INR", models.Candidate{
		Action: models.ActionBuy, Qty: 10, Entry: 100, Stop: &stop, Target: &target,
		TimingNote: "limit order, intraday or next open",
	})
	if n == nil || n.Priority != PriorityDefault {
		t.Fatalf("%+v", n)
	}
	if !strings.Contains(n.Body, "cost 1000.00 INR") ||
		!strings.Contains(n.Body, "sell if ≤ 90.00") ||
		!strings.Contains(n.Body, "take profit ≥ 120.00") {
		t.Fatalf("%q", n.Body)
	}
}

func TestAnUnactionableActionMakesNoNotification(t *testing.T) {
	if n := FromCandidate("X", "X", "INR", models.Candidate{Action: models.ActionHold}); n != nil {
		t.Fatalf("%+v", n)
	}
}

func TestTheDedupeKeyIgnoresQuantity(t *testing.T) {
	stop := 90.0
	a := DedupeKey("INFY.NS", models.Candidate{Action: models.ActionBuy, Entry: 100, Stop: &stop})
	b := DedupeKey("INFY.NS", models.Candidate{Action: models.ActionBuy, Entry: 100, Stop: &stop})
	if a != b {
		t.Fatal("same idea, same key")
	}
	c := DedupeKey("INFY.NS", models.Candidate{Action: models.ActionBuy, Entry: 101, Stop: &stop})
	if a == c {
		t.Fatal("a different price is a different alert")
	}
}

func TestPayloadFoldsNonASCIIAndAddsTheLink(t *testing.T) {
	n := Notification{
		Title: "SELL · Infosys · 10 units", Body: "now 89.00", Priority: PriorityHigh,
		DedupeKey: "k", Symbol: "INFY.NS",
	}
	headers, body := Payload(n, "https://example.in")
	if body != "now 89.00" {
		t.Fatalf("%q", body)
	}
	if strings.ContainsAny(headers["Title"], "·") {
		t.Fatalf("a non-latin-1 header: %q", headers["Title"])
	}
	if headers["Click"] != "https://example.in/i/INFY.NS" {
		t.Fatalf("%q", headers["Click"])
	}
	if headers["Tags"] != "rotating_light" {
		t.Fatalf("%q", headers["Tags"])
	}
}

func TestDispatchSendsOnceAndRecordsOnlyOnSuccess(t *testing.T) {
	p := pool(t)
	n := Notification{Title: "t", Body: "b", Priority: PriorityDefault, DedupeKey: "once"}
	fake := &FakeNotifier{}

	sent, err := Dispatch(p, fake, n)
	if err != nil || !sent {
		t.Fatalf("%v %v", sent, err)
	}
	sent, err = Dispatch(p, fake, n)
	if err != nil || sent {
		t.Fatal("the same key must not send twice")
	}
	if fake.Count() != 1 {
		t.Fatalf("sent %d", fake.Count())
	}

	failing := FailingNotifier()
	n.DedupeKey = "fails"
	if _, err := Dispatch(p, failing, n); err == nil {
		t.Fatal("a failed send must surface")
	}
	var rows int
	if err := p.QueryRow("SELECT COUNT(*) FROM notifications WHERE dedupe_key = 'fails'").Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Fatal("a failed push must not be recorded, or it is never retried")
	}
}

type captureTransport struct {
	mu     sync.Mutex
	reqs   []*http.Request
	bodies []string
	status int
}

func (c *captureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(r.Body)
	c.mu.Lock()
	c.reqs = append(c.reqs, r)
	c.bodies = append(c.bodies, string(body))
	c.mu.Unlock()
	code := c.status
	if code == 0 {
		code = http.StatusOK
	}
	return &http.Response{
		StatusCode: code,
		Body:       io.NopCloser(strings.NewReader(`{"success":true}`)),
		Header:     http.Header{},
	}, nil
}

func TestPushgoPostsTheChannelMessage(t *testing.T) {
	cap := &captureTransport{}
	p := &Pushgo{
		client:    &http.Client{Transport: cap},
		endpoint:  "https://gateway.pushgo.dev/message",
		channel:   "chan-1",
		password:  "secret-pw",
		token:     "gw-token",
		publicURL: "https://example.in",
	}
	n := Notification{
		Title: "BUY · Infosys", Body: "10 @ 100", Priority: PriorityHigh,
		DedupeKey: "abc", Symbol: "INFY.NS",
	}
	if err := p.Send(n); err != nil {
		t.Fatal(err)
	}
	r := cap.reqs[0]
	if r.Method != http.MethodPost || r.URL.String() != "https://gateway.pushgo.dev/message" {
		t.Fatalf("%s %s", r.Method, r.URL)
	}
	if r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Authorization") != "Bearer gw-token" {
		t.Fatalf("headers %v", r.Header)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(cap.bodies[0]), &body); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"channel_id": "chan-1", "password": "secret-pw", "title": "BUY · Infosys",
		"body": "10 @ 100", "severity": "high", "url": "https://example.in/i/INFY.NS",
		"op_id": "abc",
	}
	for k, v := range want {
		if body[k] != v {
			t.Fatalf("%s = %v, want %v", k, body[k], v)
		}
	}
	if len(body) != len(want) {
		t.Fatalf("unexpected fields: %v", body)
	}
}

func TestPushgoRefusalIsAnError(t *testing.T) {
	p := &Pushgo{
		client:   &http.Client{Transport: &captureTransport{status: http.StatusNotFound}},
		endpoint: "https://gateway.pushgo.dev/message",
		channel:  "chan-1", password: "secret-pw",
	}
	err := p.Send(Notification{Title: "t"})
	if err == nil || !strings.Contains(err.Error(), "pushgo: http 404") {
		t.Fatalf("%v", err)
	}
}

type stubNotifier struct {
	name  string
	fail  bool
	count int
}

func (s *stubNotifier) Configured() bool { return true }

func (s *stubNotifier) Channel() string { return s.name }

func (s *stubNotifier) Send(n Notification) error {
	s.count++
	if s.fail {
		return fmt.Errorf("%s: down", s.name)
	}
	return nil
}

func TestMultiSendsToEveryProviderAndSurvivesOneFailure(t *testing.T) {
	a := &stubNotifier{name: "ntfy"}
	b := &stubNotifier{name: "pushgo"}
	m := NewMulti(a, b)
	if m.Channel() != "ntfy+pushgo" {
		t.Fatalf("channel %q", m.Channel())
	}
	if err := m.Send(Notification{Title: "t"}); err != nil || a.count != 1 || b.count != 1 {
		t.Fatalf("err %v counts %d %d", err, a.count, b.count)
	}
	b.fail = true
	if err := m.Send(Notification{Title: "t2"}); err != nil {
		t.Fatalf("one provider down must not fail the send: %v", err)
	}
	a.fail, b.fail = true, true
	if err := m.Send(Notification{Title: "t3"}); err == nil {
		t.Fatal("every provider down must surface")
	}
}

func TestFromSettingsOnlyIncludesEnabledProviders(t *testing.T) {
	p := pool(t)
	m, err := FromSettings(p, "https://example.in")
	if err != nil {
		t.Fatal(err)
	}
	if m.Configured() {
		t.Fatalf("a fresh database has a configured notifier: %q", m.Channel())
	}
	topic, on := "stock-predictor-abc", true
	if err := rules.SetSettings(p, rules.SettingsPatch{NtfyTopic: &topic, NtfyEnabled: &on}); err != nil {
		t.Fatal(err)
	}
	m, err = FromSettings(p, "https://example.in")
	if err != nil || m.Channel() != "ntfy" {
		t.Fatalf("%v %q", err, m.Channel())
	}
	channel, pass := "chan-1", "password-1"
	if err := rules.SetSettings(p, rules.SettingsPatch{
		PushgoChannel: &channel, PushgoPassword: &pass, PushgoEnabled: &on,
	}); err != nil {
		t.Fatal(err)
	}
	m, err = FromSettings(p, "https://example.in")
	if err != nil || m.Channel() != "ntfy+pushgo" {
		t.Fatalf("%v %q", err, m.Channel())
	}
	off := false
	if err := rules.SetSettings(p, rules.SettingsPatch{NtfyEnabled: &off}); err != nil {
		t.Fatal(err)
	}
	m, err = FromSettings(p, "https://example.in")
	if err != nil || m.Channel() != "pushgo" {
		t.Fatalf("%v %q", err, m.Channel())
	}
}
