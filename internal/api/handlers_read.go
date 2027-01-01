package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/ledger"
	"stock-predictor/internal/market"
	"stock-predictor/internal/models"
	"stock-predictor/internal/rules"
	"stock-predictor/internal/runs"
	"stock-predictor/internal/tape"
	"stock-predictor/internal/trades"
	"stock-predictor/internal/watchlist"
	"stock-predictor/internal/wire"
)

type SignalRow struct {
	ID            string   `json:"id"`
	Symbol        string   `json:"symbol"`
	Name          string   `json:"name"`
	Class         string   `json:"class"`
	Action        string   `json:"action"`
	Qty           *float64 `json:"qty"`
	Confidence    *string  `json:"confidence"`
	Entry         *float64 `json:"entry"`
	Stop          *float64 `json:"stop"`
	Target        *float64 `json:"target"`
	ValidUntil    *string  `json:"valid_until"`
	TimingNote    string   `json:"timing_note"`
	Reasons       []string `json:"reasons"`
	Rationale     *string  `json:"rationale"`
	CreatedAt     string   `json:"created_at"`
	Status        string   `json:"status"`
	StatusReason  *string  `json:"status_reason"`
	FilledQty     *float64 `json:"filled_qty"`
	FilledPrice   *float64 `json:"filled_price"`
	PlanID        *string  `json:"plan_id"`
	PlanRationale *string  `json:"plan_rationale"`
	PlanScope     *string  `json:"plan_scope"`
	Amount        *float64 `json:"amount"`
	// The purse this decision spends from; the queue mixes both when it shows "all".
	Mode string `json:"mode"`
	// Set when a model call wrote this decision; the rules-only ones carry none.
	ConversationID *string `json:"conversation_id"`
}

type Dashboard struct {
	Currency       string               `json:"currency"`
	Budget         float64              `json:"budget"`
	Committed      float64              `json:"committed"`
	Available      float64              `json:"available"`
	Realised       float64              `json:"realised"`
	Mode           string               `json:"mode"`
	CurrencyLocked bool                 `json:"currency_locked"`
	Positions      []ledger.PositionRow `json:"positions"`
	RecentTrades   []trades.Trade       `json:"recent_trades"`
}

func dashboardHandler(c *gin.Context, st *AppState) {
	mode, err := modeOf(c.Query("mode"))
	if err != nil {
		respondErr(c, err)
		return
	}
	settings, err2 := rules.GetSettings(st.Pool)
	if err2 != nil {
		respondErr(c, internalErr(err2))
		return
	}
	budget, err3 := rules.BudgetTotalIn(st.Pool, mode)
	if err3 != nil {
		respondErr(c, internalErr(err3))
		return
	}
	committed, err4 := rules.CommittedIn(st.Pool, mode)
	if err4 != nil {
		respondErr(c, internalErr(err4))
		return
	}
	positions, err5 := ledger.Positions(st.Pool, mode)
	if err5 != nil {
		respondErr(c, internalErr(err5))
		return
	}
	etag, err7 := dashboardETag(st, mode)
	if err7 != nil {
		respondErr(c, internalErr(err7))
		return
	}
	if c.GetHeader("If-None-Match") == etag {
		c.Header("ETag", etag)
		c.Status(http.StatusNotModified)
		return
	}
	recent, err8 := trades.History(st.Pool, nil, &mode, 5)
	if err8 != nil {
		respondErr(c, internalErr(err8))
		return
	}
	realised, err9 := trades.RealisedIn(st.Pool, mode)
	if err9 != nil {
		respondErr(c, internalErr(err9))
		return
	}
	c.Header("ETag", etag)
	c.JSON(http.StatusOK, Dashboard{
		Currency: settings.Currency, Budget: budget, Committed: committed,
		Available: budget - committed, Realised: realised, Mode: string(mode),
		CurrencyLocked: settings.CurrencyLocked, Positions: positions,
		RecentTrades: recent,
	})
}

func getSettings(c *gin.Context, st *AppState) {
	s, err := rules.GetSettings(st.Pool)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	c.JSON(http.StatusOK, s)
}

