package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"stock-predictor/internal/listing"
	"stock-predictor/internal/market"
	"stock-predictor/internal/rules"
	"stock-predictor/internal/watchlist"
)

func getWatchlist(c *gin.Context, st *AppState) {
	limit := int64(25)
	if raw := c.Query("limit"); raw != "" {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil {
			limit = v
		}
	}
	if limit < 1 {
		limit = 1
	}
	if limit > 200 {
		limit = 200
	}
	offset := int64(0)
	if raw := c.Query("offset"); raw != "" {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil && v > 0 {
			offset = v
		}
	}
	by := c.Query("by")
	if by != "model" && by != "user" {
		by = ""
	}
	rows, total, err := watchlist.Page(st.Pool, time.Now().UTC(), offset, limit, by)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	c.Header("x-total-count", strconv.FormatInt(total, 10))
	c.JSON(http.StatusOK, rows)
}

// watchSymbols is every watched name, for the search and the instrument page, which need membership
// and not a page.
func watchSymbols(c *gin.Context, st *AppState) {
	symbols, err := st.Repo.Watchlist.Symbols()
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	c.JSON(http.StatusOK, symbols)
}

func freshListings(c *gin.Context, st *AppState) {
	rows, err := listing.Fresh(st.Pool, time.Now().UTC())
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	c.JSON(http.StatusOK, rows)
}

func postWatchlist(c *gin.Context, st *AppState) {
	var body struct {
		Symbol string `json:"symbol"`
		Name   string `json:"name"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		respondErr(c, badRequest("invalid body"))
		return
	}
	now := time.Now().UTC()
	row, err := watchlist.Add(st.Pool, watchlist.Input{Symbol: body.Symbol, Name: body.Name},
		"user", now)
	switch {
	case errors.Is(err, watchlist.ErrActive):
		respondErr(c, &ApiError{Status: http.StatusConflict, Message: err.Error()})
		return
	case errors.Is(err, watchlist.ErrWatched):
		respondErr(c, &ApiError{Status: http.StatusConflict, Message: err.Error()})
		return
	case errors.Is(err, watchlist.ErrNotStock):
		respondErr(c, badRequest(err.Error()))
		return
	case err != nil:
		respondErr(c, internalErr(err))
		return
	}
	// A missed refresh is not a failed add: the next scan fills the tape in.
	if rt, err := rules.LoadRuntime(st.Pool); err == nil {
		refreshWatchBars(st, &rt, row.Symbol, now)
	}
	if fresh, err := watchlist.List(st.Pool, now); err == nil {
		for _, r := range fresh {
			if r.ID == row.ID {
				row = r
			}
		}
	}
	c.JSON(http.StatusOK, row)
}

func removeWatchlist(c *gin.Context, st *AppState) {
	if err := watchlist.Remove(st.Pool, c.Param("symbol")); err != nil {
		respondErr(c, badRequest(err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{"removed": true})
}

// refreshWatchBars stores a fresh daily series under the name's inactive instrument so the row's
// tape and the overview chart have something to draw.
func refreshWatchBars(st *AppState, rt *rules.Runtime, symbol string, now time.Time) {
	source, err := market.NewYahooSource(rt)
	if err != nil {
		return
	}
	bars, err := source.Bars(symbol)
	if err != nil || len(bars) == 0 {
		return
	}
	id, err := st.Repo.Instruments.IDBySymbolExact(symbol)
	if err != nil {
		return
	}
	if err := st.Repo.Bars.Upsert(id, bars); err != nil {
		return
	}
	_ = st.Repo.Watchlist.MarkRefreshed(symbol, now)
	closes := make([]float64, len(bars))
	for i, b := range bars {
		closes[i] = b.Close
	}
	_ = watchlist.SetMetrics(st.Pool, symbol, watchlist.MeasureMetrics(closes), now)
}
