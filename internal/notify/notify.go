// Package notify is the push channel: ntfy, priorities, and a dedupe key that survives a
// restart.
package notify

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/httpx"
	"stock-predictor/internal/ids"
	"stock-predictor/internal/models"
	"stock-predictor/internal/rules"
	"stock-predictor/internal/tstamp"
)

type Priority string

const (
	PriorityHigh    Priority = "high"
	PriorityDefault Priority = "default"
)

type Notification struct {
	Title     string   `json:"title"`
	Body      string   `json:"body"`
	Priority  Priority `json:"priority"`
	DedupeKey string   `json:"dedupe_key"`
	SignalID  *string  `json:"signal_id"`
	Symbol    string   `json:"symbol"`
}

// Copy follows the design system: one line, figures in mono, no adjectives.
// BLOCKED never produces a Notification — there is nothing to do about it.
// Name is what a person recognises ("Infosys"), symbol is for the link and the footnote — a
// push that says only INFY.NS makes you stop and translate before you know what happened.
func FromCandidate(symbol, name, currency string, c models.Candidate) *Notification {
	if c.Action != models.ActionBuy && c.Action != models.ActionSell {
		return nil
	}
	var title string
	priority := PriorityDefault
	if c.Action == models.ActionSell {
		title = fmt.Sprintf("SELL · %s · %.0f units", name, c.Qty)
		priority = PriorityHigh
	} else {
		title = fmt.Sprintf("BUY · %s · %s units at %.2f", name, fmtQty(c.Qty), c.Entry)
	}

	var body string
	if c.Action == models.ActionSell {
		// Say which exit fired: a stop-out and a target reached are opposite feelings.
		why := ""
		if c.Stop != nil && c.Entry <= *c.Stop {
			why = fmt.Sprintf("stop %.2f hit, ", *c.Stop)
		} else if c.Target != nil && c.Entry >= *c.Target {
			why = fmt.Sprintf("target %.2f reached — take it, ", *c.Target)
		}
		body = fmt.Sprintf("%snow %.2f · %s · %s", why, c.Entry, c.TimingNote, symbol)
	} else {
		// A buy is only actionable if it says where to get out on both sides.
		exits := ""
		if c.Stop != nil && c.Target != nil {
			exits = fmt.Sprintf("sell if ≤ %.2f · take profit ≥ %.2f · ", *c.Stop, *c.Target)
		}
		body = fmt.Sprintf("cost %.2f %s · %s%s · %s", c.Qty*c.Entry, currency, exits, c.TimingNote, symbol)
	}

	return &Notification{
		Title:     title,
		Body:      body,
		Priority:  priority,
		DedupeKey: DedupeKey(symbol, c),
		Symbol:    symbol,
	}
}

func fmtQty(q float64) string {
	if diff := q - round(q); diff < 1e-9 && diff > -1e-9 {
		return fmt.Sprintf("%.0f", q)
	}
	return fmt.Sprintf("%.3f", q)
}

func round(v float64) float64 {
	if v < 0 {
		return float64(int64(v - 0.5))
	}
	return float64(int64(v + 0.5))
}