func putSettings(c *gin.Context, st *AppState) {
	var patch rules.SettingsPatch
	if err := c.ShouldBindJSON(&patch); err != nil {
		respondErr(c, badRequest("invalid body: "+err.Error()))
		return
	}
	if err := rules.SetSettings(st.Pool, patch); err != nil {
		if se, ok := err.(rules.SettingsError); ok {
			status := http.StatusBadRequest
			respondErr(c, &ApiError{Status: status, Message: se.Error()})
			return
		}
		respondErr(c, internalErr(err))
		return
	}
	slog.Info("settings updated")
	getSettings(c, st)
}

func testProxy(c *gin.Context, st *AppState) {
	rt, err := rules.LoadRuntime(st.Pool)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	if rt.Proxy == nil || *rt.Proxy == "" {
		respondErr(c, badRequest("no proxy configured"))
		return
	}
	client, cerr := httpxClientFor(&rt)
	if cerr != nil {
		respondErr(c, badRequest(cerr.Error()))
		return
	}
	started := time.Now()
	resp, rerr := client.Get("https://example.com/")
	millis := time.Since(started).Milliseconds()
	statusValue := 0
	errText := ""
	if rerr != nil {
		errText = rerr.Error()
	} else {
		statusValue = resp.StatusCode
		resp.Body.Close()
	}
	c.JSON(http.StatusOK, gin.H{
		"ok": rerr == nil, "status": statusValue, "millis": millis, "error": nullIfEmpty(errText),
	})
}

func nullIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

type InstrumentRow struct {
	ID              string   `json:"id"`
	Symbol          string   `json:"symbol"`
	Class           string   `json:"class"`
	Name            string   `json:"name"`
	Currency        string   `json:"currency"`
	TimingNote      string   `json:"timing_note"`
	TargetProfitPct *float64 `json:"target_profit_pct"`
	Active          bool     `json:"active"`
	Archived        bool     `json:"archived"`
}

type HeadlineRow struct {
	ID          string  `json:"id"`
	Title       string  `json:"title"`
	Publisher   *string `json:"publisher"`
	PublishedAt string  `json:"published_at"`
	URL         string  `json:"url"`
}

type BarPoint struct {
	Ts     string  `json:"ts"`
	Open   float64 `json:"open"`
	High   float64 `json:"high"`
	Low    float64 `json:"low"`
	Close  float64 `json:"close"`
	Volume int64   `json:"volume"`
}

type CheckRow struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	Detail string `json:"detail"`
}

type Analysis struct {
	Instrument InstrumentRow       `json:"instrument"`
	Trailing1Y *float64            `json:"trailing_1y"`
	Bars       []BarPoint          `json:"bars"`
	BarCount   int                 `json:"bar_count"`
	Indicators map[string]any      `json:"indicators"`
	Checks     []CheckRow          `json:"checks"`
	Position   *ledger.PositionRow `json:"position"`
	Headlines  []HeadlineRow       `json:"headlines"`
	Signals    []SignalRow         `json:"signals"`
	Trades     []trades.Trade      `json:"trades"`
	Weekend    *WeekendStat        `json:"weekend"`
	WireNote   string              `json:"wire_note"`
}

type WeekendStat struct {
	N           int     `json:"n"`
	Mean        float64 `json:"mean"`
	Up          float64 `json:"up"`
	Worst       float64 `json:"worst"`
	Significant bool    `json:"significant"`
}

func analysisHandler(c *gin.Context, st *AppState) {
	a, err := buildAnalysis(c, st, c.Param("symbol"), true)
	if err != nil {
		respondErr(c, err)
		return
	}
	c.JSON(http.StatusOK, a)
}

// The chart's ranges. A day or a week comes live from the exchange and is never stored; a month or
// more comes from the tiers — daily rows, then buckets. A custom window goes live at the interval
// its span deserves.
func chartHandler(c *gin.Context, st *AppState) {
	symbol := c.Param("symbol")
	if resolved, rerr := st.Repo.Instruments.Symbol(symbol); rerr == nil {
		symbol = resolved
	}
	id, class, err := st.Repo.Instruments.IDAndClassBySymbol(symbol)
	if err != nil {
		respondErr(c, notFound("no such instrument"))
		return
	}
	bars, resolution, err := chartSeries(st, id, symbol, class, c.DefaultQuery("range", "3m"),
		c.Query("from"), c.Query("to"))
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	if bars == nil {
		bars = []models.Bar{}
	}
	c.JSON(http.StatusOK, gin.H{"resolution": resolution, "bars": bars})
}

