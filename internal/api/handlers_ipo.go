package api

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"stock-predictor/internal/ipo"
	"stock-predictor/internal/rules"
	"stock-predictor/internal/runs"
	"stock-predictor/internal/schedule"
)

// The page is told what the server already computed: the IST day, whether an outcome is due, and
// when the cached list last moved. A page that re-derives any of those can disagree with the server.
type ipoView struct {
	ipo.Row
	Due bool `json:"due"`
}

func listIPOs(c *gin.Context, st *AppState) {
	rows, err := ipo.List(st.Pool)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	now := time.Now().UTC()
	today := schedule.ISTDay(now)
	out := make([]ipoView, 0, len(rows))
	for _, r := range rows {
		out = append(out, ipoView{Row: r, Due: ipo.OutcomeDue(r, today)})
	}
	c.JSON(http.StatusOK, gin.H{
		"rows":      out,
		"today":     today,
		"synced_at": syncedAt(st.Pool),
	})
}

func addIPO(c *gin.Context, st *AppState) {
	var in ipo.Input
	if err := c.ShouldBindJSON(&in); err != nil {
		respondErr(c, badRequest("invalid body"))
		return
	}
	row, err := ipo.Save(st.Pool, "", in, time.Now().UTC())
	if err != nil {
		respondErr(c, ipoErr(err))
		return
	}
	c.JSON(http.StatusOK, ipoView{Row: row})
}

func patchIPO(c *gin.Context, st *AppState) {
	var body struct {
		Outcome      *string  `json:"outcome"`
		AllottedQty  *float64 `json:"allotted_qty"`
		Symbol       *string  `json:"symbol"`
		Name         *string  `json:"name"`
		PriceLow     *float64 `json:"price_low"`
		PriceHigh    *float64 `json:"price_high"`
		Lot          *float64 `json:"lot"`
		AppliedQty   *float64 `json:"applied_qty"`
		AppliedPrice *float64 `json:"applied_price"`
		OpensAt      *string  `json:"opens_at"`
		ClosesAt     *string  `json:"closes_at"`
		AllotsAt     *string  `json:"allots_at"`
		ListsAt      *string  `json:"lists_at"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		respondErr(c, badRequest("invalid body"))
		return
	}
	name := c.Param("name")
	now := time.Now().UTC()
	row, err := ipo.Get(st.Pool, name)
	if err != nil {
		respondErr(c, ipoErr(err))
		return
	}
	if body.Outcome != nil {
		qty := 0.0
		if body.AllottedQty != nil {
			qty = *body.AllottedQty
		}
		row, err = ipo.Mark(st.Pool, name, strings.ToLower(strings.TrimSpace(*body.Outcome)), qty, now)
		if err != nil {
			respondErr(c, ipoErr(err))
			return
		}
		c.JSON(http.StatusOK, ipoView{Row: row})
		return
	}
	// Every other field is a plain edit, so the body is read onto the row as it stands.
	in := ipo.Input{
		Name:         row.Name,
		AppliedQty:   row.AppliedQty,
		PriceLow:     row.PriceLow,
		PriceHigh:    row.PriceHigh,
		Lot:          row.Lot,
		AppliedPrice: row.AppliedPrice,
	}
	if row.Symbol != nil {
		in.Symbol = *row.Symbol
	}
	if row.OpensAt != nil {
		in.OpensAt = *row.OpensAt
	}
	if row.ClosesAt != nil {
		in.ClosesAt = *row.ClosesAt
	}
	if row.AllotsAt != nil {
		in.AllotsAt = *row.AllotsAt
	}
	in.ListsAt = row.ListsAt
	if body.Symbol != nil {
		in.Symbol = *body.Symbol
	}
	if body.Name != nil {
		in.Name = *body.Name
	}
	if body.PriceLow != nil {
		in.PriceLow = body.PriceLow
	}
	if body.PriceHigh != nil {
		in.PriceHigh = body.PriceHigh
	}
	if body.Lot != nil {
		in.Lot = body.Lot
	}
	if body.AppliedQty != nil {
		in.AppliedQty = *body.AppliedQty
	}
	if body.AppliedPrice != nil {
		in.AppliedPrice = body.AppliedPrice
	}
	if body.OpensAt != nil {
		in.OpensAt = *body.OpensAt
	}
	if body.ClosesAt != nil {
		in.ClosesAt = *body.ClosesAt
	}
	if body.AllotsAt != nil {
		in.AllotsAt = *body.AllotsAt
	}
	if body.ListsAt != nil {
		in.ListsAt = *body.ListsAt
	}
	row, err = ipo.Save(st.Pool, name, in, now)
	if err != nil {
		respondErr(c, ipoErr(err))
		return
	}
	c.JSON(http.StatusOK, ipoView{Row: row})
}

func removeIPO(c *gin.Context, st *AppState) {
	if err := ipo.Remove(st.Pool, c.Param("name")); err != nil {
		respondErr(c, ipoErr(err))
		return
	}
	c.Status(http.StatusNoContent)
}

// lookupIPO answers from the local copy of NSE's list. No network, ever: a search that waits on the
// exchange is a search nobody uses twice.
func lookupIPO(c *gin.Context, st *AppState) {
	hits, err := ipo.Lookup(st.Pool, c.Query("q"), 8)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	c.JSON(http.StatusOK, gin.H{"hits": hits})
}

// sheetIPO fetches the bid lot for one chosen candidate. One request per issue added, never per
// search.
func sheetIPO(c *gin.Context, st *AppState) {
	var body struct {
		Symbol string `json:"symbol"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || strings.TrimSpace(body.Symbol) == "" {
		respondErr(c, badRequest("a symbol is required"))
		return
	}
	rt, err := rules.LoadRuntime(st.Pool)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	sheet, err := ipo.Sheet(&rt, strings.TrimSpace(body.Symbol))
	if err != nil {
		respondErr(c, badRequest(err.Error()))
		return
	}
	c.JSON(http.StatusOK, sheet)
}

// syncIPO runs the daily pull by hand, through the loop that owns the clients.
func syncIPO(c *gin.Context, st *AppState) {
	if st.Manual == nil {
		respondErr(c, badRequest("this server is not running its poll loop, so nothing can be started"))
		return
	}
	id, err := runs.Start(st.Pool, runs.IPO, runs.TriggerManual, nil)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	select {
	case st.Manual <- ManualRequest{RunID: id, Cmd: runs.Manual{Kind: runs.ManualIPO}}:
	default:
		_ = runs.Fail(st.Pool, id, "the poll loop is not listening")
		respondErr(c, badRequest("the poll loop is not listening"))
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id, "status": "running"})
}

func ipoErr(err error) error {
	switch {
	case errors.Is(err, ipo.ErrRouted):
		return &ApiError{Status: http.StatusConflict, Message: err.Error()}
	case errors.Is(err, ipo.ErrNotFound), errors.Is(err, sql.ErrNoRows):
		return notFound("no such issue")
	case errors.Is(err, ipo.ErrNoSymbol), errors.Is(err, ipo.ErrNoApply),
		errors.Is(err, ipo.ErrNoPrice), errors.Is(err, ipo.ErrBadOutcome):
		return badRequest(err.Error())
	}
	return badRequest(err.Error())
}

func syncedAt(pool *sql.DB) string {
	var at sql.NullString
	_ = pool.QueryRow("SELECT MAX(synced_at) FROM nse_ipos").Scan(&at)
	if !at.Valid {
		return ""
	}
	return at.String
}
