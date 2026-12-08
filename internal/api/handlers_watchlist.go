package api

import (
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/market"
	"stock-predictor/internal/rules"
	"stock-predictor/internal/watchlist"
)

func getWatchlist(c *gin.Context, st *AppState) {
	rows, err := watchlist.List(st.Pool)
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
		Class  string `json:"class"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		respondErr(c, badRequest("invalid body"))
		return
	}
	row, err := watchlist.Add(st.Pool,
		watchlist.Input{Symbol: body.Symbol, Name: body.Name, Class: body.Class},
		"user", time.Now().UTC())
	switch {
	case errors.Is(err, watchlist.ErrActive):
		respondErr(c, &ApiError{Status: http.StatusConflict, Message: err.Error()})
		return
	case errors.Is(err, watchlist.ErrWatched):
		respondErr(c, &ApiError{Status: http.StatusConflict, Message: err.Error()})
		return
	case err != nil:
		respondErr(c, internalErr(err))
		return
	}
	// A missed refresh is not a failed add: the next scan fills the tape in.
	if rt, err := rules.LoadRuntime(st.Pool); err == nil {
		refreshWatchBars(st.Pool, &rt, row.Symbol)
	}
	if fresh, err := watchlist.List(st.Pool); err == nil {
		for _, r := range fresh {
			if r.ID == row.ID {
				row = r
			}
		}
	}
	c.JSON(http.StatusOK, row)
}

func removeWatchlist(c *gin.Context, st *AppState) {
	if err := watchlist.Remove(st.Pool, c.Param("id")); err != nil {
		respondErr(c, badRequest(err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{"removed": true})
}

// refreshWatchBars stores a fresh daily series under the name's inactive instrument so the row's
// tape and the overview chart have something to draw.
func refreshWatchBars(pool *sql.DB, rt *rules.Runtime, symbol string) {
	source, err := market.NewYahooSource(rt)
	if err != nil {
		return
	}
	bars, err := source.Bars(symbol)
	if err != nil || len(bars) == 0 {
		return
	}
	var id string
	if err := pool.QueryRow("SELECT id FROM instruments WHERE symbol = ?", symbol).Scan(&id); err != nil {
		return
	}
	if err := repo.NewBars(pool).Upsert(id, bars); err != nil {
		return
	}
	_ = watchlist.RefreshMetrics(pool, symbol)
}