func chartSeries(st *AppState, id, symbol, class, rng, from, to string) ([]models.Bar, string, error) {
	stored := func(resolution string, limit int) ([]models.Bar, string, error) {
		bars, err := st.Repo.Bars.ChartSeries(id, resolution, limit)
		return bars, resolution, err
	}
	switch rng {
	case "1d":
		bars, err := liveBars(st, symbol, "15m", "7d", time.Time{}, time.Time{})
		return models.LastSession(bars), "15m", err
	case "1w":
		bars, err := liveBars(st, symbol, "60m", "5d", time.Time{}, time.Time{})
		return bars, "60m", err
	case "1m":
		return stored("daily", 30)
	case "3m":
		return stored("daily", models.DailyFloor)
	case "6m":
		if bars, err := st.Repo.Bars.ChartSeries(id, "bucket", 12); err == nil && len(bars) > 0 {
			return bars, "bucket", nil
		}
		return stored("daily", models.DailyFloor)
	case "1y":
		if bars, err := st.Repo.Bars.ChartSeries(id, "bucket", models.BucketKeep); err == nil && len(bars) > 0 {
			return bars, "bucket", nil
		}
		return stored("daily", models.DailyFloor)
	}
	start, startErr := time.Parse("2006-01-02", from)
	end, endErr := time.Parse("2006-01-02", to)
	if startErr != nil || endErr != nil || !end.After(start) {
		return nil, "", fmt.Errorf("chart: a custom range needs from and to as YYYY-MM-DD")
	}
	interval := customInterval(end.Sub(start), class == "mutual_fund")
	bars, err := liveBars(st, symbol, interval, "1d", start, end.Add(24*time.Hour))
	return bars, interval, err
}

// A fund publishes one NAV a day, so a short custom window still asks for daily bars.
func customInterval(span time.Duration, fund bool) string {
	switch {
	case fund:
		return "1d"
	case span <= 48*time.Hour:
		return "15m"
	case span <= 14*24*time.Hour:
		return "60m"
	}
	return "1d"
}

func liveBars(st *AppState, symbol, interval, span string, from, to time.Time) ([]models.Bar, error) {
	rt, err := rules.LoadRuntime(st.Pool)
	if err != nil {
		return nil, err
	}
	source, err := market.NewYahooSource(&rt)
	if err != nil {
		return nil, err
	}
	if from.IsZero() {
		return source.Intraday(symbol, interval, span)
	}
	return source.Between(symbol, interval, from, to)
}

func instrumentDetail(c *gin.Context, st *AppState) {
	a, err := buildAnalysis(c, st, c.Param("symbol"), false)
	if err != nil {
		respondErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"instrument": a.Instrument, "headlines": a.Headlines, "signals": a.Signals,
	})
}

