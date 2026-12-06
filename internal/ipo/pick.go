package ipo

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"stock-predictor/internal/ids"
	"stock-predictor/internal/llm"
	"stock-predictor/internal/llm/provider"
	"stock-predictor/internal/models"
	"stock-predictor/internal/schedule"
	"stock-predictor/internal/tstamp"
	"stock-predictor/internal/watchlist"
)

const pickPrompt = "watch_pick_v1"

// PickDeps is what one review needs: the engine's deps narrowed to the parts a pick uses, so the
// pass can be driven from a test with a fixture transport.
type PickDeps struct {
	Pool      *sql.DB
	Transport llm.Transport
	Model     provider.ModelConfig
	Now       time.Time
}

// Result is the model's answer: watch it, or let it go.
type Result struct {
	Watch      bool   `json:"watch"`
	Confidence string `json:"confidence"`
	Reason     string `json:"reason"`
}

var errNoBars = errors.New("the issue has not traded yet")

// Pick asks the one question a missed allotment raises, on the listing day: with the subscription
// it had and the price it listed at, is this name worth watching?
func Pick(d *PickDeps, row Row) (Result, error) {
	block, ok := evidence(d.Pool, row)
	if !ok {
		return Result{}, errNoBars
	}
	template, err := llm.Template(pickPrompt)
	if err != nil {
		return Result{}, err
	}
	text := strings.NewReplacer(
		"{{issue}}", block,
		"{{now}}", llm.ClockLine(d.Now),
	).Replace(template)
	trigger := "schedule"
	reply, err := llm.Chat(d.Pool, &d.Model, d.Transport, llm.ChatRequest{
		ConversationID: fmt.Sprintf("ipo-pick-%d", d.Now.UnixMilli()),
		Prompt:         text,
		PromptTemplate: pickPrompt,
		PromptHash:     hashOf(pickPrompt),
		Purpose:        "IPO watch pick",
		Trigger:        &trigger,
	})
	if err != nil {
		return Result{}, err
	}
	var r Result
	if err := json.Unmarshal([]byte(jsonBlock(reply.Content)), &r); err != nil {
		return Result{}, fmt.Errorf("the pick did not parse: %w", err)
	}
	if strings.TrimSpace(r.Reason) == "" {
		r.Reason = "no reason was given"
	}
	return r, nil
}

// PickDue reviews one not-allotted issue whose listing day has produced a bar. It runs from the
// poll loop: at most one review per call, and never for a row whose outcome was never set.
func PickDue(d *PickDeps) (bool, string, error) {
	due, err := pickDueRows(d.Pool, d.Now)
	if err != nil {
		return false, "", err
	}
	if len(due) == 0 {
		return false, "", nil
	}
	row := due[0]
	result, pickErr := Pick(d, row)
	reason := result.Reason
	watch := result.Watch
	if pickErr != nil {
		if errors.Is(pickErr, errNoBars) {
			return false, "", nil
		}
		// A model that cannot answer still watches the name: a watch row is reversible, a dropped
		// candidate is not. picked_at stays null so the next poll asks again.
		watch = true
		reason = "watched by default — the review did not answer: " + pickErr.Error()
	}
	if err := settle(d.Pool, row, watch, reason, pickErr == nil, d.Now); err != nil {
		return false, "", err
	}
	verb := "let it go"
	if watch {
		verb = "watching it"
	}
	return true, fmt.Sprintf("%s: %s — %s", row.Name, verb, reason), nil
}