func DedupeKey(symbol string, c models.Candidate) string {
	h := sha256.New()
	io.WriteString(h, symbol)
	io.WriteString(h, string(c.Action))
	fmt.Fprintf(h, "%.2f", c.Entry)
	if c.Stop != nil {
		fmt.Fprintf(h, "%.2f", *c.Stop)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

type Notifier interface {
	Send(n Notification) error

	Configured() bool

	Channel() string
}

type Ntfy struct {
	client    *http.Client
	url       string
	token     string
	publicURL string
	enabled   bool
}

func NewNtfy(baseURL, topic, token, publicURL string, rt *rules.Runtime) (*Ntfy, error) {
	client, err := httpx.Client(rt, 15)
	if err != nil {
		return nil, err
	}
	return &Ntfy{
		client:    client,
		url:       strings.TrimRight(baseURL, "/") + "/" + strings.TrimLeft(topic, "/"),
		token:     token,
		publicURL: strings.TrimRight(publicURL, "/"),
		enabled:   strings.TrimSpace(topic) != "",
	}, nil
}

type Pushgo struct {
	client    *http.Client
	endpoint  string
	channel   string
	password  string
	token     string
	publicURL string
}

func NewPushgo(baseURL, channel, password, token, publicURL string, rt *rules.Runtime) (*Pushgo, error) {
	client, err := httpx.Client(rt, 15)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = "https://gateway.pushgo.dev"
	}
	return &Pushgo{
		client:    client,
		endpoint:  base + "/message",
		channel:   strings.TrimSpace(channel),
		password:  strings.TrimSpace(password),
		token:     strings.TrimSpace(token),
		publicURL: strings.TrimRight(publicURL, "/"),
	}, nil
}

func FromSettings(pool *sql.DB, publicURL string) (*Multi, error) {
	cfg, err := rules.NotificationConfigFor(pool)
	if err != nil {
		return nil, err
	}
	rt, err := rules.LoadRuntime(pool)
	if err != nil {
		return nil, err
	}
	providers := []Notifier{}
	if cfg.NtfyEnabled && cfg.NtfyTopic != "" {
		n, err := NewNtfy(cfg.NtfyURL, cfg.NtfyTopic, cfg.NtfyToken, publicURL, &rt)
		if err != nil {
			return nil, err
		}
		providers = append(providers, n)
	}
	if cfg.PushgoEnabled && cfg.PushgoChannel != "" && cfg.PushgoPassword != "" {
		p, err := NewPushgo(cfg.PushgoURL, cfg.PushgoChannel, cfg.PushgoPassword, cfg.PushgoToken, publicURL, &rt)
		if err != nil {
			return nil, err
		}
		providers = append(providers, p)
	}
	return NewMulti(providers...), nil
}

type Multi struct {
	providers []Notifier
}

func NewMulti(providers ...Notifier) *Multi {
	kept := make([]Notifier, 0, len(providers))
	for _, p := range providers {
		if p != nil && p.Configured() {
			kept = append(kept, p)
		}
	}
	return &Multi{providers: kept}
}

func (m *Multi) Configured() bool { return len(m.providers) > 0 }

func (m *Multi) Channel() string {
	names := make([]string, 0, len(m.providers))
	for _, p := range m.providers {
		names = append(names, p.Channel())
	}
	return strings.Join(names, "+")
}

func (m *Multi) Send(n Notification) error {
	delivered := 0
	var failures []error
	for _, p := range m.providers {
		if err := p.Send(n); err != nil {
			failures = append(failures, err)
			continue
		}
		delivered++
	}
	if delivered == 0 && len(failures) > 0 {
		return errors.Join(failures...)
	}
	for _, err := range failures {
		slog.Warn("push provider failed", "error", err)
	}
	return nil
}

// ntfy headers are latin-1; the copy uses non-ASCII separators, so fold them down rather than
// letting the request be rejected.
func encodeHeader(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 128 {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

// The headers and body ntfy expects, built separately so they can be asserted without a
// network round trip. Kept in one place: a header typo used to mean a silently missing alert.
func Payload(n Notification, publicURL string) (map[string]string, string) {
	tags := "chart_with_upwards_trend"
	if n.Priority == PriorityHigh {
		tags = "rotating_light"
	}
	headers := map[string]string{
		"Title":    encodeHeader(n.Title),
		"Priority": string(n.Priority),
		"Tags":     tags,
	}
	if publicURL != "" && n.Symbol != "" {
		headers["Click"] = publicURL + "/i/" + n.Symbol
	}
	return headers, n.Body
}

func (n *Ntfy) Configured() bool { return n.enabled }

func (n *Ntfy) Channel() string { return "ntfy" }

func (n *Ntfy) Send(notification Notification) error {
	headers, body := Payload(notification, n.publicURL)
	// A protected topic rejects anonymous posts; open topics ignore the header.
	if n.token != "" {
		headers["Authorization"] = "Bearer " + n.token
	}
	return post(n.client, n.url, "ntfy", headers, []byte(body))
}

func pushgoMessage(n Notification, publicURL, channel, password string) map[string]any {
	severity := "normal"
	if n.Priority == PriorityHigh {
		severity = "high"
	}
	body := map[string]any{
		"channel_id": channel,
		"password":   password,
		"title":      n.Title,
		"body":       n.Body,
		"severity":   severity,
	}
	if publicURL != "" && n.Symbol != "" {
		body["url"] = publicURL + "/i/" + n.Symbol
	}
	if n.DedupeKey != "" {
		body["op_id"] = n.DedupeKey
	}
	return body
}

func (p *Pushgo) Configured() bool { return p.channel != "" && p.password != "" }

func (p *Pushgo) Channel() string { return "pushgo" }

func (p *Pushgo) Send(notification Notification) error {
	payload, err := json.Marshal(pushgoMessage(notification, p.publicURL, p.channel, p.password))
	if err != nil {
		return err
	}
	headers := map[string]string{"Content-Type": "application/json"}
	if p.token != "" {
		headers["Authorization"] = "Bearer " + p.token
	}
	return post(p.client, p.endpoint, "pushgo", headers, payload)
}

func post(client *http.Client, target, label string, headers map[string]string, body []byte) error {
	req, err := http.NewRequest(http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%s: request: %w", label, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("%s: http %d %s", label, resp.StatusCode, strings.TrimSpace(string(detail)))
	}
	return nil
}

type FakeNotifier struct {
	mu   sync.Mutex
	Sent []Notification
	Fail bool
}

func FailingNotifier() *FakeNotifier { return &FakeNotifier{Fail: true} }

func (f *FakeNotifier) Count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.Sent)
}

func (f *FakeNotifier) Configured() bool { return true }

func (f *FakeNotifier) Channel() string { return "fake" }

func (f *FakeNotifier) Send(n Notification) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Fail {
		return fmt.Errorf("ntfy: simulated outage")
	}
	f.Sent = append(f.Sent, n)
	return nil
}

// The row is written only after a successful send, so a failed push is retried on the next
// tick instead of being silently swallowed.
func Dispatch(pool *sql.DB, notifier Notifier, n Notification) (bool, error) {
	if notifier == nil || !notifier.Configured() {
		slog.Debug("push skipped: no channel configured", "title", n.Title)
		return false, nil
	}
	_, err := repo.For(pool).Notifications.IDByDedupeKey(n.DedupeKey)
	if err == nil {
		slog.Debug("push skipped: already sent", "dedupe_key", n.DedupeKey)
		return false, nil
	}
	if err != sql.ErrNoRows {
		return false, err
	}

	if err := notifier.Send(n); err != nil {
		slog.Warn("push failed", "title", n.Title, "error", err)
		return false, err
	}
	slog.Info("push sent", "title", n.Title, "priority", n.Priority, "symbol", n.Symbol,
		"channel", notifier.Channel())

	if err := repo.For(pool).Notifications.Insert(
		ids.New(), n.SignalID, tstamp.Now(), notifier.Channel(), n.DedupeKey); err != nil {
		return false, err
	}
	return true, nil
}