func buildAnalysis(c *gin.Context, st *AppState, symbol string, full bool) (*Analysis, error) {
	if resolved, rerr := st.Repo.Instruments.Symbol(symbol); rerr == nil {
		symbol = resolved
	}
	detail, err := st.Repo.Instruments.DetailBySymbol(symbol)
	if err == sql.ErrNoRows {
		if watchlist.EnsureInstrument(st.Pool, symbol) == nil {
			detail, err = st.Repo.Instruments.DetailBySymbol(symbol)
		}
	}
	if err == sql.ErrNoRows {
		return nil, notFound("no instrument " + symbol)
	}
	if err != nil {
		return nil, internalErr(err)
	}
	inst := InstrumentRow{
		ID: detail.ID, Symbol: detail.Symbol, Class: detail.Class, Name: detail.Name,
		Currency: detail.Currency,
	}
	class, _ := models.ParseAssetClass(inst.Class)
	inst.TimingNote = class.TimingNote()
	// active is the book's flag; archived_at is the record of an archive. A watched name has an
	// inactive instrument with no archive date, and is neither in the book nor archived.
	inst.Active = detail.Active != 0
	inst.Archived = detail.Archived.Valid
	if detail.TargetProfit.Valid {
		inst.TargetProfitPct = &detail.TargetProfit.Float64
	}

	bars, err := loadBarsFor(st, inst.ID, 400)
	if err != nil {
		return nil, internalErr(err)
	}
	headlines, err := loadHeadlines(st, inst.ID, 10)
	if err != nil {
		return nil, internalErr(err)
	}
	storedSignals, err := st.Repo.Signals.ForInstrument(inst.ID, 100)
	if err != nil {
		return nil, internalErr(err)
	}
	allSignals := signalRows(storedSignals)
	position, err := ledger.OpenPositionFor(st.Pool, symbol)
	if err != nil {
		return nil, internalErr(err)
	}
	out := &Analysis{
		Instrument: inst, Headlines: headlines, Signals: allSignals, Position: position,
		Bars: []BarPoint{}, Checks: []CheckRow{}, BarCount: len(bars),
	}
	if note, ok := wire.Note(st.Pool, symbol); ok {
		out.WireNote = note
	}
	if !full {
		return out, nil
	}
	out.Trailing1Y = trailingReturn(bars, 365)
	ind, indErr := rules.ComputeIndicators(bars)
	if daily, buckets, berr := st.Repo.Bars.DailyWithBuckets(inst.ID, rules.DailyFloor, rules.BucketKeep); berr == nil && len(buckets) > 0 {
		if from, ferr := rules.ComputeIndicatorsFrom(daily, buckets); ferr == nil {
			ind, indErr = from, nil
		}
	}
	if s, significant := tape.WeekendEffect(bars); s.N > 0 {
		out.Weekend = &WeekendStat{N: s.N, Mean: s.Mean, Up: s.Up, Worst: s.Worst, Significant: significant}
	}
	if indErr == nil {
		out.Indicators = map[string]any{
			"bars":  ind.Bars,
			"sma50": ind.SMA50, "sma200": ind.SMA200, "rsi14": ind.RSI14,
			"atr14": ind.ATR14, "high52": ind.High52, "low52": ind.Low52,
		}
		var modelPos *models.Position
		if position != nil {
			modelPos = &models.Position{
				ID: position.ID, InstrumentID: inst.ID, Qty: position.Qty,
				AvgCost: position.AvgCost, Stop: position.Stop, Target: position.Target,
				State: position.State,
			}
		}
		available, aerr := rules.Available(st.Pool)
		if aerr != nil {
			return nil, internalErr(aerr)
		}
		checks := rules.Diagnose(rules.CandidateInput{
			Instrument: &models.Instrument{
				ID: inst.ID, Symbol: inst.Symbol, Class: class, Name: inst.Name,
				Currency: inst.Currency, Active: true,
			},
			Bars: bars, Ind: &ind, Position: modelPos, AvailableCash: available,
			Cfg: rules.DefaultRuleConfig(),
		})
		for _, ch := range checks {
			out.Checks = append(out.Checks, CheckRow{Name: ch.Name, Passed: ch.Passed, Detail: ch.Detail})
		}
	} else {
		out.Checks = append(out.Checks, CheckRow{
			Name: "price data", Passed: false,
			Detail: fmt.Sprintf("%d stored bars — the rules need %d", len(bars), rules.MinBars),
		})
	}
	start := len(bars) - 120
	if start < 0 {
		start = 0
	}
	for _, b := range bars[start:] {
		out.Bars = append(out.Bars, BarPoint{
			Ts: b.Ts, Open: b.Open, High: b.High, Low: b.Low, Close: b.Close, Volume: b.Volume,
		})
	}
	tradeRows, err := trades.History(st.Pool, &inst.ID, nil, 200)
	if err != nil {
		return nil, internalErr(err)
	}
	out.Trades = tradeRows
	return out, nil
}

func trailingReturn(bars []models.Bar, days int) *float64 {
	if len(bars) < 2 {
		return nil
	}
	last, err := time.Parse(time.RFC3339, bars[len(bars)-1].Ts)
	if err != nil {
		return nil
	}
	cutoff := last.AddDate(0, 0, -days)
	var base *models.Bar
	for i := range bars {
		if ts, err := time.Parse(time.RFC3339, bars[i].Ts); err == nil && !ts.Before(cutoff) {
			base = &bars[i]
			break
		}
	}
	if base == nil || base.Close <= 0 {
		return nil
	}
	value := (bars[len(bars)-1].Close - base.Close) / base.Close * 100
	return &value
}

