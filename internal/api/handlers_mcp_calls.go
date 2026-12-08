package api

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"stock-predictor/internal/db/repo"
)

// The MCP tool calls: what an assistant asked the book to do, and how it went. The table keeps the
// newest 500 and the prune below deletes the rest, so it cannot grow without bound.

const mcpCallKeep = 500

type mcpCallRow struct {
	ID       string  `json:"id"`
	TS       string  `json:"ts"`
	KeyName  string  `json:"key_name"`
	KeyID    string  `json:"key_id"`
	Prefix   string  `json:"prefix"`
	Tool     string  `json:"tool"`
	ArgsJSON string  `json:"args_json"`
	Status   string  `json:"status"`
	Error    *string `json:"error"`
	Millis   int64   `json:"ms"`
}

func mcpCalls(c *gin.Context, st *AppState) {
	limit := 200
	if raw := c.Query("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			limit = n
		}
	}
	if limit < 1 {
		limit = 1
	}
	if limit > mcpCallKeep {
		limit = mcpCallKeep
	}
	calls := repo.NewMcpCalls(st.Pool)
	if err := calls.Prune(mcpCallKeep - 1); err != nil {
		respondErr(c, internalErr(err))
		return
	}
	stored, err := calls.List(limit)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	out := []mcpCallRow{}
	for _, r := range stored {
		row := mcpCallRow{
			ID: r.ID, TS: r.TS, KeyID: r.KeyID, KeyName: r.KeyName, Prefix: r.Prefix,
			Tool: r.Tool, ArgsJSON: r.ArgsJSON, Status: r.Status, Millis: r.Millis,
		}
		if r.Error.Valid {
			text := r.Error.String
			row.Error = &text
		}
		out = append(out, row)
	}
	c.JSON(http.StatusOK, gin.H{"calls": out})
}