// settle writes the verdict and, when it says watch, the row itself, in one transaction. A failure
// leaves picked_at null so the pass retries.
func settle(pool *sql.DB, row Row, watch bool, reason string, picked bool, now time.Time) error {
	tx, err := pool.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if watch && row.Symbol != nil && strings.TrimSpace(*row.Symbol) != "" {
		symbol := yahoo(*row.Symbol)
		var instrumentID string
		err := tx.QueryRow("SELECT id FROM instruments WHERE symbol = ?", symbol).Scan(&instrumentID)
		if errors.Is(err, sql.ErrNoRows) {
			_, err = tx.Exec(
				`INSERT INTO instruments (id, symbol, class, name, currency, active)
				 VALUES (?, ?, ?, ?, 'INR', 0)`,
				ids.New(), symbol, string(models.ClassStock), row.Name)
		}
		if err != nil {
			return err
		}
		var watched string
		err = tx.QueryRow("SELECT id FROM watchlist WHERE symbol = ?", symbol).Scan(&watched)
		switch {
		case err == nil:
			// Already watched: the newest read only refreshes the reason.
		case errors.Is(err, sql.ErrNoRows):
			if _, err := tx.Exec(
				`INSERT INTO watchlist (id, symbol, name, class, added_by, added_at, lease_until, state)
				 VALUES (?, ?, ?, ?, 'model', ?, ?, 'watching')`,
				ids.New(), symbol, row.Name, string(models.ClassStock), tstamp.From(now),
				tstamp.From(now.Add(watchlist.Lease))); err != nil {
				return err
			}
		default:
			return err
		}
	}
	var pickedAt any
	if picked {
		pickedAt = tstamp.From(now)
	}
	if _, err := tx.Exec(
		`UPDATE ipos SET outcome_reason = ?, picked_at = ?, updated_at = ? WHERE id = ?`,
		reason, pickedAt, tstamp.From(now), row.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// pickDueRows finds what is ready: an outcome that says not allotted, a listing day that has
// arrived, no review yet, and at least one bar since it listed.
func pickDueRows(pool *sql.DB, now time.Time) ([]Row, error) {
	rows, err := List(pool)
	if err != nil {
		return nil, err
	}
	today := schedule.ISTDay(now)
	out := []Row{}
	for _, r := range rows {
		if r.Status != StatusNotAllotted || r.PickedAt != nil {
			continue
		}
		if r.ListsAt > today || r.Symbol == nil || strings.TrimSpace(*r.Symbol) == "" {
			continue
		}
		if _, err := listingBars(pool, *r.Symbol, r.ListsAt); err != nil {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

// evidence is the block the prompt sees: the issue, the subscription, and what the market did with
// it once it listed.
func evidence(pool *sql.DB, row Row) (string, bool) {
	var b strings.Builder
	fmt.Fprintf(&b, "Issue:      %s", row.Name)
	if row.Symbol != nil && *row.Symbol != "" {
		fmt.Fprintf(&b, " (%s)", *row.Symbol)
	}
	b.WriteString("\n")
	if row.PriceLow != nil && row.PriceHigh != nil {
		fmt.Fprintf(&b, "Band:       ₹%.2f – ₹%.2f\n", *row.PriceLow, *row.PriceHigh)
	}
	if row.AppliedPrice != nil {
		fmt.Fprintf(&b, "Applied:    %.0f at ₹%.2f\n", row.AppliedQty, *row.AppliedPrice)
	}
	if row.Subscription != nil {
		fmt.Fprintf(&b, "Subscribed: %.1f× (NSE and BSE)\n", *row.Subscription)
	} else {
		b.WriteString("Subscribed: not known\n")
	}
	fmt.Fprintf(&b, "Listed:     %s\n", humanDay(row.ListsAt))

	price, err := listingPrice(pool, row)
	if err != nil || price.first <= 0 {
		return b.String(), false
	}
	issue := 0.0
	if row.AppliedPrice != nil {
		issue = *row.AppliedPrice
	} else if row.PriceHigh != nil {
		issue = *row.PriceHigh
	}
	pop := ""
	if issue > 0 {
		pop = fmt.Sprintf(", %+.1f%% on the issue price", (price.first-issue)/issue*100)
	}
	fmt.Fprintf(&b, "First day:  ₹%.2f%s\n", price.first, pop)
	if price.sessions > 0 {
		fmt.Fprintf(&b, "Since:      ₹%.2f, %+.1f%% from the first day over %d %s\n",
			price.last, (price.last-price.first)/price.first*100, price.sessions,
			plural(price.sessions, "session", "sessions"))
	}
	return b.String(), true
}

type barInfo struct {
	first    float64
	last     float64
	sessions int
}

func listingPrice(pool *sql.DB, row Row) (barInfo, error) {
	if row.Symbol == nil {
		return barInfo{}, errNoBars
	}
	return listingBars(pool, *row.Symbol, row.ListsAt)
}

// listingBars is the first close on or after the listing day, the latest close, and how many
// sessions sit between them.
func listingBars(pool *sql.DB, symbol, listsAt string) (barInfo, error) {
	var instrumentID string
	if err := pool.QueryRow("SELECT id FROM instruments WHERE symbol = ?", yahoo(symbol)).
		Scan(&instrumentID); err != nil {
		return barInfo{}, errNoBars
	}
	var firstTS string
	var info barInfo
	if err := pool.QueryRow(
		`SELECT ts, close FROM bars
		  WHERE instrument_id = ? AND resolution = 'daily' AND ts >= ?
		  ORDER BY ts LIMIT 1`, instrumentID, listsAt).Scan(&firstTS, &info.first); err != nil {
		return barInfo{}, errNoBars
	}
	if err := pool.QueryRow(
		`SELECT close, COUNT(*) FROM bars
		  WHERE instrument_id = ? AND resolution = 'daily' AND ts > ?
		  ORDER BY ts DESC LIMIT 1`, instrumentID, firstTS).Scan(&info.last, &info.sessions); err != nil {
		info.last = info.first
		info.sessions = 0
	}
	return info, nil
}

func humanDay(iso string) string {
	parsed, err := time.Parse("2006-01-02", iso)
	if err != nil {
		return iso
	}
	return parsed.Format("02 Jan 2006")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func hashOf(name string) string {
	h, _ := llm.TemplateHash(name)
	return h
}

func jsonBlock(s string) string {
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start < 0 || end <= start {
		return s
	}
	return s[start : end+1]
}