func loadBarsFor(st *AppState, instrumentID string, limit int) ([]models.Bar, error) {
	return st.Repo.Bars.Stored(instrumentID, limit)
}

func loadHeadlines(st *AppState, instrumentID string, limit int) ([]HeadlineRow, error) {
	stored, err := st.Repo.News.Headlines(instrumentID, limit)
	if err != nil {
		return nil, err
	}
	out := []HeadlineRow{}
	for _, h := range stored {
		row := HeadlineRow{ID: h.ID, Title: h.Title, PublishedAt: h.PublishedAt, URL: h.URL}
		if h.Publisher.Valid {
			publisher := h.Publisher.String
			row.Publisher = &publisher
		}
		out = append(out, row)
	}
	return out, nil
}

// A page of the queue, in creation order, starting below the cursor. The id is the tiebreak inside
// one instant, so a plan whose legs share a timestamp still pages deterministically. inclusive
// starts the page at the cursor row itself, which is how a link opens one suggestion.
func loadSignalPage(st *AppState, mode models.Mode, status, cursorAt, cursorID string, inclusive bool, limit int) ([]SignalRow, error) {
	var stored []repo.QueueSignal
	var err error
	if inclusive {
		stored, err = st.Repo.Signals.PageFrom(mode, status, cursorAt, cursorID, limit)
	} else {
		stored, err = st.Repo.Signals.Page(mode, status, cursorAt, cursorID, limit)
	}
	if err != nil {
		return nil, internalErr(err)
	}
	return signalRows(stored), nil
}

func signalRows(stored []repo.QueueSignal) []SignalRow {
	out := []SignalRow{}
	for _, q := range stored {
		class, _ := models.ParseAssetClass(q.Class)
		reason := map[string]any{}
		if q.ReasonJSON.Valid {
			_ = json.Unmarshal([]byte(q.ReasonJSON.String), &reason)
		}
		r := SignalRow{
			ID: q.ID, Symbol: q.Symbol, Name: q.Name, Class: string(class), Action: q.Action,
			TimingNote: class.TimingNote(), CreatedAt: q.CreatedAt, Status: q.Status, Mode: q.Mode,
		}
		if q.Qty.Valid {
			r.Qty = &q.Qty.Float64
		}
		if q.Entry.Valid {
			r.Entry = &q.Entry.Float64
		}
		if q.Stop.Valid {
			r.Stop = &q.Stop.Float64
		}
		if q.Target.Valid {
			r.Target = &q.Target.Float64
		}
		if q.FilledQty.Valid {
			r.FilledQty = &q.FilledQty.Float64
		}
		if q.FilledPrice.Valid {
			r.FilledPrice = &q.FilledPrice.Float64
		}
		if q.Confidence.Valid {
			r.Confidence = &q.Confidence.String
		}
		if q.ValidUntil.Valid {
			r.ValidUntil = &q.ValidUntil.String
		}
		if q.StatusReason.Valid {
			r.StatusReason = &q.StatusReason.String
		}
		if q.PlanID.Valid {
			r.PlanID = &q.PlanID.String
		}
		if q.ConversationID.Valid {
			r.ConversationID = &q.ConversationID.String
		}
		r.Reasons = []string{}
		if list, ok := reason["reasons"].([]any); ok {
			for _, v := range list {
				if s, ok := v.(string); ok {
					r.Reasons = append(r.Reasons, s)
				}
			}
		}
		if detail, ok := reason["detail"].(string); ok {
			r.Reasons = append(r.Reasons, detail)
		}
		if blocked, ok := reason["blocked"].(string); ok {
			cost, hasCost := reason["cost"].(float64)
			available, hasAvail := reason["available"].(float64)
			if hasCost && hasAvail {
				short := cost - available
				if short < 0 {
					short = 0
				}
				r.Reasons = append(r.Reasons, fmt.Sprintf(
					"%s: cost %.2f, available %.2f — short by %.2f", blocked, cost, available, short))
			}
		}
		if v, ok := reason["rationale"].(string); ok {
			r.Rationale = &v
		}
		if v, ok := reason["plan_rationale"].(string); ok {
			r.PlanRationale = &v
		}
		if v, ok := reason["scope"].(string); ok {
			r.PlanScope = &v
		}
		if v, ok := reason["amount"].(float64); ok {
			r.Amount = &v
		}
		out = append(out, r)
	}
	return out
}

