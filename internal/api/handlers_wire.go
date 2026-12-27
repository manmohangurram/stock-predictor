package api

import (
	"time"

	"github.com/gin-gonic/gin"

	"stock-predictor/internal/wire"
)

// The latest read and the low-confidence names waiting for an answer.
func wireView(c *gin.Context, st *AppState) {
	read, err := wire.LatestRead(st.Pool)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	suggestions, err := wire.PendingSuggestions(st.Pool, time.Now().UTC())
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	var latest any = read
	if read.Day == "" {
		latest = nil
	}
	c.JSON(200, gin.H{"read": latest, "suggestions": suggestions})
}

func approveWireSuggestion(c *gin.Context, st *AppState) {
	if err := wire.ApproveSuggestion(st.Pool, c.Param("id"), time.Now().UTC()); err != nil {
		respondErr(c, badRequest(err.Error()))
		return
	}
	wireView(c, st)
}

func rejectWireSuggestion(c *gin.Context, st *AppState) {
	if err := wire.RejectSuggestion(st.Pool, c.Param("id"), time.Now().UTC()); err != nil {
		respondErr(c, badRequest(err.Error()))
		return
	}
	wireView(c, st)
}
