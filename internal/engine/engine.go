// Package engine is one tick of the app: gather, gate, decide, record, push.
package engine

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"

	"stock-predictor/internal/benchmark"
	"stock-predictor/internal/httpx"
	"stock-predictor/internal/ids"
	"stock-predictor/internal/ipo"
	"stock-predictor/internal/llm"
	"stock-predictor/internal/market"
	"stock-predictor/internal/models"
	"stock-predictor/internal/news"
	"stock-predictor/internal/notify"
	"stock-predictor/internal/rules"
	"stock-predictor/internal/runs"
	"stock-predictor/internal/schedule"
	"stock-predictor/internal/store"
	"stock-predictor/internal/tape"
	"stock-predictor/internal/tstamp"
	"stock-predictor/internal/validate"
	"stock-predictor/internal/watchlist"
	"stock-predictor/internal/wire"
)

type EngineDeps struct {
	Pool      *sql.DB
	Runtime   rules.Runtime
	Market    market.MarketSource
	Transport llm.Transport
	Notifier  notify.Notifier
	Rules     rules.RuleConfig
	Force     bool

	CandidateBlock func(pool *sql.DB, m market.MarketSource, t llm.Transport, now time.Time) (string, map[string]llm.Quote)
	SweepGlances   func(pool *sql.DB) (int64, error)
	DailyList      func(pool *sql.DB, m market.MarketSource, now time.Time) ([]benchmark.Pick, error)
	NewsSearch     func(client *http.Client, name string, limit int) ([]models.Headline, error)
	Fundamentals   func(deps *EngineDeps, symbol string, year int) string
}

type PollReport struct {
	Notes         []string
	Candidates    int
	LLMCalls      int64
	Signals       int
	Notifications int
	Blocked       int
	Polled        int
	Asked         int
	NotAsked      []string
	Fresh         string
	Plans         int
	Errors        []string
}

type resolved struct {
	action     models.Action
	entry      float64
	stop       *float64
	target     *float64
	validUntil *string
	qty        float64
	reasons    []string
	rationale  *string
	confidence *string
}

func PollOnce(deps *EngineDeps, now time.Time) (PollReport, error) {
	report := PollReport{}
	if err := putSetting(deps.Pool, "poll_last", tstamp.From(now), now); err != nil {
		slog.Warn("could not stamp the poll", "error", err)
	}
	instruments, err := loadInstruments(deps.Pool)
	if err != nil {
		return report, err
	}
	slog.Info("poll starting", "instruments", len(instruments), "force", deps.Force,
		"daily_cap", deps.Runtime.DailyCap)

	for i := range instruments {
		if err := pollInstrument(deps, instruments[i], now, &report); err != nil {
			slog.Warn("instrument poll failed", "symbol", instruments[i].Symbol, "error", err)
			report.Errors = append(report.Errors, fmt.Sprintf("%s: %v", instruments[i].Symbol, err))
		}
	}

	fresh := report.Fresh
	report.Fresh = ""
	if fresh != "" {
		ok, _, err := planBookWith(deps, now, llm.ScopeStock, nil, fresh, true)
		switch {
		case err != nil:
			report.Errors = append(report.Errors, fmt.Sprintf("band plan: %v", err))
		case ok:
			report.Plans++
		}
	}

	// The stock plan is a daily question, not a side effect of a per-stock call: the marker
	// decides whether it has been asked today, whatever this tick did.
	if ok, _, err := planBook(deps, now, llm.ScopeStock, nil); err != nil {
		report.Errors = append(report.Errors, fmt.Sprintf("plan: %v", err))
	} else if ok {
		report.Plans++
	}
	report.LLMCalls, _ = llm.DailyChatCalls(deps.Pool)
	return report, nil
}