// A page of the queue plus everything the page needs to draw it in one answer: the status counts
// behind the tabs, each purse's free cash, and what the pending queue would cost.
type DecisionPage struct {
	Rows       []SignalRow        `json:"rows"`
	Counts     map[string]int64   `json:"counts"`
	Available  map[string]float64 `json:"available"`
	Needed     float64            `json:"needed"`
	NextCursor *string            `json:"next_cursor"`
	Pause      rules.PauseWindow  `json:"pause"`
}

// The queue: the same rows the dashboard used to carry, on its own endpoint so a status filter
// and a cursor are questions it can answer. The empty mode means both purses.
func decisionsHandler(c *gin.Context, st *AppState) {
	raw := strings.ToLower(strings.TrimSpace(c.Query("mode")))
	if raw != "" && raw != "all" && raw != "long" && raw != "trade" {
		respondErr(c, badRequest(fmt.Sprintf("mode must be all, long or trade, got %q", raw)))
		return
	}
	mode := models.Mode("all")
	if raw == "long" || raw == "trade" {
		mode = models.Mode(raw)
	}
	status := strings.ToLower(strings.TrimSpace(c.DefaultQuery("status", "pending")))
	switch status {
	case "pending", "approved", "rejected", "all", "everything":
	default:
		respondErr(c, badRequest(fmt.Sprintf("status must be pending, approved, rejected or all, got %q", status)))
		return
	}
	limit := 25
	if v, err := strconvParse(c.Query("limit")); c.Query("limit") != "" && err == nil {
		if v < 1 {
			v = 1
		}
		if v > 100 {
			v = 100
		}
		limit = int(v)
	}
	cursorAt, cursorID := "", ""
	if raw := c.Query("cursor"); raw != "" {
		parts := strings.SplitN(raw, "|", 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			respondErr(c, badRequest("cursor must be created_at|id"))
			return
		}
		cursorAt, cursorID = parts[0], parts[1]
	}

	focus := strings.TrimSpace(c.Query("focus"))
	inclusive := false
	if cursorAt == "" && focus != "" {
		anchor, err := st.Repo.Signals.Anchor(focus)
		if err == sql.ErrNoRows {
			respondErr(c, notFound("no suggestion "+focus))
			return
		}
		if err != nil {
			respondErr(c, internalErr(err))
			return
		}
		cursorAt, cursorID, inclusive = anchor.CreatedAt, anchor.ID, true
	}

	etag, err := decisionsETag(st, mode, status, focus, cursorAt, cursorID, inclusive, limit)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	if c.GetHeader("If-None-Match") == etag {
		c.Header("ETag", etag)
		c.Status(http.StatusNotModified)
		return
	}

	rows, err := loadSignalPage(st, mode, status, cursorAt, cursorID, inclusive, limit+1)
	if err != nil {
		respondErr(c, err)
		return
	}
	var next *string
	if len(rows) > limit {
		keep := limit
		// A plan's legs are one decision. A cut through them would show half a plan here and the
		// other half on the next page, so the whole plan moves to the next page instead.
		if extra := rows[limit]; extra.PlanID != nil {
			for keep > 0 {
				last := rows[keep-1]
				if last.PlanID == nil || *last.PlanID != *extra.PlanID {
					break
				}
				keep--
			}
		}
		if keep == 0 {
			keep = limit
		}
		rows = rows[:keep]
		last := rows[keep-1]
		cur := last.CreatedAt + "|" + last.ID
		next = &cur
	}
	counts, err := decisionCounts(st, mode)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	needed, err := pendingNeeded(st, mode)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	available, err := purses(st.Pool)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	pause, err := rules.PauseFor(st.Pool, time.Now())
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	c.Header("ETag", etag)
	c.JSON(http.StatusOK, DecisionPage{
		Rows: rows, Counts: counts, Available: available, Needed: needed,
		NextCursor: next, Pause: pause,
	})
}

// The status counts behind the tabs, for the purse filter the page is on.
func decisionCounts(st *AppState, mode models.Mode) (map[string]int64, error) {
	counts, err := st.Repo.Signals.Counts(mode)
	if err != nil {
		return nil, err
	}
	return map[string]int64{
		"pending": counts.Pending, "approved": counts.Approved, "rejected": counts.Rejected,
	}, nil
}

// What the pending queue would take out of its purse: each decision is one group, and its own
// sells pay for its own buys before the purse is touched.
func pendingNeeded(st *AppState, mode models.Mode) (float64, error) {
	return st.Repo.Signals.PendingNeeded(mode)
}

func purses(pool *sql.DB) (map[string]float64, error) {
	stock, err := rules.AvailableIn(pool, models.ModeLong)
	if err != nil {
		return nil, err
	}
	trade, err := rules.AvailableIn(pool, models.ModeTrade)
	if err != nil {
		return nil, err
	}
	fund, err := rules.AvailableMF(pool)
	if err != nil {
		return nil, err
	}
	return map[string]float64{"stock": stock, "trade": trade, "fund": fund}, nil
}

type ArchivedRow struct {
	ID          string  `json:"id"`
	Symbol      string  `json:"symbol"`
	Name        string  `json:"name"`
	Class       string  `json:"class"`
	Fills       int64   `json:"fills"`
	Decisions   int64   `json:"decisions"`
	LastFill    *string `json:"last_fill"`
	Realised    float64 `json:"realised"`
	NetInvested float64 `json:"net_invested"`
}

func archivedInstruments(c *gin.Context, st *AppState) {
	stored, err := st.Repo.Instruments.Archived()
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	out := []ArchivedRow{}
	for _, a := range stored {
		r := ArchivedRow{
			ID: a.ID, Symbol: a.Symbol, Name: a.Name, Class: a.Class, Fills: a.Fills,
			Decisions: a.Decisions, Realised: a.Realised, NetInvested: a.NetInvested,
		}
		if a.LastFill.Valid {
			last := a.LastFill.String
			r.LastFill = &last
		}
		out = append(out, r)
	}
	c.JSON(http.StatusOK, out)
}

func allTrades(c *gin.Context, st *AppState) {
	rows, err := trades.History(st.Pool, nil, nil, 200)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	c.JSON(http.StatusOK, rows)
}

func instrumentTrades(c *gin.Context, st *AppState) {
	id, err := instrumentIDBySymbol(st, c.Param("symbol"))
	if err != nil {
		respondErr(c, err)
		return
	}
	rows, err2 := trades.History(st.Pool, &id, nil, 200)
	if err2 != nil {
		respondErr(c, internalErr(err2))
		return
	}
	c.JSON(http.StatusOK, rows)
}

func listRuns(c *gin.Context, st *AppState) {
	limit := int64(50)
	if raw := c.Query("limit"); raw != "" {
		if v, err := strconvParse(raw); err == nil {
			if v < 1 {
				v = 1
			}
			if v > 200 {
				v = 200
			}
			limit = v
		}
	}
	var rows []runs.Run
	var err error
	if c.Query("latest") == "true" {
		rows, err = runs.LatestByPrompt(st.Pool)
	} else {
		var prompt *string
		if raw := strings.TrimSpace(c.Query("prompt")); raw != "" {
			if _, ok := runs.ParsePrompt(raw); !ok {
				respondErr(c, badRequest("unknown prompt "+raw))
				return
			}
			prompt = &raw
		}
		rows, err = runs.Recent(st.Pool, prompt, limit)
	}
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	running, err := runs.Running(st.Pool)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	today, err := runs.TodayCount(st.Pool)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	c.JSON(http.StatusOK, gin.H{"runs": rows, "running": running, "runs_today": today})
}

func strconvParse(raw string) (int64, error) {
	var v int64
	_, err := fmt.Sscanf(strings.TrimSpace(raw), "%d", &v)
	return v, err
}