// The headlines the model reads: the last week, newest first. So today's search is preferred
// simply by being newest, and a holiday week falls back to whatever that week did carry.
func storedHeadlines(pool *sql.DB, instrumentID string, now time.Time) ([]models.Headline, error) {
	since := tstamp.From(now.AddDate(0, 0, -7))
	rows, err := pool.Query(
		`SELECT title, publisher, published_at, url FROM news
         WHERE instrument_id = ? AND published_at >= ?
         ORDER BY published_at DESC LIMIT 8`, instrumentID, since,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Headline{}
	for rows.Next() {
		var title, publishedAt, url string
		var publisher sql.NullString
		if err := rows.Scan(&title, &publisher, &publishedAt, &url); err != nil {
			return nil, err
		}
		out = append(out, models.Headline{
			ID: int64(len(out)) + 1, Title: title, Publisher: publisher.String,
			PublishedAt: publishedAt, URL: url,
		})
	}
	return out, rows.Err()
}

// The morning news pass: one web search per active instrument, once an IST day, stored as
// headlines.
func RefreshNews(deps *EngineDeps, now time.Time) (int, error) {
	if deps.NewsSearch == nil {
		return 0, nil
	}
	day := schedule.ISTDay(now)
	last, err := getSetting(deps.Pool, "news_search_last")
	if err != nil {
		return 0, err
	}
	if last != nil && *last == day {
		return 0, nil
	}
	client, err := httpx.ClientWith(&deps.Runtime, 20, "Mozilla/5.0 stock-predictor")
	if err != nil {
		return 0, err
	}
	instruments, err := loadInstruments(deps.Pool)
	if err != nil {
		return 0, err
	}
	targets, err := newsTargets(deps.Pool)
	if err != nil {
		return 0, err
	}
	stored := 0
	for _, instrument := range instruments {
		rows, err := deps.NewsSearch(client, instrument.Name, 2)
		if err != nil {
			continue
		}
		kept := []models.Headline{}
		for _, h := range rows {
			if hasIdeographic(h.Title) {
				continue
			}
			if namesInstrument(news.Match(h.Title, targets), instrument.ID) {
				kept = append(kept, h)
			}
		}
		for i := range kept {
			kept[i].ID = int64(i) + 1
		}
		stored += len(kept)
		if err := store.Headlines(deps.Pool, instrument.ID, kept); err != nil {
			return stored, err
		}
	}
	if err := putSetting(deps.Pool, "news_search_last", day, now); err != nil {
		return stored, err
	}
	return stored, nil
}

// The whole tracked set, so one shared word cannot link a story to the wrong company.
func newsTargets(pool *sql.DB) ([]news.Target, error) {
	rows, err := pool.Query(`SELECT id, symbol, name FROM instruments`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []news.Target{}
	for rows.Next() {
		var t news.Target
		if err := rows.Scan(&t.InstrumentID, &t.Symbol, &t.Name); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func namesInstrument(ids []string, want string) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}

// True once per IST day per reason: the same band edge must not buy ninety-six calls.
func bandTriggerFires(pool *sql.DB, instrument models.Instrument, reason string, now time.Time) (bool, error) {
	marker := schedule.ISTDay(now) + "-" + reason
	key := fmt.Sprintf("stock_band_trigger_%s", instrument.ID)
	v, err := getSetting(pool, key)
	if err != nil {
		return false, err
	}
	if v != nil && *v == marker {
		return false, nil
	}
	if err := putSetting(pool, key, marker, now); err != nil {
		return false, err
	}
	return true, nil
}

// One book call: the model sees every holding, the cash and today's list, and may answer with
// up to three moves that stand or fall together. Returns true only when a plan was stored.
// The one line a run says when no model call was made at all. Said at info: a day that produces
// no plan must say why in the log, or "nothing happened" is indistinguishable from a bug.
func skip(why string) (bool, string, error) {
	slog.Info("plan skipped", "reason", why)
	return false, why, nil
}

func planBook(deps *EngineDeps, now time.Time, scope llm.Scope, run *string) (bool, string, error) {
	return planBookWith(deps, now, scope, run, "", false)
}

// extra is fresh context for this one call — news pulled because a holding left its band.
//
// The second return is why nothing was planned: a run that skipped must say so, or the audit page
// looks like a model that looked and passed.
func planBookWith(deps *EngineDeps, now time.Time, scope llm.Scope, run *string, extra string, force bool) (bool, string, error) {
	manual := run != nil
	sched, err := rules.PlanScheduleOf(deps.Pool)
	if err != nil {
		slog.Warn("plan times unreadable, using the defaults", "error", err)
	}
	when := sched.Stock
	switch {
	case scope.IsFund():
		when = sched.Fund
	case scope.IsTrade():
		when = sched.Trade
	}
	marker := "stock_plan_last"
	switch scope {
	case llm.ScopeFund:
		marker = "mf_plan_last"
	case llm.ScopeTrade:
		marker = "trade_plan_last_slot"
	}
	var slot string
	if when.Daily() {
		// A day purse asks at the open, and only once every Days days — the marker remembers the
		// day it last asked, so a restart does not ask twice.
		if schedule.ISTSeconds(now) < 9*3600+5*60 && !manual {
			return skip("skipped: the daily slot has not opened yet")
		}
		today := schedule.ISTDay(now)
		slot = today
		if !manual && !force {
			last, err := getSetting(deps.Pool, marker)
			if err != nil {
				return false, "", err
			}
			lastDay := ""
			if last != nil {
				lastDay = *last
			}
			if !rules.PlanDueToday(lastDay, today, when.Days) {
				return skip(fmt.Sprintf("skipped: the %d-day interval has not passed", when.Days))
			}
		}
	} else {
		s, ok := schedule.SlotAt(now, when.Attempts())
		if !ok {
			if !manual {
				return skip("skipped: no attempt is due")
			}
			s = schedule.ISTDay(now)
		}
		slot = s
	}
	if !manual && !force {
		last, err := getSetting(deps.Pool, marker)
		if err != nil {
			return false, "", err
		}
		if last != nil && *last == slot {
			slog.Debug("plan skipped: already asked this slot", "scope", scope, "slot", slot)
			return skip("skipped: this slot was already asked")
		}
	}
	funds, err := fundSymbols(deps.Pool)
	if err != nil {
		return false, "", err
	}
	mode := models.ModeLong
	if scope.IsTrade() {
		mode = models.ModeTrade
	}
	refreshBook(deps, mode)
	allHoldings, err := loadHoldings(deps.Pool, mode)
	if err != nil {
		return false, "", err
	}
	book := []llm.HoldingLine{}
	for _, h := range allHoldings {
		if scope.IsTrade() || containsStr(funds, h.Symbol) == scope.IsFund() {
			book = append(book, h)
		}
	}
	// A stock plan may open the very first position; a fund plan needs the fund book to weigh.
	if len(book) == 0 && scope.IsFund() {
		slog.Debug("plan skipped: fund book is empty", "scope", scope)
		return skip("skipped: the fund book is empty")
	}
	settings, err := rules.GetSettings(deps.Pool)
	if err != nil {
		return false, "", err
	}
	var available float64
	switch {
	case scope.IsFund():
		available, err = rules.AvailableMF(deps.Pool)
	case scope.IsTrade():
		available, err = rules.AvailableIn(deps.Pool, models.ModeTrade)
	default:
		available, err = rules.AvailableIn(deps.Pool, models.ModeLong)
	}
	if err != nil {
		return false, "", err
	}
	pause, err := rules.PauseFor(deps.Pool, now)
	if err != nil {
		return false, "", err
	}
	purse := rules.PurseStock
	switch {
	case scope.IsFund():
		purse = rules.PurseFund
	case scope.IsTrade():
		purse = rules.PurseTrade
	}
	paused := pause.Pauses(purse)
	if paused {
		if len(book) == 0 {
			slog.Info("plan skipped: paused and nothing held to fund a buy", "scope", scope)
			return skip("skipped: self-funded only and the book is empty")
		}
		// The plan may still propose a sell, and a buy only out of what its own sells free.
		available = 0
	}
	calls, err := llm.DailyChatCalls(deps.Pool)
	if err != nil {
		return false, "", err
	}
	if calls >= int64(deps.Runtime.DailyCap) {
		slog.Info("daily call cap reached — plan not attempted", "scope", scope, "calls", calls,
			"cap", deps.Runtime.DailyCap)
		return skip("skipped: the daily call cap was reached")
	}

	var candidates, fundamentals string
	quotes := map[string]llm.Quote{}
	switch {
	case scope.IsTrade():
		if deps.CandidateBlock != nil {
			candidates, quotes = deps.CandidateBlock(deps.Pool, deps.Market, deps.Transport, now)
		}
	case scope.IsFund():
		candidates, err = candidatesForPlan(deps.Pool, settings.Currency, scope)
		if err != nil {
			return false, "", err
		}
	default:
		if deps.DailyList != nil {
			picks, derr := deps.DailyList(deps.Pool, deps.Market, now)
			if derr != nil {
				slog.Warn("nifty 100 list unavailable", "error", derr)
				candidates = fmt.Sprintf("the benchmark list could not be built today (%v)\n", derr)
			} else {
				if watched, werr := watchPicks(deps.Pool); werr != nil {
					slog.Debug("watchlist unavailable", "error", werr)
				} else {
					picks = append(picks, watched...)
				}
				candidates, quotes = offerBlock(deps, picks, now, settings.Currency)
				fundamentals = planFundamentals(deps, quotedSymbols(picks, quotes), book, now)
			}
		} else {
			candidates = "no candidate cleared a positive five-session return today\n"
		}
	}
	if !scope.IsFund() {
		addHeldQuotes(deps.Pool, book, quotes, now)
	}
	if scope.IsTrade() && len(book) == 0 && trimSpace(candidates) == "" {
		return skip("skipped: nothing held and nothing offered") // no call worth paying for
	}
	if trimSpace(extra) != "" {
		candidates = candidates + "\n" + extra + "\n"
	}
	var limits string
	switch {
	case scope.IsFund():
		if paused {
			limits = "the whole plan may spend at most what its own sells free; there is no new money this month, and no per-trade ceiling for funds"
		} else {
			limits = fmt.Sprintf(
				"the whole plan may spend at most %.2f %s, which is everything the fund purse holds; there is no per-trade ceiling for funds",
				available, settings.Currency)
		}
	case scope.IsTrade():
		gross := rules.GrossForNet(settings.LimitsTrade.MinProfitPct, deps.Runtime)
		limits = fmt.Sprintf(
			"spend at most %.2f %s across the plan; no single buy above %.2f; a take-profit of at least %.2f%% gross, which leaves the %.0f%% minimum after a %.0f%% short-term tax, and at most %.0f%% — every move carries an expiry",
			settings.LimitsTrade.MaxTradeAmount, settings.Currency,
			settings.LimitsTrade.MaxTradeAmount,
			gross, settings.LimitsTrade.MinProfitPct, deps.Runtime.STCGTaxPct,
			settings.LimitsTrade.MaxProfitPct)
	default:
		limits = fmt.Sprintf(
			"spend at most %.2f %s across the plan; no single buy above %.2f; a take-profit between %.0f%% and %.0f%%; capital-gains tax: %.0f%% within %d months, %.1f%% beyond it on the year's long-term gains above ₹%.0f",
			settings.LimitsLong.MaxTradeAmount, settings.Currency,
			settings.LimitsLong.MaxTradeAmount,
			settings.LimitsLong.MinProfitPct, settings.LimitsLong.MaxProfitPct,
			deps.Runtime.STCGTaxPct, deps.Runtime.LTCGAfterMonths,
			deps.Runtime.LTCGTaxPct, deps.Runtime.LTCGExempt)
	}
	rendered, err := llm.RenderPlan(scope, now, llm.BookBlock(book, settings.Currency),
		capLine(available, paused, settings.Currency), limits, candidates, fundamentals,
		wireBlock(deps.Pool, now), available, settings.Currency)
	if err != nil {
		return false, "", err
	}
	model, err := rules.ModelConfigFor(deps.Pool)
	if err != nil {
		return false, "", err
	}
	if strings.TrimSpace(model.APIKey) == "" {
		slog.Info("plan skipped: no model key configured", "scope", scope)
		return skip("skipped: no model key is configured")
	}
	runID := run
	if runID == nil {
		prompt := runs.PlanStock
		switch scope {
		case llm.ScopeFund:
			prompt = runs.PlanFund
		case llm.ScopeTrade:
			prompt = runs.PlanTrade
		}
		id, err := runs.Start(deps.Pool, prompt, runs.TriggerSchedule, nil)
		if err != nil {
			return false, "", err
		}
		runID = &id
	}
	conversation := fmt.Sprintf("plan-%d", now.UnixMilli())
	if err := runs.Attach(deps.Pool, *runID, conversation); err != nil {
		return false, "", err
	}
	trigger := fmt.Sprintf("%s plan: %d holdings, %.2f %s free — looked for moves that fit together",
		scope.PurseName(), len(book), available, settings.Currency)
	slog.Info("plan call", "scope", scope, "holdings", len(book), "available", available,
		"conversation", conversation, "run", *runID)
	reply, err := llm.Chat(deps.Pool, &model, deps.Transport, llm.ChatRequest{
		ConversationID: conversation,
		Round:          1,
		Prompt:         rendered.Text,
		PromptTemplate: rendered.Template,
		PromptHash:     rendered.Hash,
		Trigger:        &trigger,
		Purpose:        "plan " + scope.PurseName() + "s",
	})
	if err != nil {
		// A failed call looked at a list too; the glances go back before the error does.
		if scope.IsTrade() && deps.SweepGlances != nil {
			_, _ = deps.SweepGlances(deps.Pool)
		}
		// A failed call must close its run, or the page shows a spinner that will not stop.
		if !manual {
			_ = runs.Fail(deps.Pool, *runID, err.Error())
		}
		return false, "", err
	}

	if !manual && !force {
		if err := putSetting(deps.Pool, marker, slot, now); err != nil {
			return false, "", err
		}
	}

	answer, err := llm.ParsePlan(reply.Content)
	if err != nil {
		slog.Warn("plan reply unreadable", "error", err)
		if !manual {
			_ = runs.Fail(deps.Pool, *runID, fmt.Sprintf("the reply did not parse: %v", err))
		}
		return skip("the reply did not parse")
	}
	if answer.NeedMore != nil {
		calls, cerr := llm.DailyChatCalls(deps.Pool)
		if cerr == nil && calls >= int64(deps.Runtime.DailyCap) {
			answer = llm.Answer{Pass: true, Why: "asked for more after the daily call cap"}
		} else {
			asked := planHistory(deps, *answer.NeedMore, scope, now, quotes)
			rendered, rerr := llm.RenderPlan(scope, now, llm.BookBlock(book, settings.Currency),
				capLine(available, paused, settings.Currency), limits, candidates+"\n"+asked, fundamentals,
				wireBlock(deps.Pool, now), available, settings.Currency)
			if rerr != nil {
				return false, "", rerr
			}
			slog.Info("plan asked for history", "scope", scope, "names", answer.NeedMore.Symbols)
			second := "the plan asked for a closer look"
			reply, err = llm.Chat(deps.Pool, &model, deps.Transport, llm.ChatRequest{
				ConversationID: conversation,
				Round:          2,
				Prompt:         rendered.Text,
				PromptTemplate: rendered.Template,
				PromptHash:     rendered.Hash,
				Trigger:        &second,
				Purpose:        "plan " + scope.PurseName() + "s, second look",
			})
			if err != nil {
				return false, "", err
			}
			answer, err = llm.ParsePlan(reply.Content)
			if err != nil {
				return skip("the second reply did not parse")
			}
			if answer.NeedMore != nil {
				answer = llm.Answer{Pass: true, Why: "asked for more history twice"}
			}
		}
	}
	if answer.Plan == nil {
		slog.Info("plan passed", "scope", scope, "why", answer.Why)
		note := "nothing worth doing — the model passed"
		if strings.TrimSpace(answer.Why) != "" {
			note += ": " + answer.Why
		}
		if !manual {
			_ = runs.Finish(deps.Pool, *runID, note, &conversation)
		}
		// A trade plan may have looked at twenty tickers to make two moves; the rest are gone.
		if scope.IsTrade() && deps.SweepGlances != nil {
			_, _ = deps.SweepGlances(deps.Pool)
		}
		return false, note, nil
	}
	plan := *answer.Plan

	if !scope.IsFund() {
		for i := range plan.Moves {
			m := &plan.Moves[i]
			q, ok := quotes[m.Symbol]
			if !ok || m.Price == nil || m.Basis() != "now" {
				continue
			}
			price := marketable(q.Price, m.Action, deps.Runtime.EntrySlippagePct)
			m.Price = &price
		}
	}

	// One purse per plan: the other is reported as zero, so a mixed plan cannot balance.
	cash := llm.Cash{}
	switch scope {
	case llm.ScopeFund:
		cash.Fund = available
	case llm.ScopeTrade:
		cash.Trade = available
	default:
		cash.Stock = available
	}
	limitsFor := settings.LimitsLong
	if scope.IsTrade() {
		limitsFor = settings.LimitsTrade
		// A short-term gain is taxed before it is profit: the floor is the gross move that nets it.
		limitsFor.MinProfitPct = rules.GrossForNet(limitsFor.MinProfitPct, deps.Runtime)
	}
	if err := llm.ValidatePlan(plan, book, cash, limitsFor, settings.Currency, now, funds, scope, quotes, deps.Runtime.LimitBandATR); err != nil {
		slog.Warn("plan refused by the validator", "error", err)
		if err := recordPlanRefusal(deps.Pool, err.Error(), now, &conversation, scope); err != nil {
			return false, "", err
		}
		if !manual {
			_ = runs.Finish(deps.Pool, *runID, "refused: "+err.Error(), &conversation)
		}
		return false, "refused: " + err.Error(), nil
	}

	var planID *string
	for _, m := range plan.Moves {
		reasonJSON := mustJSON(map[string]any{
			"reasons":        []string{},
			"rationale":      m.Why,
			"plan_rationale": plan.Rationale,
			"plan":           true,
			"scope":          scope.PurseName(),
			"amount":         m.Amount,
			"entry_basis":    m.Basis(),
			"reference":      m.Reference,
			"quote":          quotes[m.Symbol].Price,
			"quote_atr":      quotes[m.Symbol].ATR,
			"quote_at":       tstamp.From(now),
		})
		validUntil := now.Add(18 * time.Hour)
		if m.ValidUntil != nil {
			if parsed, err := time.Parse(time.RFC3339, *m.ValidUntil); err == nil {
				validUntil = parsed
			}
		}
		moveMode := models.ModeLong
		if scope.IsTrade() {
			moveMode = models.ModeTrade
		}
		var id string
		err := deps.Pool.QueryRow(
			`INSERT INTO signals (id, instrument_id, action, qty, entry, stop, target, valid_until,
                reason_json, created_at, confidence, mode, kind, status, plan_id, conversation_id)
             SELECT ?, id, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'plan', 'pending', ?, ?
             FROM instruments WHERE symbol = ? RETURNING id`,
			ids.New(), string(m.Action), m.Qty, m.Price, m.Stop, m.Target, tstamp.From(validUntil),
			reasonJSON, tstamp.From(now), m.ConfidenceWord(), string(moveMode), planID, conversation,
			m.Symbol,
		).Scan(&id)
		if err == sql.ErrNoRows {
			why := fmt.Sprintf("%s is not in the book, so the plan cannot be stored", m.Symbol)
			if err := recordPlanRefusal(deps.Pool, why, now, &conversation, scope); err != nil {
				return false, "", err
			}
			if !manual {
				_ = runs.Fail(deps.Pool, *runID, why)
			}
			return false, why, nil
		}
		if err != nil {
			return false, "", err
		}
		// The first leg is its own group: every later leg points at it, and so does it.
		if planID == nil {
			if _, err := deps.Pool.Exec("UPDATE signals SET plan_id = ? WHERE id = ?", id, id); err != nil {
				return false, "", err
			}
			planID = &id
		}
	}
	if scope.IsTrade() && planID != nil {
		if err := supersedePendingPlans(deps.Pool, *planID, now); err != nil {
			return false, "", err
		}
	}
	if scope.IsTrade() && deps.SweepGlances != nil {
		if dropped, err := deps.SweepGlances(deps.Pool); err == nil && dropped > 0 {
			slog.Info("trade plan swept its glances", "dropped", dropped)
		}
	}
	notifyPlan(deps, scope, plan, planID, settings.Currency)
	noun := "moves"
	if len(plan.Moves) == 1 {
		noun = "move"
	}
	slog.Info("plan stored", "scope", scope, "moves", len(plan.Moves), "plan_id", *planID,
		"conversation", conversation)
	if !manual {
		_ = runs.Finish(deps.Pool, *runID, fmt.Sprintf("%d %s stored", len(plan.Moves), noun), &conversation)
	}
	return true, "", nil
}

// One live plan per purse: the newest trade plan retires the one it replaces, or the queue counts
// the same cash twice and an older plan can be approved after a newer one already moved the book.
func supersedePendingPlans(pool *sql.DB, keep string, now time.Time) error {
	_, err := pool.Exec(
		`UPDATE signals SET status = 'rejected', status_at = ?, status_reason = ?
          WHERE status = 'pending' AND kind = 'plan' AND mode = ?
            AND (plan_id IS NULL OR plan_id <> ?)`,
		tstamp.From(now), "superseded by a newer plan", string(models.ModeTrade), keep)
	return err
}

// A refused plan is a decision too: it is recorded with the reason, so the ledger can say why
// nothing happened, the way a blocked single proposal already does.
func recordPlanRefusal(pool *sql.DB, why string, now time.Time, conversationID *string, scope llm.Scope) error {
	reason := mustJSON(map[string]any{"blocked": "plan_refused", "reasons": []string{why}})
	mode := models.ModeLong
	if scope.IsTrade() {
		mode = models.ModeTrade
	}
	fund := 0
	if scope.IsFund() {
		fund = 1
	}
	_, err := pool.Exec(
		`INSERT INTO signals (id, instrument_id, action, qty, entry, valid_until, reason_json,
            created_at, mode, kind, status, conversation_id)
         SELECT ?, id, 'BLOCKED', 0, 0, ?, ?, ?, ?, 'plan', 'pending', ?
         FROM instruments WHERE (class = 'mutual_fund') = ? AND active = 1
         ORDER BY id LIMIT 1`,
		ids.New(), tstamp.From(now.Add(18*time.Hour)), reason, tstamp.From(now), string(mode),
		conversationID, fund,
	)
	return err
}

// The stock plan on its own, for a manual run: the same call the poll makes, asked now.
func PlanStock(deps *EngineDeps, now time.Time, run *string) (bool, string, error) {
	return planBook(deps, now, llm.ScopeStock, run)
}

// One instrument, asked on its own — the precise version of a poll.
func DecideOne(deps *EngineDeps, symbol string, now time.Time) (*string, error) {
	instruments, err := loadInstruments(deps.Pool)
	if err != nil {
		return nil, err
	}
	for i := range instruments {
		if instruments[i].Symbol == symbol {
			return Advise(deps, instruments[i], now)
		}
	}
	return nil, fmt.Errorf("%s is not an active instrument", symbol)
}

// The trade book's clock. An idea that has passed its own expiry is closed by the app, not by
// the model's opinion of it.
//
// One SELL per open position, and none while one is already waiting to be approved.
func ExpireTradePositions(pool *sql.DB, now time.Time) ([]string, error) {
	rows, err := pool.Query(
		`SELECT p.instrument_id, i.symbol, i.name, p.qty,
                (SELECT b.close FROM bars b WHERE b.instrument_id = p.instrument_id
                 ORDER BY b.ts DESC LIMIT 1) AS close
           FROM positions p
           JOIN instruments i ON i.id = p.instrument_id
          WHERE p.mode = 'trade' AND p.state = 'open'
            AND EXISTS (
                SELECT 1 FROM signals s
                 WHERE s.instrument_id = p.instrument_id
                   AND s.mode = 'trade' AND s.action = 'BUY'
                   AND s.status = 'approved'
                   AND s.valid_until IS NOT NULL
                   AND s.valid_until <= ?)
            AND NOT EXISTS (
                SELECT 1 FROM signals s2
                 WHERE s2.instrument_id = p.instrument_id
                   AND s2.mode = 'trade' AND s2.action = 'SELL'
                   AND s2.status = 'pending')`, tstamp.From(now),
	)
	if err != nil {
		return nil, err
	}
	type expired struct {
		instrumentID string
		symbol       string
		name         string
		qty          float64
		close        *float64
	}
	items := []expired{}
	for rows.Next() {
		var e expired
		var close sql.NullFloat64
		if err := rows.Scan(&e.instrumentID, &e.symbol, &e.name, &e.qty, &close); err != nil {
			rows.Close()
			return nil, err
		}
		if close.Valid {
			e.close = &close.Float64
		}
		items = append(items, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := []string{}
	for _, e := range items {
		reason := mustJSON(map[string]any{
			"reasons": []string{"the idea's own expiry has passed — neither target nor stop was touched"},
			"expired": true,
		})
		entry := 0.0
		if e.close != nil {
			entry = *e.close
		}
		if _, err := pool.Exec(
			`INSERT INTO signals (id, instrument_id, action, qty, entry, valid_until, reason_json,
                created_at, mode, kind, status)
             VALUES (?, ?, 'SELL', ?, ?, ?, ?, ?, 'trade', 'expiry', 'pending')`,
			ids.New(), e.instrumentID, e.qty, entry, tstamp.From(now.Add(18*time.Hour)), reason, tstamp.From(now),
		); err != nil {
			return out, err
		}
		out = append(out, fmt.Sprintf("%s · %.0f units — %s expired", e.symbol, e.qty, e.name))
	}
	return out, nil
}

func PlanTrade(deps *EngineDeps, now time.Time, run *string) (bool, string, error) {
	planned, note, err := planBook(deps, now, llm.ScopeTrade, run)
	if err != nil {
		return false, "", err
	}
	lines, err := ExpireTradePositions(deps.Pool, now)
	if err != nil {
		slog.Warn("expiry sweep failed", "error", err)
		return planned, note, nil
	}
	for _, line := range lines {
		symbol := firstToken(line)
		n := notify.Notification{
			Title:     "SELL · " + symbol,
			Body:      line,
			Priority:  notify.PriorityHigh,
			DedupeKey: fmt.Sprintf("expiry-%s-%d", line, now.Unix()/900),
			Symbol:    symbol,
		}
		if _, err := notify.Dispatch(deps.Pool, deps.Notifier, n); err != nil {
			slog.Warn("expiry push failed", "error", err)
		}
		slog.Info("trade idea expired", "line", line)
	}
	return planned, note, nil
}

// The fund plan, run once a day after the arithmetic scan has ranked today's funds.
func PlanFunds(deps *EngineDeps, now time.Time, run *string) (bool, string, error) {
	return planBook(deps, now, llm.ScopeFund, run)
}

// A stored plan is the one decision that arrives without a per-stock call, so without this it
// would reach the queue silently. One push per plan: the legs are one decision, not three.
func notifyPlan(deps *EngineDeps, scope llm.Scope, plan llm.Plan, planID *string, currency string) {
	if deps.Notifier == nil || planID == nil || len(plan.Moves) == 0 {
		return
	}
	lines := make([]string, 0, len(plan.Moves))
	high := false
	symbol := ""
	for _, m := range plan.Moves {
		name := m.Symbol
		if got, err := instrumentName(deps.Pool, m.Symbol); err == nil && got != "" {
			name = got
		}
		qty, price := 0.0, 0.0
		if m.Qty != nil {
			qty = *m.Qty
		}
		if m.Price != nil {
			price = *m.Price
		}
		units := m.Amount != nil && *m.Amount > 0
		switch {
		case m.Action == models.ActionSell && units:
			lines = append(lines, fmt.Sprintf("SELL %s · %.0f %s", name, *m.Amount, currency))
		case m.Action == models.ActionSell:
			lines = append(lines, fmt.Sprintf("SELL %s · %.0f units", name, qty))
		case units:
			lines = append(lines, fmt.Sprintf("BUY %s · %.0f %s", name, *m.Amount, currency))
		default:
			lines = append(lines, fmt.Sprintf("BUY %s · %.0f units at %.2f", name, qty, price))
		}
		if m.Action == models.ActionSell {
			high = true
		}
		if symbol == "" {
			symbol = m.Symbol
		}
	}
	noun := "moves"
	if len(plan.Moves) == 1 {
		noun = "move"
	}
	priority := notify.PriorityDefault
	if high {
		priority = notify.PriorityHigh
	}
	_, err := notify.Dispatch(deps.Pool, deps.Notifier, notify.Notification{
		Title:     fmt.Sprintf("%s plan · %d %s waiting", scope.PurseName(), len(plan.Moves), noun),
		Body:      strings.Join(lines, " · "),
		Priority:  priority,
		DedupeKey: "plan-" + *planID,
		Symbol:    symbol,
	})
	if err != nil {
		slog.Warn("plan push failed", "error", err)
	}
}

func instrumentName(pool *sql.DB, symbol string) (string, error) {
	var name string
	err := pool.QueryRow("SELECT name FROM instruments WHERE symbol = ?", symbol).Scan(&name)
	return name, err
}

// The symbols that are mutual funds, so the plan's money can be counted per purse.
func fundSymbols(pool *sql.DB) ([]string, error) {
	rows, err := pool.Query("SELECT symbol FROM instruments WHERE class = 'mutual_fund'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// The fund plan's list: the active funds and their last two NAVs.
func candidatesForPlan(pool *sql.DB, currency string, scope llm.Scope) (string, error) {
	fund := 0
	if scope.IsFund() {
		fund = 1
	}
	rows, err := pool.Query(
		`SELECT i.symbol AS symbol, i.name AS name,
                (SELECT b.close FROM bars b WHERE b.instrument_id = i.id
                 ORDER BY b.ts DESC LIMIT 1) AS last,
                (SELECT b.close FROM bars b WHERE b.instrument_id = i.id
                 ORDER BY b.ts DESC LIMIT 1 OFFSET 1) AS prev
         FROM instruments i
         WHERE i.active = 1 AND (i.class = 'mutual_fund') = ?
           AND NOT EXISTS (SELECT 1 FROM positions p
                           WHERE p.instrument_id = i.id AND p.state = 'open')
         ORDER BY i.symbol`, fund,
	)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	out := ""
	for rows.Next() {
		var symbol, name string
		var last, prev sql.NullFloat64
		if err := rows.Scan(&symbol, &name, &last, &prev); err != nil {
			return "", err
		}
		// An instrument with no price yet cannot be judged, and a NULL close must not fail the
		// whole list: one unpriced name would otherwise cancel the fund plan.
		if !last.Valid || last.Float64 <= 0 {
			continue
		}
		change := "no prior close"
		if prev.Valid && prev.Float64 > 0 {
			change = fmt.Sprintf("%+.2f%% today", (last.Float64-prev.Float64)/prev.Float64*100)
		}
		out += fmt.Sprintf("%s %s at %.2f %s, %s\n", symbol, name, last.Float64, currency, change)
	}
	if out == "" {
		out = "nothing new on offer today — every name you would be shown is already held\n"
	}
	return out, rows.Err()
}

type gathered struct {
	bars               []models.Bar
	news               []models.Headline
	ind                rules.Indicators
	position           *models.Position
	available          float64
	limits             rules.Limits
	requiredProfit     float64
	pot                float64
	instrumentExposure float64
	priceWindow        string
	tape               []models.Bar
	dailySummary       string
	marketContext      string
	positionsText      string
	recentTrades       string
	lastDecision       string
	staleDaily         bool
	indOK              bool
}

func (g gathered) lastClose() float64 {
	if len(g.bars) == 0 {
		return 0
	}
	return g.bars[len(g.bars)-1].Close
}

func gather(deps *EngineDeps, instrument models.Instrument, now time.Time) (*gathered, error) {
	bars, staleDaily, err := loadDaily(deps, instrument)
	if err != nil {
		return nil, err
	}
	priceWindow := "(intraday tape unavailable)"
	intraday := []models.Bar{}
	// A week, trimmed to the newest session: before the open the last 24 hours hold no bars at all.
	if t, err := deps.Market.Intraday(instrument.Symbol, "15m", "7d"); err == nil {
		intraday = models.LastSession(t)
		priceWindow = formatWindow(intraday, deps.Runtime.PromptWindowHours, now)
	} else {
		slog.Debug("no intraday tape", "symbol", instrument.Symbol, "error", err)
	}
	// The daily series is fetched once a day; today's candle is what the tape says it is.
	bars = mergeTape(bars, intraday, now)
	if err := store.Bars(deps.Pool, instrument.ID, bars); err != nil {
		return nil, err
	}
	ind, err := indicatorsFor(deps, instrument, bars, staleDaily)
	indOK := err == nil
	if err != nil {
		slog.Debug("not enough history for indicators", "symbol", instrument.Symbol, "bars", len(bars))
	}
	// The morning's search already stored what the web said; a tick reads it, it does not re-ask.
	news, err := storedHeadlines(deps.Pool, instrument.ID, now)
	if err != nil {
		return nil, err
	}
	position, err := loadPosition(deps.Pool, instrument.ID)
	if err != nil {
		return nil, err
	}
	available, err := rules.AvailableIn(deps.Pool, models.ModeLong)
	if err != nil {
		return nil, err
	}
	limits, err := rules.LimitsFor(deps.Pool, models.ModeLong)
	if err != nil {
		return nil, err
	}
	pot, err := rules.BudgetTotalIn(deps.Pool, models.ModeLong)
	if err != nil {
		return nil, err
	}
	exposure, err := loadExposure(deps.Pool, instrument.ID)
	if err != nil {
		return nil, err
	}
	targetProfit, err := loadTargetProfit(deps.Pool, instrument.ID)
	if err != nil {
		return nil, err
	}
	required := limits.MinProfitPct
	if targetProfit != nil {
		required = math.Min(math.Max(*targetProfit, limits.MinProfitPct), limits.MaxProfitPct)
	}
	holdings, err := loadHoldings(deps.Pool, models.ModeLong)
	if err != nil {
		return nil, err
	}
	recent, err := loadRecentTrades(deps.Pool, instrument.ID, now)
	if err != nil {
		return nil, err
	}
	lastDecision, err := loadLastDecision(deps.Pool, instrument.ID)
	if err != nil {
		return nil, err
	}
	return &gathered{
		bars: bars, news: news, ind: ind, position: position, available: available,
		limits: limits, requiredProfit: required, pot: pot, instrumentExposure: exposure,
		priceWindow: priceWindow, tape: intraday,
		dailySummary: formatDaily(bars, 20), positionsText: FormatBook(holdings, instrument.Symbol),
		marketContext: marketContext(bars, news, now),
		recentTrades:  recent, lastDecision: lastDecision,
		staleDaily: staleDaily, indOK: indOK,
	}, nil
}

// Only a recorded stop or target can act without indicators; everything else waits for a series.
func priceOnlyExit(deps *EngineDeps, instrument models.Instrument, g *gathered, now time.Time, report *PollReport) error {
	close := g.lastClose()
	why := "the daily series is too short"
	if g.staleDaily {
		why = "the daily series was refused"
	}
	report.Notes = append(report.Notes, fmt.Sprintf(
		"%s: %s — price %.2f from the tape, no model call", instrument.Symbol, why, close))
	if g.position == nil || close <= 0 {
		return nil
	}
	candidate := rules.Candidate(rules.CandidateInput{
		Instrument: &instrument, Bars: g.bars, Ind: &g.ind, Position: g.position,
		AvailableCash: g.available, Cfg: deps.Rules, PriceOnly: true,
	})
	if candidate == nil || candidate.Action != models.ActionSell {
		return nil
	}
	validUntil := tstamp.From(now.Add(18 * time.Hour))
	return finish(deps, instrument, finished{
		resolved: resolved{
			action: candidate.Action, entry: candidate.Entry, stop: candidate.Stop,
			target: candidate.Target, validUntil: &validUntil, qty: candidate.Qty,
			reasons: candidate.Reasons,
		},
		sizing: sizing{available: g.available},
		now:    now,
	}, report)
}

// A refused fetch falls back to the stored series, which may be folded into buckets. The indicators
// then come from the same walk the dense series gives; with no buckets nothing changes.
func indicatorsFor(deps *EngineDeps, instrument models.Instrument, bars []models.Bar, stale bool) (rules.Indicators, error) {
	if !stale {
		return rules.ComputeIndicators(bars)
	}
	daily, buckets, err := store.DailyWithBuckets(deps.Pool, instrument.ID, rules.DailyFloor, rules.BucketKeep)
	if err != nil || len(buckets) == 0 {
		return rules.ComputeIndicators(bars)
	}
	return rules.ComputeIndicatorsFrom(daily, buckets)
}

// A refused daily fetch falls back to the stored series: the price is the tape's, the indicators lag.
func loadDaily(deps *EngineDeps, instrument models.Instrument) ([]models.Bar, bool, error) {
	var bars []models.Bar
	var err error
	if cached, ok := deps.Market.(interface {
		CachedBars(string) ([]models.Bar, error)
	}); ok {
		bars, err = cached.CachedBars(instrument.Symbol)
	} else {
		bars, err = deps.Market.Bars(instrument.Symbol)
	}
	if err == nil {
		return bars, false, nil
	}
	stored, serr := storedBars(deps.Pool, instrument.ID, 400)
	if serr != nil {
		return nil, false, serr
	}
	if len(stored) == 0 {
		return nil, false, err
	}
	slog.Warn("daily series refused; using the stored one", "symbol", instrument.Symbol,
		"bars", len(stored), "error", err)
	return stored, true, nil
}

func storedBars(pool *sql.DB, instrumentID string, limit int) ([]models.Bar, error) {
	rows, err := pool.Query(
		`SELECT ts, COALESCE(open, close), COALESCE(high, close), COALESCE(low, close), close,
                COALESCE(volume, 0)
         FROM bars WHERE instrument_id = ? ORDER BY ts DESC LIMIT ?`, instrumentID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Bar{}
	for rows.Next() {
		var b models.Bar
		if err := rows.Scan(&b.Ts, &b.Open, &b.High, &b.Low, &b.Close, &b.Volume); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, rows.Err()
}

// mergeTape folds today's tape into the daily series: replace today's candle when the daily fetch
// already carried one, append it otherwise. After this, indicators and the prompt see the price
// the tape shows without a second daily request.
func mergeTape(daily, tape []models.Bar, now time.Time) []models.Bar {
	if len(tape) == 0 {
		return daily
	}
	today := schedule.ISTDay(now)
	var today_ []models.Bar
	for _, b := range tape {
		if len(b.Ts) >= 10 && b.Ts[:10] == today {
			today_ = append(today_, b)
		}
	}
	if len(today_) == 0 {
		return daily
	}
	synthetic := models.Bar{
		Ts: today + "T00:00:00.000000000+00:00", Open: today_[0].Open,
		High: today_[0].High, Low: today_[0].Low, Close: today_[0].Close,
	}
	for _, b := range today_[1:] {
		if b.High > synthetic.High {
			synthetic.High = b.High
		}
		if b.Low < synthetic.Low {
			synthetic.Low = b.Low
		}
		synthetic.Close = b.Close
		synthetic.Volume += b.Volume
	}
	merged := make([]models.Bar, len(daily), len(daily)+1)
	copy(merged, daily)
	if len(daily) > 0 && len(daily[len(daily)-1].Ts) >= 10 &&
		daily[len(daily)-1].Ts[:10] == today {
		merged[len(merged)-1] = synthetic
		return merged
	}
	return append(merged, synthetic)
}

func pollInstrument(deps *EngineDeps, instrument models.Instrument, now time.Time, report *PollReport) error {
	if instrument.Class == models.ClassMutualFund && !contains(instrument.Symbol, ".") {
		report.Notes = append(report.Notes, fmt.Sprintf(
			"%s: AMFI scheme code, no price series — hold it, but add the Yahoo code to get advice",
			instrument.Symbol))
		return nil
	}
	g, err := gather(deps, instrument, now)
	if err != nil {
		return err
	}
	if g == nil {
		return nil
	}
	report.Polled++
	if !g.indOK || !g.ind.HasLong() {
		return priceOnlyExit(deps, instrument, g, now, report)
	}

	// A winner's stop follows the price up, and the book in memory moves with it: the rules
	// below must judge the stop that is now recorded, not the one this tick began with.
	if g.position != nil && len(g.bars) > 0 {
		close := g.bars[len(g.bars)-1].Close
		next := rules.TrailedStop(g.position.Stop, g.position.AvgCost, close, g.ind.ATR14)
		if !samePtr(next, g.position.Stop) {
			if next != nil {
				if _, err := deps.Pool.Exec("UPDATE positions SET stop = ? WHERE id = ?", *next, g.position.ID); err != nil {
					return err
				}
			}
			g.position.Stop = next
		}
	}

	input := rules.CandidateInput{
		Instrument: &instrument, Bars: g.bars, Ind: &g.ind, Position: g.position,
		AvailableCash: g.available, Cfg: deps.Rules,
	}
	rulesCandidate := rules.Candidate(input)
	// A paused purse may still be told to sell — a stop does not care about the allowance — but it
	// may not be told to buy. The check sits before the call, so a paused buy costs nothing.
	pause, err := rules.PauseFor(deps.Pool, now)
	if err != nil {
		return err
	}
	if pause.Pauses(rules.PurseStock) &&
		(rulesCandidate == nil || rulesCandidate.Action != models.ActionSell) {
		report.Notes = append(report.Notes, fmt.Sprintf(
			"%s: the stock purse is paused — no new buy", instrument.Symbol))
		return nil
	}
	hadRulesCandidate := rulesCandidate != nil
	var candidate models.Candidate
	if rulesCandidate != nil {
		candidate = *rulesCandidate
	} else {
		// Say why, per instrument: "the ledger is empty" is not an answer on its own.
		failed := []string{}
		for _, c := range rules.Diagnose(input) {
			if !c.Passed {
				failed = append(failed, c.Name+" — "+c.Detail)
			}
		}
		why := "no rule fired"
		if len(failed) > 0 {
			why = join(failed, "; ")
		}
		report.Notes = append(report.Notes, fmt.Sprintf(
			"%s: rules see no entry (%s) — asking the model on prices alone", instrument.Symbol, why))
		last := g.lastClose()
		qty := math.Floor(g.available / math.Max(last, 1e-9))
		candidate = models.Candidate{
			InstrumentID: instrument.ID, Action: models.ActionHold,
			Entry: last, Qty: qty, TimingNote: instrument.Class.TimingNote(),
		}
	}
	clamped, ok := clampToLimits(candidate, g.limits, g.pot, g.instrumentExposure)
	if !ok {
		report.Notes = append(report.Notes, fmt.Sprintf(
			"%s: no affordable size inside the limits (%.2f to %.2f per trade)",
			instrument.Symbol, g.limits.MinTradeAmount, g.limits.MaxTradeAmount))
		return nil
	}
	candidate = clamped

	// The rules already act on a breached stop or a reached target. This fires where they do
	// not: a holding that has run past the pot's ceiling without touching its own recorded
	// target.
	if !hadRulesCandidate && g.position != nil && len(g.bars) > 0 {
		close := g.bars[len(g.bars)-1].Close
		settings, err := rules.GetSettings(deps.Pool)
		if err != nil {
			return err
		}
		reason := rules.BandReason(g.position.Stop, g.position.AvgCost, close, settings.LimitsLong.MaxProfitPct)
		if reason == "ceiling" {
			fires, err := bandTriggerFires(deps.Pool, instrument, "ceiling", now)
			if err != nil {
				return err
			}
			if fires {
				// The morning's copy is what the answer should not rest on: read the feed now.
				hits := []models.Headline{}
				if deps.NewsSearch != nil {
					if client, err := httpx.ClientWith(&deps.Runtime, 20, "Mozilla/5.0 stock-predictor"); err == nil {
						if rows, err := deps.NewsSearch(client, instrument.Name, 2); err == nil {
							hits = rows
						}
					}
				}
				report.Notes = append(report.Notes, fmt.Sprintf(
					"%s: past the %.0f%% ceiling with no exit from the rules — news pulled, plan asked",
					instrument.Symbol, settings.LimitsLong.MaxProfitPct))
				searchHits := []llm.SearchHit{}
				for _, h := range hits {
					if hasIdeographic(h.Title) {
						continue
					}
					date := h.PublishedAt
					searchHits = append(searchHits, llm.SearchHit{
						Title: h.Title, Site: h.Publisher, URL: h.URL, Date: &date,
					})
				}
				stop := "none"
				if g.position.Stop != nil {
					stop = fmt.Sprintf("%.2f", *g.position.Stop)
				}
				report.Fresh += fmt.Sprintf("## %s is past the pot's %.0f%% ceiling\nlast %.2f, paid %.2f, stop %s\n%s\n",
					instrument.Symbol, settings.LimitsLong.MaxProfitPct, close, g.position.AvgCost,
					stop, llm.RenderWebHits(searchHits))
			}
		}
	}

	if hadRulesCandidate {
		report.Candidates++
	}

	headlineFP := llm.Fingerprint(g.news)
	unchanged, err := llm.Unchanged(deps.Pool, instrument.ID, headlineFP)
	if err != nil {
		unchanged = false
	}
	// A headline is only a reason to ask while the exchange is open; a night-time story waits for
	// the 09:00 run.
	headlinesChanged := !unchanged && schedule.AnalyseWindow(now)
	slog.Debug("instrument gathered", "symbol", instrument.Symbol, "bars", len(g.bars),
		"news", len(g.news), "held", heldQty(g.position), "available", g.available,
		"candidate", candidate.Action, "entry", candidate.Entry, "qty", candidate.Qty,
		"headlines_changed", headlinesChanged)

	shortContext := shortCard(instrument, g.bars, g.tape, now)

	// Why this call is being made, in words a person can read later in the audit trail.
	var previousPrice sql.NullFloat64
	_ = deps.Pool.QueryRow("SELECT last_price FROM llm_memos WHERE instrument_id = ?", instrument.ID).Scan(&previousPrice)
	var gateReason *string
	switch {
	case deps.Force:
		r := "asked by hand"
		gateReason = &r
	case headlinesChanged:
		r := "new headline on " + instrument.Symbol
		gateReason = &r
	case previousPrice.Valid:
		if math.Abs(previousPrice.Float64-candidate.Entry) >= deps.Runtime.MinPriceMove {
			r := fmt.Sprintf("price moved %.2f → %.2f", previousPrice.Float64, candidate.Entry)
			gateReason = &r
		}
	default:
		r := "never asked about this instrument"
		gateReason = &r
	}

	// Do not spend a call on a price that has not moved, and keep quiet otherwise.
	if !deps.Force {
		gate := llm.DefaultCallGate()
		gate.MinMove = deps.Runtime.MinPriceMove
		should, err := llm.ShouldCall(deps.Pool, instrument.ID, candidate.Entry, now, gate, headlinesChanged)
		if err != nil {
			return err
		}
		if !should {
			report.Notes = append(report.Notes, fmt.Sprintf(
				"%s: price moved less than %.2f and no new headlines — model not asked",
				instrument.Symbol, gate.MinMove))
			report.NotAsked = append(report.NotAsked, instrument.Symbol)
			// The decision stands, but its price should not age: refresh the entry only.
			_, err := reuseModelSignal(deps.Pool, instrument.ID, candidate.Entry, g.ind.ATR14, now)
			return err
		}
	}

	// No key configured means no model layer at all — not a failed call on every tick.
	dsKey, err := rules.DeepseekKey(deps.Pool)
	if err != nil {
		return err
	}
	if dsKey == nil {
		broken, _ := unreadableKey(deps.Pool, "deepseek_key")
		note := instrument.Symbol + ": no DeepSeek key — rules only"
		if broken {
			note = instrument.Symbol + ": the stored key cannot be opened with the current SECRET_KEY — re-enter it in Settings"
		}
		report.Notes = append(report.Notes, note)
		valid := tstamp.From(now.Add(18 * time.Hour))
		r := resolved{
			action: candidate.Action, entry: candidate.Entry, stop: candidate.Stop,
			target: candidate.Target, validUntil: &valid, qty: candidate.Qty, reasons: candidate.Reasons,
		}
		return finish(deps, instrument, finished{
			resolved: r, sizing: sizing{available: g.available, atr: g.ind.ATR14}, now: now,
		}, report)
	}

	if !deps.Force {
		pair, err := rotateForCash(deps, instrument, candidate, now)
		if err != nil {
			slog.Warn("rotation attempt failed", "error", err)
		} else if pair != nil {
			report.Signals += 2
			report.Notes = append(report.Notes, fmt.Sprintf(
				"%s: swap proposed — sell (decision %s) to fund this (decision %s)",
				instrument.Symbol, pair[0], pair[1]))
			return nil
		}
	}

	// Only a call that will actually happen pays for financials; they change quarterly, not per tick.
	fundamentals := "unavailable"
	if deps.Fundamentals != nil {
		fundamentals = deps.Fundamentals(deps, instrument.Symbol, now.Year())
	}
	history := historyFor(deps, instrument, g.bars, models.ModeLong)
	features := featureLine(g.bars, g.ind, g.lastClose())

	llmDeps := llm.LlmDeps{Pool: deps.Pool, Runtime: deps.Runtime, Transport: deps.Transport, Market: deps.Market}
	decision, err := llm.Run(&llmDeps, llm.RunInput{
		Instrument: &instrument, Ind: &g.ind, Candidate: candidate,
		CallReason: gateReason, Fundamentals: fundamentals, ShortContext: shortContext,
		Mode: models.ModeLong, AvailableCash: g.available,
		HeldQty: heldQty(g.position), Limits: g.limits, RequiredProfitPct: g.requiredProfit,
		InstrumentExposure: g.instrumentExposure, Pot: g.pot,
		WindowHours: deps.Runtime.PromptWindowHours, Headlines: g.news,
		PriceWindow: g.priceWindow, DailySummary: g.dailySummary, Positions: g.positionsText,
		MarketContext: g.marketContext, Tax: rules.TaxNote(deps.Runtime), Wire: wireBlock(deps.Pool, now),
		RecentTrades: g.recentTrades, LastDecision: g.lastDecision, Now: now,
		History: history, Features: features,
	})
	if err != nil {
		return err
	}

	// The model answered for this headline set; do not ask it about the same news again.
	if decision.Outcome.Kind != llm.OutcomeRules {
		if err := llm.Remember(deps.Pool, instrument.ID, headlineFP); err != nil {
			return err
		}
	}
	// Recorded whatever the answer was, so a failing key cannot loop on every tick.
	if err := llm.RecordMemoCall(deps.Pool, instrument.ID, candidate.Entry, now, headlineFP); err != nil {
		return err
	}
	report.Asked++

	var refused *llm.Outcome
	if decision.Outcome.Kind == llm.OutcomeRejected && decision.Outcome.Error != nil &&
		decision.Outcome.Error.Kind != validate.KindInsufficientCash {
		refused = &decision.Outcome
	}
	res, ok := resolve(candidate, decision.Outcome, now)
	if !ok {
		return nil
	}
	if res.action != models.ActionBuy && res.action != models.ActionSell && refused != nil {
		if err := recordRefused(deps.Pool, instrument, refused.Proposal, refused.Error.Error(), now, &decision.ConversationID); err != nil {
			return err
		}
		report.Blocked++
		report.Notes = append(report.Notes, fmt.Sprintf(
			"%s: model proposed %s at %.2f — refused: %s",
			instrument.Symbol, refused.Proposal.Action, refused.Proposal.Entry, refused.Error.Error()))
		return nil
	}

	return finish(deps, instrument, finished{
		resolved: res, sizing: sizing{available: g.available, atr: g.ind.ATR14},
		now: now, conversationID: &decision.ConversationID,
	}, report)
}

// Ask the model about one instrument on demand, bypassing the rules gate, and write nothing.
func Advise(deps *EngineDeps, instrument models.Instrument, now time.Time) (*string, error) {
	g, err := gather(deps, instrument, now)
	if err != nil {
		return nil, err
	}
	if g == nil {
		s := "not enough stored history for indicators"
		return &s, nil
	}
	neutral := models.Candidate{
		InstrumentID: instrument.ID, Action: models.ActionHold,
		Entry:      g.lastClose(),
		Qty:        math.Max(math.Floor(g.available/math.Max(g.lastClose(), 1e-9)), 0),
		TimingNote: instrument.Class.TimingNote(),
	}
	history := historyFor(deps, instrument, g.bars, models.ModeLong)
	features := featureLine(g.bars, g.ind, g.lastClose())
	llmDeps := llm.LlmDeps{Pool: deps.Pool, Runtime: deps.Runtime, Transport: deps.Transport, Market: deps.Market}
	decision, err := llm.Run(&llmDeps, llm.RunInput{
		Instrument: &instrument, Ind: &g.ind, Candidate: neutral,
		Fundamentals: "", ShortContext: "", Mode: models.ModeLong,
		AvailableCash: g.available, HeldQty: heldQty(g.position),
		Limits: g.limits, RequiredProfitPct: g.requiredProfit,
		InstrumentExposure: g.instrumentExposure, Pot: g.pot,
		WindowHours: deps.Runtime.PromptWindowHours, Headlines: g.news,
		PriceWindow: g.priceWindow, DailySummary: g.dailySummary, Positions: g.positionsText,
		MarketContext: g.marketContext, Tax: rules.TaxNote(deps.Runtime), Wire: wireBlock(deps.Pool, now),
		RecentTrades: g.recentTrades, LastDecision: g.lastDecision, Now: now,
		History: history, Features: features,
	})
	if err != nil {
		return nil, err
	}
	var line string
	switch decision.Outcome.Kind {
	case llm.OutcomeLlm:
		p := decision.Outcome.Proposal
		line = fmt.Sprintf("%s %s entry %.2f stop %s target %s confidence %s · %s",
			instrument.Symbol, p.Action, p.Entry, fmtPtr(p.Stop), fmtPtr(p.Target), p.Confidence, p.Rationale)
	case llm.OutcomePass:
		line = fmt.Sprintf("%s PASS · %s", instrument.Symbol, decision.Outcome.Why)
	case llm.OutcomeRejected:
		p := decision.Outcome.Proposal
		line = fmt.Sprintf("%s model proposed %s entry %.2f stop %s target %s but it was rejected: %s",
			instrument.Symbol, p.Action, p.Entry, fmtPtr(p.Stop), fmtPtr(p.Target), decision.Outcome.Error.Error())
	default:
		line = fmt.Sprintf("%s no usable model answer, rules unchanged", instrument.Symbol)
	}
	return &line, nil
}

type sizing struct {
	available float64
	atr       float64
}

type finished struct {
	resolved       resolved
	sizing         sizing
	now            time.Time
	conversationID *string
}

func finish(deps *EngineDeps, instrument models.Instrument, done finished, report *PollReport) error {
	r := done.resolved
	// A HOLD is the absence of a decision, not a decision to record.
	if r.action != models.ActionBuy && r.action != models.ActionSell {
		return nil
	}
	if r.action == models.ActionBuy {
		cost := r.qty * r.entry
		fits, err := rules.Fits(deps.Pool, cost)
		if err != nil {
			return err
		}
		if !fits {
			if err := recordBlocked(deps.Pool, instrument, r, done.sizing.available, done.now, done.conversationID); err != nil {
				return err
			}
			report.Blocked++
			return nil
		}
	}

	rationale := "rules only"
	if r.rationale != nil {
		rationale = *r.rationale
	}
	until := "-"
	if r.validUntil != nil {
		until = *r.validUntil
	}
	report.Notes = append(report.Notes, fmt.Sprintf(
		"%s %s qty %v entry %.2f stop %s target %s until %s :: %s",
		instrument.Symbol, r.action, r.qty, r.entry, fmtPtr(r.stop), fmtPtr(r.target), until, rationale))

	if r.rationale == nil {
		reused, err := reuseModelSignal(deps.Pool, instrument.ID, r.entry, done.sizing.atr, done.now)
		if err != nil {
			return err
		}
		if reused {
			return nil
		}
	}

	if !deps.Force {
		prev, err := latestSignal(deps.Pool, instrument.ID)
		if err != nil {
			return err
		}
		if prev != nil {
			sameShape := prev.Action == string(r.action) &&
				stopRound(prev.Stop) == stopRound(r.stop) &&
				stopRound(prev.Target) == stopRound(r.target)
			if sameShape {
				if prev.Entry != nil && math.Abs(*prev.Entry-r.entry) >= 0.005 {
					if _, err := deps.Pool.Exec("UPDATE signals SET entry = ? WHERE id = ?", r.entry, prev.ID); err != nil {
						return err
					}
				}
				return nil
			}
		}
	}

	signalID, err := insertSignal(deps.Pool, instrument.ID, r, done.now, done.conversationID)
	if err != nil {
		return err
	}
	report.Signals++
	slog.Info("signal stored", "symbol", instrument.Symbol, "action", r.action, "qty", r.qty,
		"entry", r.entry, "stop", fmtPtr(r.stop), "target", fmtPtr(r.target),
		"signal_id", signalID)

	asCandidate := models.Candidate{
		InstrumentID: instrument.ID, Action: r.action, Entry: r.entry, Stop: r.stop,
		Target: r.target, Qty: r.qty, TimingNote: instrument.Class.TimingNote(),
	}
	if n := notify.FromCandidate(instrument.Symbol, instrument.Name, instrument.Currency, asCandidate); n != nil {
		n.SignalID = &signalID
		sent, err := notify.Dispatch(deps.Pool, deps.Notifier, *n)
		switch {
		case err != nil:
			report.Errors = append(report.Errors, fmt.Sprintf("%s: push failed: %v", instrument.Symbol, err))
		case sent:
			report.Notifications++
		case !deps.Notifier.Configured():
			report.Notes = append(report.Notes, fmt.Sprintf("%s: no ntfy topic — recorded without a push", instrument.Symbol))
		}
	}
	return nil
}

// Rules candidate is the spine; the LLM may change direction and prices, never quantity.
func resolve(candidate models.Candidate, outcome llm.Outcome, now time.Time) (resolved, bool) {
	validUntil := tstamp.From(now.Add(18 * time.Hour))
	switch outcome.Kind {
	case llm.OutcomeRules:
		c := outcome.Candidate
		return resolved{
			action: c.Action, entry: c.Entry, stop: c.Stop, target: c.Target,
			validUntil: &validUntil, qty: c.Qty, reasons: c.Reasons,
		}, true
	case llm.OutcomeLlm:
		r := fromProposal(candidate, outcome.Proposal, validUntil)
		if candidate.Urgent {
			r.action = candidate.Action
			r.entry = candidate.Entry
			r.qty = candidate.Qty
			r.stop = nil
			r.target = candidate.Target
		}
		return r, true
	case llm.OutcomeRejected:
		if outcome.Error != nil && outcome.Error.Kind == validate.KindInsufficientCash {
			return fromProposal(candidate, outcome.Proposal, validUntil), true
		}
		return resolved{
			action: candidate.Action, entry: candidate.Entry, stop: candidate.Stop,
			target: candidate.Target, validUntil: &validUntil, qty: candidate.Qty,
			reasons: candidate.Reasons,
		}, true
	default:
		return resolved{}, false
	}
}

func fromProposal(candidate models.Candidate, p *llm.Proposal, fallbackUntil string) resolved {
	qty := candidate.Qty
	if p.Qty != nil {
		qty = *p.Qty
	}
	validUntil := p.ValidUntil
	if validUntil == "" {
		validUntil = fallbackUntil
	}
	rationale := p.Rationale
	confidence := string(p.Confidence)
	return resolved{
		action: p.Action, qty: qty, entry: p.Entry, stop: p.Stop, target: p.Target,
		validUntil: &validUntil, reasons: candidate.Reasons, rationale: &rationale,
		confidence: &confidence,
	}
}

func loadInstruments(pool *sql.DB) ([]models.Instrument, error) {
	rows, err := pool.Query(
		"SELECT id, symbol, class, name, currency, active FROM instruments WHERE active = 1 ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Instrument{}
	for rows.Next() {
		var i models.Instrument
		var classRaw string
		var active int64
		if err := rows.Scan(&i.ID, &i.Symbol, &classRaw, &i.Name, &i.Currency, &active); err != nil {
			return nil, err
		}
		class, err := models.ParseAssetClass(classRaw)
		if err != nil {
			return nil, err
		}
		i.Class = class
		i.Active = active != 0
		out = append(out, i)
	}
	return out, rows.Err()
}

// Cap a candidate's size to the pot's limits, or drop it if nothing usable is left.
func clampToLimits(c models.Candidate, limits rules.Limits, pot, exposure float64) (models.Candidate, bool) {
	if c.Action != models.ActionBuy && c.Action != models.ActionSell {
		return c, true
	}
	maxFill := limits.MaxFill(pot, exposure)
	if maxFill <= 0 {
		return c, false
	}
	maxUnits := maxFill / math.Max(c.Entry, 1e-9)
	if c.Qty > maxUnits {
		if c.Action == models.ActionSell {
			c.Qty = math.Min(c.Qty, maxUnits)
		} else {
			c.Qty = math.Floor(maxUnits)
		}
	}
	if c.Qty <= 0 {
		return c, false
	}
	// A buy below the minimum is not worth its fees; a sale of a tiny remainder still is.
	if c.Action == models.ActionBuy && c.Qty*c.Entry < limits.MinTradeAmount {
		return c, false
	}
	return c, true
}

func loadExposure(pool *sql.DB, instrumentID string) (float64, error) {
	var sum sql.NullFloat64
	err := pool.QueryRow(
		`SELECT SUM(qty * avg_cost) FROM positions
         WHERE instrument_id = ? AND mode = 'long' AND state <> 'closed'`, instrumentID,
	).Scan(&sum)
	return sum.Float64, err
}

func loadTargetProfit(pool *sql.DB, instrumentID string) (*float64, error) {
	var v sql.NullFloat64
	err := pool.QueryRow("SELECT target_profit_pct FROM instruments WHERE id = ?", instrumentID).Scan(&v)
	if err == sql.ErrNoRows || !v.Valid {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &v.Float64, nil
}

func loadPosition(pool *sql.DB, instrumentID string) (*models.Position, error) {
	var p models.Position
	var stop, target sql.NullFloat64
	err := pool.QueryRow(
		`SELECT id, instrument_id, qty, avg_cost, stop, target, state FROM positions
         WHERE instrument_id = ? AND state = 'open' ORDER BY id DESC LIMIT 1`, instrumentID,
	).Scan(&p.ID, &p.InstrumentID, &p.Qty, &p.AvgCost, &stop, &target, &p.State)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if stop.Valid {
		p.Stop = &stop.Float64
	}
	if target.Valid {
		p.Target = &target.Float64
	}
	return &p, nil
}

// Refresh the entry on the last signal when it is still a live model decision. Returns false
// when the stored signal was rules-only, has expired, or the price left the band.
func reuseModelSignal(pool *sql.DB, instrumentID string, price, atr float64, now time.Time) (bool, error) {
	var id string
	var entry sql.NullFloat64
	var validUntil, reasonJSON sql.NullString
	err := pool.QueryRow(
		`SELECT id, entry, valid_until, reason_json FROM signals
         WHERE instrument_id = ? AND action <> 'BLOCKED' ORDER BY id DESC LIMIT 1`, instrumentID,
	).Scan(&id, &entry, &validUntil, &reasonJSON)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	fromModel := false
	if reasonJSON.Valid {
		var v map[string]any
		if json.Unmarshal([]byte(reasonJSON.String), &v) == nil {
			_, fromModel = v["rationale"]
		}
	}
	stillValid := false
	if validUntil.Valid {
		if d, err := time.Parse(time.RFC3339, validUntil.String); err == nil && d.After(now) {
			stillValid = true
		}
	}
	insideBand := entry.Valid && math.Abs(price-entry.Float64) <= math.Max(math.Abs(atr), 1e-9)
	if fromModel && stillValid && insideBand {
		_, err := pool.Exec("UPDATE signals SET entry = ? WHERE id = ?", price, id)
		return err == nil, err
	}
	return false, nil
}

func stopRound(v *float64) *int64 {
	if v == nil {
		return nil
	}
	r := int64(math.Round(*v * 100))
	return &r
}

type lastSignal struct {
	ID     string
	Action string
	Entry  *float64
	Stop   *float64
	Target *float64
}

func latestSignal(pool *sql.DB, instrumentID string) (*lastSignal, error) {
	var s lastSignal
	var entry, stop, target sql.NullFloat64
	err := pool.QueryRow(
		`SELECT id, action, entry, stop, target FROM signals
         WHERE instrument_id = ? ORDER BY id DESC LIMIT 1`, instrumentID,
	).Scan(&s.ID, &s.Action, &entry, &stop, &target)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if entry.Valid {
		s.Entry = &entry.Float64
	}
	if stop.Valid {
		s.Stop = &stop.Float64
	}
	if target.Valid {
		s.Target = &target.Float64
	}
	return &s, nil
}

func insertSignal(pool *sql.DB, instrumentID string, r resolved, now time.Time, conversationID *string) (string, error) {
	reason := mustJSON(map[string]any{"reasons": r.reasons, "rationale": r.rationale})
	var id string
	err := pool.QueryRow(
		`INSERT INTO signals (id, instrument_id, action, qty, entry, stop, target, valid_until,
            reason_json, created_at, confidence, conversation_id)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		ids.New(), instrumentID, string(r.action), r.qty, r.entry, r.stop, r.target, r.validUntil,
		reason, tstamp.From(now), r.confidence, conversationID,
	).Scan(&id)
	return id, err
}

func recordBlocked(pool *sql.DB, instrument models.Instrument, r resolved, available float64, now time.Time, conversationID *string) error {
	cost := r.qty * r.entry
	reason := mustJSON(map[string]any{
		"blocked": "insufficient_cash", "cost": cost, "available": available,
		"shortfall": cost - available, "reasons": r.reasons,
	})
	_, err := pool.Exec(
		`INSERT INTO signals (id, instrument_id, action, qty, entry, stop, target, valid_until,
            reason_json, created_at, conversation_id)
         VALUES (?, ?, 'BLOCKED', ?, ?, ?, ?, ?, ?, ?, ?)`,
		ids.New(), instrument.ID, r.qty, r.entry, r.stop, r.target, r.validUntil, reason,
		tstamp.From(now), conversationID,
	)
	return err
}

// A proposal the validator refused: recorded as not-actionable with the reason the model was
// told, so Audit and the ledger agree about what happened. No push — nothing to approve.
func recordRefused(pool *sql.DB, instrument models.Instrument, p *llm.Proposal, why string, now time.Time, conversationID *string) error {
	reason := mustJSON(map[string]any{
		"blocked": "the model's proposal was refused",
		"detail":  why,
		"proposed": map[string]any{
			"action": string(p.Action), "qty": p.Qty, "entry": p.Entry,
			"stop": p.Stop, "target": p.Target, "rationale": p.Rationale,
		},
	})
	_, err := pool.Exec(
		`INSERT INTO signals (id, instrument_id, action, qty, entry, stop, target, valid_until,
            reason_json, created_at, confidence, conversation_id)
         VALUES (?, ?, 'BLOCKED', ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ids.New(), instrument.ID, p.Qty, p.Entry, p.Stop, p.Target, p.ValidUntil, reason,
		tstamp.From(now), string(p.Confidence), conversationID,
	)
	return err
}

// 15-minute tape, oldest first, timestamps in IST.
func formatWindow(bars []models.Bar, hours uint32, now time.Time) string {
	cutoff := now.Add(-time.Duration(hours) * time.Hour)
	ist := time.FixedZone("IST", 330*60)
	lines := []string{}
	for _, b := range bars {
		d, err := time.Parse(time.RFC3339, b.Ts)
		if err != nil || d.Before(cutoff) {
			continue
		}
		lines = append(lines, fmt.Sprintf("%s %.2f %.2f %.2f %.2f %d",
			d.In(ist).Format("02 15:04"), b.Open, b.High, b.Low, b.Close, b.Volume))
	}
	if len(lines) == 0 {
		return "(no bars in the last window)"
	}
	return join(lines, "\n")
}

func formatDaily(bars []models.Bar, days int) string {
	return tape.FormatDaily(bars, days)
}

func marketContext(bars []models.Bar, news []models.Headline, now time.Time) string {
	return tape.MarketContext(bars, news, now)
}

func wireBlock(pool *sql.DB, now time.Time) string {
	read, err := wire.LatestRead(pool)
	if err != nil || read.Day != schedule.ISTDay(now) {
		return ""
	}
	return read.Summary
}

// WireRead runs the day's read of the wire when the slot is open, or on demand.
func WireRead(deps *EngineDeps, now time.Time, force bool) (bool, string, error) {
	day := schedule.ISTDay(now)
	if !force {
		if !wireSlotDue(now) {
			return skip("skipped: the wire read is not due")
		}
		last, err := getSetting(deps.Pool, "wire_read_last")
		if err != nil {
			return false, "", err
		}
		if last != nil && *last == day {
			return skip("skipped: the wire was already read today")
		}
	}
	model, err := rules.ModelConfigFor(deps.Pool)
	if err != nil {
		return false, "", err
	}
	if strings.TrimSpace(model.APIKey) == "" {
		return skip("skipped: no model key is configured")
	}
	window := 18 * time.Hour
	if now.In(istZone).Weekday() == time.Sunday {
		window = 7 * 24 * time.Hour
	}
	read, err := wire.Run(&wire.Deps{
		Pool: deps.Pool, Runtime: deps.Runtime, Transport: deps.Transport,
		Model: model, Now: now, Window: window,
	})
	if err != nil {
		return false, "", err
	}
	if err := putSetting(deps.Pool, "wire_read_last", day, now); err != nil {
		return false, "", err
	}
	if err := putSetting(deps.Pool, "wire_read_at", tstamp.From(now), now); err != nil {
		return false, "", err
	}
	_, _ = wire.PruneSuggestions(deps.Pool, now)
	_, _ = wire.PruneReads(deps.Pool, now)
	return true, fmt.Sprintf("wire read: %d headlines, %d articles, %s",
		read.Headlines, read.Articles, read.Risk), nil
}

// SyncIPOs pulls NSE's issue list when the day's slot is open, or on demand. The list is a cache
// and nothing else.
func SyncIPOs(deps *EngineDeps, now time.Time, force bool) (bool, string, error) {
	day := schedule.ISTDay(now)
	if !force {
		if !schedule.IPOSlotDue(now) {
			// The slot gates the daily refresh, not the first one: an empty cache leaves search
			// with nothing to answer from.
			var cached int
			if err := deps.Pool.QueryRow("SELECT COUNT(*) FROM nse_ipos").Scan(&cached); err != nil {
				return false, "", err
			}
			if cached > 0 {
				return skip("skipped: the IPO list is not due")
			}
		}
		last, err := getSetting(deps.Pool, ipo.SyncMarker)
		if err != nil {
			return false, "", err
		}
		if last != nil && *last == day {
			return skip("skipped: the IPO list was already pulled today")
		}
	}
	n, err := ipo.Sync(deps.Pool, &deps.Runtime, now)
	if err != nil {
		return false, "", err
	}
	if err := putSetting(deps.Pool, ipo.SyncMarker, day, now); err != nil {
		return false, "", err
	}
	return true, fmt.Sprintf("ipo list: %d issues", n), nil
}

// AnalyseNews reads the headlines since the last run and answers one question: which listed company
// does each move? It runs only between the pre-open and the close, so a story that lands at night is
// analysed once at 09:00 with the price gap already known.
func AnalyseNews(deps *EngineDeps, now time.Time) (bool, string, error) {
	model, err := rules.ModelConfigFor(deps.Pool)
	if err != nil {
		return false, "", err
	}
	if strings.TrimSpace(model.APIKey) == "" {
		return skip("skipped: no model key is configured")
	}
	res, err := news.Analyse(deps.Pool, deps.Transport, model, &deps.Runtime, now)
	if err != nil {
		return false, "", err
	}
	suggested := 0
	if len(res.Suggested) > 0 {
		for _, s := range res.Suggested {
			if s.Confidence == "low" {
				continue
			}
			if err := suggestName(deps, s, now); err != nil {
				slog.Warn("news suggestion failed", "symbol", s.Symbol, "error", err)
				continue
			}
			suggested++
		}
	}
	if res.Headlines == 0 {
		return false, "", nil
	}
	return true, fmt.Sprintf("news analysed: %d headlines, %d linked, %d suggested",
		res.Headlines, res.Linked, suggested), nil
}

// suggestName stores the name for approval and pushes it. A suggestion is not an instrument: the
// owner's approval is what puts it on the watchlist.
func suggestName(deps *EngineDeps, s news.Suggestion, now time.Time) error {
	read, err := wire.LatestRead(deps.Pool)
	if err != nil || read.Day != schedule.ISTDay(now) {
		return fmt.Errorf("no wire read today to attach a suggestion to")
	}
	if err := wire.AddSuggestion(deps.Pool, wire.Suggestion{
		Symbol: s.Symbol, Name: s.Name, Reason: s.Reason,
		Confidence: s.Confidence, ReadID: read.ID,
	}, now); err != nil {
		return err
	}
	verb := "bad news"
	if s.Direction == "up" {
		verb = "good news"
	}
	_, err = notify.Dispatch(deps.Pool, deps.Notifier, notify.Notification{
		Title:     fmt.Sprintf("Wire suggests %s", s.Name),
		Body:      fmt.Sprintf("%s — %s", verb, s.Reason),
		Priority:  notify.PriorityDefault,
		DedupeKey: "news-suggest-" + s.Symbol,
		Symbol:    s.Symbol,
	})
	return err
}

// SettleIPO moves every issue whose listing day has arrived into Watching. It is called beside the
// poll, never inside a request: the date decides, and nobody is waiting on it.
func SettleIPO(deps *EngineDeps, now time.Time) (bool, string, error) {
	return ipo.SettleDue(deps.Pool, now)
}

var istZone = time.FixedZone("IST", 5*3600+1800)

// The first tick at or after 08:30 IST Mon–Fri, or Sunday 18:30, opens the slot.
func wireSlotDue(now time.Time) bool {
	return schedule.WireSlotDue(now)
}

// How many holdings a prompt will enumerate before summarising the rest.
const bookLines = 12

// One line per holding, richest first, with the instrument under review marked.
func FormatBook(rows []llm.HoldingLine, current string) string {
	if len(rows) == 0 {
		return "empty — nothing is held"
	}
	sorted := make([]llm.HoldingLine, len(rows))
	copy(sorted, rows)
	value := func(h llm.HoldingLine) float64 {
		if h.LTP != nil {
			return h.Qty * *h.LTP
		}
		return h.Qty * h.AvgCost
	}
	for i := 1; i < len(sorted); i++ {
		for j := i; j > 0 && value(sorted[j]) > value(sorted[j-1]); j-- {
			sorted[j], sorted[j-1] = sorted[j-1], sorted[j]
		}
	}
	out := ""
	for i, h := range sorted {
		if i == bookLines {
			break
		}
		ltp := "—"
		if h.LTP != nil {
			ltp = fmt.Sprintf("%.2f", *h.LTP)
		}
		pct := "P&L unknown"
		if p, ok := h.ProfitPct(); ok {
			pct = fmt.Sprintf("%+.1f%%", p)
		}
		out += fmt.Sprintf("%s %s: %.3f units at %.2f, now %s, %s, stop %s, target %s",
			h.Symbol, h.Name, h.Qty, h.AvgCost, ltp, pct, fmtOrNone(h.Stop), fmtOrNone(h.Target))
		if h.Symbol == current {
			out += "  ← this one"
		}
		out += "\n"
	}
	if len(sorted) > bookLines {
		out += fmt.Sprintf("+%d more not shown\n", len(sorted)-bookLines)
	}
	return out
}

func loadRecentTrades(pool *sql.DB, instrumentID string, now time.Time) (string, error) {
	cutoff := tstamp.From(now.AddDate(0, 0, -7))
	rows, err := pool.Query(
		`SELECT qty, avg_cost, opened_at, state FROM positions
         WHERE instrument_id = ? AND opened_at >= ? ORDER BY opened_at DESC`, instrumentID, cutoff,
	)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	parts := []string{}
	for rows.Next() {
		var qty, cost float64
		var at, state string
		if err := rows.Scan(&qty, &cost, &at, &state); err != nil {
			return "", err
		}
		if len(at) > 10 {
			at = at[:10]
		}
		parts = append(parts, fmt.Sprintf("%s BUY %.3f @ %.2f (%s)", at, qty, cost, state))
	}
	if len(parts) == 0 {
		return "none in the last 7 days", nil
	}
	return join(parts, "; "), rows.Err()
}

func loadLastDecision(pool *sql.DB, instrumentID string) (string, error) {
	var action, at string
	var entry sql.NullFloat64
	var reason sql.NullString
	err := pool.QueryRow(
		`SELECT action, entry, created_at, reason_json FROM signals
         WHERE instrument_id = ? ORDER BY id DESC LIMIT 1`, instrumentID,
	).Scan(&action, &entry, &at, &reason)
	if err == sql.ErrNoRows {
		return "none", nil
	}
	if err != nil {
		return "", err
	}
	rationale := "rules only"
	if reason.Valid {
		var v map[string]any
		if json.Unmarshal([]byte(reason.String), &v) == nil {
			if s, ok := v["rationale"].(string); ok && s != "" {
				rationale = s
			}
		}
	}
	if len(at) > 10 {
		at = at[:10]
	}
	entryText := "-"
	if entry.Valid {
		entryText = fmt.Sprintf("%.2f", entry.Float64)
	}
	return fmt.Sprintf("%s %s @ %s — %s", at, action, entryText, rationale), nil
}

// The short-horizon card: computed from the daily bars and today's tape we already hold.
func shortCard(instrument models.Instrument, daily, intraday []models.Bar, now time.Time) string {
	if instrument.Class != models.ClassStock {
		return "" // a fund has no intraday horizon
	}
	card := rules.ComputeShortContext(daily, intraday, now)
	return card.Render()
}

// The numbers behind the picks and the holdings. The stock plan is asked for a six-month judgement
// and the mandate demands financials; without them its only compliant answer is a pass.
func planFundamentals(deps *EngineDeps, symbols []string, book []llm.HoldingLine, now time.Time) string {
	if deps.Fundamentals == nil {
		return "no financials today"
	}
	seen := map[string]bool{}
	lines := []string{}
	add := func(symbol, prefix string, limit int) {
		if len(lines) >= limit || seen[symbol] {
			return
		}
		seen[symbol] = true
		text := strings.TrimSpace(deps.Fundamentals(deps, symbol, now.Year()))
		if text == "" || text == "unavailable" {
			return
		}
		lines = append(lines, symbol+prefix+": "+strings.ReplaceAll(text, "\n", "; "))
	}
	for _, symbol := range symbols {
		add(symbol, "", 10)
	}
	for _, h := range book {
		add(h.Symbol, " (held)", 14)
	}
	if len(lines) == 0 {
		return "no financials were available for today's names — say so rather than assume them"
	}
	return strings.Join(lines, "\n")
}

// The prices the plan is about to weigh are fetched now, not whenever the poll last ran: a book
// question asked at 10:05 must not read a 09:45 price. Best-effort — a refused quote leaves the
// stored one in place.
func refreshBook(deps *EngineDeps, mode models.Mode) {
	if deps.Market == nil {
		return
	}
	rows, err := deps.Pool.Query(
		`SELECT i.id, i.symbol FROM positions p JOIN instruments i ON i.id = p.instrument_id
         WHERE p.state = 'open' AND p.mode = ? AND i.active = 1 AND i.class = 'stock'`, string(mode))
	if err != nil {
		slog.Warn("book refresh skipped", "error", err)
		return
	}
	type held struct{ id, symbol string }
	list := []held{}
	for rows.Next() {
		var h held
		if err := rows.Scan(&h.id, &h.symbol); err != nil {
			rows.Close()
			slog.Warn("book refresh skipped", "error", err)
			return
		}
		list = append(list, h)
	}
	rows.Close()
	for _, h := range list {
		if _, _, err := store.Refresh(deps.Pool, h.id, h.symbol, deps.Market); err != nil {
			slog.Debug("book refresh refused", "symbol", h.symbol, "error", err)
		}
	}
}

// The candidates as the plan reads them at ask time: a live quote per name, with the ATR
// the price band is measured in.
func offerBlock(deps *EngineDeps, picks []benchmark.Pick, now time.Time, currency string) (string, map[string]llm.Quote) {
	quotes := map[string]llm.Quote{}
	movers, steady, watching := []string{}, []string{}, []string{}
	for _, p := range picks {
		q, ok := liveQuote(deps, p.Symbol, now)
		if !ok {
			continue
		}
		quotes[p.Symbol] = q
		line := p.LineAt(q.Price, q.ATR, now, currency)
		switch p.Slice {
		case "steady":
			steady = append(steady, line)
		case "watching":
			watching = append(watching, line)
		default:
			movers = append(movers, line)
		}
	}
	out := ""
	if len(movers) > 0 {
		out += "Moved over the last five sessions:\n" + strings.Join(movers, "\n") + "\n"
	}
	if len(steady) > 0 {
		out += "\nNot moving — above the 50-day and within 3% of the 200-day:\n" +
			strings.Join(steady, "\n") + "\n"
	}
	if len(watching) > 0 {
		out += "\nWatching — fell and turning:\n" + strings.Join(watching, "\n") + "\n"
	}
	if out == "" {
		out = "no candidate could be quoted at this minute — nothing to offer\n"
	}
	return out, quotes
}

func watchPicks(pool *sql.DB) ([]benchmark.Pick, error) {
	rows, err := watchlist.List(pool)
	if err != nil {
		return nil, err
	}
	out := []benchmark.Pick{}
	for _, r := range rows {
		if r.State != "turning" || len(r.Tape) < 2 {
			continue
		}
		ret5 := 0.0
		if len(r.Tape) >= 6 {
			ret5 = r.Tape[len(r.Tape)-1]/r.Tape[len(r.Tape)-6] - 1
		}
		out = append(out, benchmark.Pick{
			Symbol: r.Symbol, Name: r.Name, Close: r.Tape[len(r.Tape)-1], Ret5: ret5,
			Slice: "watching",
		})
	}
	return out, nil
}

func liveQuote(deps *EngineDeps, symbol string, now time.Time) (llm.Quote, bool) {
	if deps.Market == nil {
		return llm.Quote{}, false
	}
	bars, err := deps.Market.Bars(symbol)
	if err != nil || len(bars) == 0 {
		return llm.Quote{}, false
	}
	ind, err := rules.ComputeIndicators(bars)
	if err != nil || ind.ATR14 <= 0 {
		return llm.Quote{}, false
	}
	return llm.Quote{Price: bars[len(bars)-1].Close, ATR: ind.ATR14, At: now}, true
}

func quotedSymbols(picks []benchmark.Pick, quotes map[string]llm.Quote) []string {
	out := make([]string, 0, len(quotes))
	for _, p := range picks {
		if _, ok := quotes[p.Symbol]; ok {
			out = append(out, p.Symbol)
		}
	}
	return out
}

// Held names are quoted from the bars refreshBook just wrote, so a sell is checked against
// the same minute as a buy.
func addHeldQuotes(pool *sql.DB, book []llm.HoldingLine, quotes map[string]llm.Quote, now time.Time) {
	for _, h := range book {
		if _, ok := quotes[h.Symbol]; ok {
			continue
		}
		bars, err := dailyBySymbol(pool, h.Symbol)
		if err != nil || len(bars) == 0 {
			if h.LTP != nil {
				quotes[h.Symbol] = llm.Quote{Price: *h.LTP, At: now}
			}
			continue
		}
		price := bars[len(bars)-1].Close
		q := llm.Quote{Price: price, At: now}
		if ind, ierr := rules.ComputeIndicators(bars); ierr == nil && ind.ATR14 > 0 {
			q.ATR = ind.ATR14
		}
		quotes[h.Symbol] = q
	}
}

func dailyBySymbol(pool *sql.DB, symbol string) ([]models.Bar, error) {
	rows, err := pool.Query(
		`SELECT b.ts, COALESCE(b.open, b.close), COALESCE(b.high, b.close),
		        COALESCE(b.low, b.close), b.close, COALESCE(b.volume, 0)
		   FROM bars b JOIN instruments i ON i.id = b.instrument_id
		  WHERE i.symbol = ? AND (b.resolution = 'daily' OR b.resolution IS NULL)
		  ORDER BY b.ts DESC LIMIT 200`, symbol)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Bar{}
	for rows.Next() {
		var b models.Bar
		if err := rows.Scan(&b.Ts, &b.Open, &b.High, &b.Low, &b.Close, &b.Volume); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, rows.Err()
}

// The number a limit order is placed at: the quote plus a small allowance, so it fills
// despite a few minutes of drift. A limit is a ceiling, not the price paid.
func marketable(price float64, action models.Action, slippagePct float64) float64 {
	factor := 1 + slippagePct/100
	if action == models.ActionSell {
		factor = 1 - slippagePct/100
	}
	return math.Round(price*factor*20) / 20
}

// The plan's one look at more data: a longer series for the names it asked about.
func planHistory(deps *EngineDeps, req llm.PlanRequest, scope llm.Scope, now time.Time, quotes map[string]llm.Quote) string {
	mode := models.ModeLong
	if scope.IsTrade() {
		mode = models.ModeTrade
	}
	out := "(the plan asked for a closer look at " + strings.Join(req.Symbols, ", ") + ")\n"
	if deps.Market == nil {
		return out + "(no market source available)\n"
	}
	for _, symbol := range req.Symbols {
		if !scope.IsFund() {
			if _, ok := quotes[symbol]; !ok {
				if q, ok := liveQuote(deps, symbol, now); ok {
					quotes[symbol] = q
				}
			}
		}
		out += symbol + ":\n"
		interval, span := llm.FirstSeries(mode)
		bars, err := deps.Market.Intraday(symbol, interval, span)
		if err != nil || len(bars) == 0 {
			out += "  (unavailable)\n"
			continue
		}
		out += "  " + llm.SeriesCaption(interval) + "\n  " +
			strings.ReplaceAll(llm.FormatSeries(bars, llm.DateOnly(interval)), "\n", "\n  ") + "\n"
	}
	return out
}

func historyFor(deps *EngineDeps, instrument models.Instrument, daily []models.Bar, mode models.Mode) llm.Series {
	if instrument.Class == models.ClassMutualFund {
		return llm.Series{}
	}
	interval, span := llm.FirstSeries(mode)
	if interval == "1wk" {
		return llm.Series{
			Bars:     llm.Tail(llm.Weekly(daily), 52),
			Caption:  llm.SeriesCaption(interval),
			DateOnly: true,
		}
	}
	if deps.Market == nil {
		return llm.Series{}
	}
	bars, err := deps.Market.Intraday(instrument.Symbol, interval, span)
	if err != nil {
		return llm.Series{}
	}
	return llm.Series{Bars: bars, Caption: llm.SeriesCaption(interval), DateOnly: llm.DateOnly(interval)}
}

// The fitted facts a chart makes the model infer: drawdown, returns over the book's own
// horizons, and how many ATRs the price sits from its 200-day.
func featureLine(bars []models.Bar, ind rules.Indicators, close float64) string {
	if len(bars) == 0 || close <= 0 {
		return ""
	}
	parts := []string{}
	if ind.High52 > 0 && !math.IsInf(ind.High52, 0) {
		parts = append(parts, fmt.Sprintf("drawdown from the 52-week high %.1f%%",
			(close-ind.High52)/ind.High52*100))
	}
	ret := func(n int) {
		if len(bars) <= n {
			return
		}
		if then := bars[len(bars)-1-n].Close; then > 0 {
			parts = append(parts, fmt.Sprintf("%dm %+.1f%%", n/21, (close-then)/then*100))
		}
	}
	ret(63)
	ret(126)
	ret(252)
	if ind.SMA200 > 0 && ind.ATR14 > 0 {
		parts = append(parts, fmt.Sprintf("%.1f ATR from the 200-day", (close-ind.SMA200)/ind.ATR14))
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, "; ")
}

// In a self-funded month the cap line states the rule, not a zero the model may read as "spend nothing".
func capLine(available float64, paused bool, currency string) string {
	if paused {
		return "This month is self-funded: no new money. A buy must be paid for by a sell in this same plan, and the plan may never spend more than its own sales free."
	}
	return llm.CapLine(available, currency)
}

func loadHoldings(pool *sql.DB, mode models.Mode) ([]llm.HoldingLine, error) {
	rows, err := pool.Query(
		`SELECT i.symbol, i.name, p.qty, p.avg_cost, p.stop, p.target,
                (SELECT b.close FROM bars b WHERE b.instrument_id = p.instrument_id
                 ORDER BY b.ts DESC LIMIT 1) AS ltp
         FROM positions p JOIN instruments i ON i.id = p.instrument_id
         WHERE p.state = 'open' AND p.mode = ?`, string(mode),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []llm.HoldingLine{}
	for rows.Next() {
		var h llm.HoldingLine
		var stop, target, ltp sql.NullFloat64
		if err := rows.Scan(&h.Symbol, &h.Name, &h.Qty, &h.AvgCost, &stop, &target, &ltp); err != nil {
			return nil, err
		}
		if stop.Valid {
			h.Stop = &stop.Float64
		}
		if target.Valid {
			h.Target = &target.Float64
		}
		if ltp.Valid {
			h.LTP = &ltp.Float64
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// Ask for a swap when a buy is right but the cash is not there.
func rotateForCash(deps *EngineDeps, instrument models.Instrument, candidate models.Candidate, now time.Time) ([]string, error) {
	if candidate.Action != models.ActionBuy {
		return nil, nil
	}
	available, err := rules.AvailableIn(deps.Pool, models.ModeLong)
	if err != nil {
		return nil, err
	}
	cost := rules.Cost(candidate.Qty, candidate.Entry, instrument.Class)
	if cost <= available+1e-9 {
		return nil, nil // it fits; nothing to sell
	}
	holdings, err := loadHoldings(deps.Pool, models.ModeLong)
	if err != nil {
		return nil, err
	}
	settings, err := rules.GetSettings(deps.Pool)
	if err != nil {
		return nil, err
	}
	profitable := false
	for _, h := range holdings {
		if p, ok := h.ProfitPct(); ok && p >= settings.LimitsLong.MinProfitPct {
			profitable = true
			break
		}
	}
	if !profitable {
		return nil, nil // nothing worth selling, so do not spend a call on it
	}
	table := llm.HoldingsTable(holdings, available, settings.Currency)
	wanted := fmt.Sprintf("%s (%s) at %.2f, %v units = %.2f %s",
		instrument.Symbol, instrument.Name, candidate.Entry, candidate.Qty, cost, settings.Currency)
	rendered, err := llm.RenderRotation(table, wanted)
	if err != nil {
		return nil, err
	}
	model, err := rules.ModelConfigFor(deps.Pool)
	if err != nil {
		return nil, err
	}
	calls, err := llm.DailyChatCalls(deps.Pool)
	if err != nil {
		return nil, err
	}
	if calls >= int64(deps.Runtime.DailyCap) {
		slog.Info("daily call cap reached — rotation not attempted")
		return nil, nil
	}
	trigger := fmt.Sprintf("rotation: %v units at %.2f costs %.2f, cash %.2f — looked for a profit to sell",
		candidate.Qty, candidate.Entry, cost, available)
	reply, err := llm.Chat(deps.Pool, &model, deps.Transport, llm.ChatRequest{
		ConversationID: fmt.Sprintf("rotate-%s-%d", instrument.Symbol, now.UnixMilli()),
		Round:          1,
		Prompt:         rendered.Text,
		PromptTemplate: rendered.Template,
		PromptHash:     rendered.Hash,
		Trigger:        &trigger,
		Purpose:        "rotate " + instrument.Symbol,
	})
	if err != nil {
		return nil, err
	}
	rotation, err := llm.ParseRotation(reply.Content)
	if err != nil {
		slog.Warn("rotation reply unreadable", "error", err)
		return nil, nil
	}
	if rotation.Pass {
		slog.Info("rotation declined", "why", rotation.Why)
		return nil, nil
	}
	if err := llm.ValidateRotation(rotation, holdings, available, settings.LimitsLong, models.ModeLong); err != nil {
		slog.Warn("rotation refused by the validator", "error", err)
		return nil, nil
	}
	swap := rotation.Swap
	sell, buy := swap.Sell, swap.Buy
	validUntil := tstamp.From(now.Add(18 * time.Hour))
	why := ""
	if sell.Why != nil {
		why = *sell.Why
	}
	var sellID string
	err = deps.Pool.QueryRow(
		`INSERT INTO signals (id, instrument_id, action, qty, entry, valid_until, reason_json,
            created_at, confidence, mode, kind, status)
         SELECT ?, id, 'SELL', ?, ?, ?, ?, ?, ?, 'long', 'rotation', 'pending'
         FROM instruments WHERE symbol = ? RETURNING id`,
		sell.Qty, sell.Price, validUntil,
		mustJSON(map[string]any{"reasons": []string{why}}),
		tstamp.From(now), sell.Confidence, ids.New(), sell.Symbol,
	).Scan(&sellID)
	if err != nil {
		return nil, err
	}
	var buyID string
	err = deps.Pool.QueryRow(
		`INSERT INTO signals (id, instrument_id, action, qty, entry, stop, target, valid_until,
            reason_json, created_at, confidence, mode, kind, status, pair_id)
         SELECT ?, id, 'BUY', ?, ?, ?, ?, ?, ?, ?, ?, 'long', 'rotation', 'pending', ?
         FROM instruments WHERE symbol = ? RETURNING id`,
		buy.Qty, buy.Price, buy.Stop, buy.Target, validUntil,
		mustJSON(map[string]any{
			"reasons": []string{}, "rationale": buy.Rationale, "paired_with": sell.Symbol,
		}),
		tstamp.From(now), buy.Confidence, sellID, ids.New(), buy.Symbol,
	).Scan(&buyID)
	if err != nil {
		return nil, err
	}
	return []string{sellID, buyID}, nil
}

// Pos is re-exported so callers can render the ledger without importing ledger directly.
