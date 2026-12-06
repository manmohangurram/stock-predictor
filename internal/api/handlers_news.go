package api

import (
	"database/sql"
	"net/http"
	"stock-predictor/internal/models"
	"stock-predictor/internal/news"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

type NewsLink struct {
	Symbol string `json:"symbol"`
	Name   string `json:"name"`
	InBook bool   `json:"in_book"`
}

type NewsRow struct {
	ID          string     `json:"id"`
	PublishedAt string     `json:"published_at"`
	Title       string     `json:"title"`
	Publisher   string     `json:"publisher"`
	URL         string     `json:"url"`
	Body        string     `json:"body"`
	Links       []NewsLink `json:"links"`
}

// The wire, newest first. Book and Watching filter on what a story is linked to, and the filtered
// total is what x-total-count carries.
func newsHandler(c *gin.Context, st *AppState) {
	limit := int64(40)
	if v, err := strconv.ParseInt(c.Query("limit"), 10, 64); err == nil && v > 0 {
		limit = v
	}
	if limit > 200 {
		limit = 200
	}
	offset := int64(0)
	if v, err := strconv.ParseInt(c.Query("offset"), 10, 64); err == nil && v > 0 {
		offset = v
	}

	filter := " AND 1 = 1"
	switch strings.ToLower(strings.TrimSpace(c.Query("filter"))) {
	case "book":
		filter = ` AND EXISTS (
            SELECT 1 FROM news_links l
              JOIN positions p ON p.instrument_id = l.instrument_id AND p.state <> 'closed'
             WHERE l.news_id = n.id)`
	case "watching":
		filter = ` AND EXISTS (
            SELECT 1 FROM news_links l
              JOIN instruments i ON i.id = l.instrument_id
              JOIN watchlist w ON w.symbol = i.symbol
             WHERE l.news_id = n.id)`
	}

	// The WHERE 1 = 1 anchor is load-bearing: without it the first clause lands in a JOIN's ON.
	var total int64
	if err := st.Pool.QueryRow("SELECT COUNT(*) FROM news n WHERE 1 = 1" + filter).Scan(&total); err != nil {
		respondErr(c, internalErr(err))
		return
	}
	rows, err := st.Pool.Query(
		`SELECT n.id, n.published_at, n.title, COALESCE(n.publisher, ''), n.url,
                COALESCE(n.body, '')
         FROM news n WHERE 1 = 1`+filter+`
         ORDER BY n.published_at DESC, n.id DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	out := []NewsRow{}
	ids := []string{}
	for rows.Next() {
		var r NewsRow
		if err := rows.Scan(&r.ID, &r.PublishedAt, &r.Title, &r.Publisher, &r.URL, &r.Body); err != nil {
			rows.Close()
			respondErr(c, internalErr(err))
			return
		}
		r.Links = []NewsLink{}
		out = append(out, r)
		ids = append(ids, r.ID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		respondErr(c, internalErr(err))
		return
	}

	links, err := linksFor(st.Pool, ids)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	for i := range out {
		if l, ok := links[out[i].ID]; ok {
			out[i].Links = l
		}
	}
	c.Header("x-total-count", strconv.FormatInt(total, 10))
	c.JSON(http.StatusOK, out)
}

// linksFor reads the chips for one page of stories in a single query.
func linksFor(pool *sql.DB, ids []string) (map[string][]NewsLink, error) {
	out := map[string][]NewsLink{}
	if len(ids) == 0 {
		return out, nil
	}
	place := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := pool.Query(
		`SELECT l.news_id, i.symbol, i.name,
                EXISTS (SELECT 1 FROM positions p
                         WHERE p.instrument_id = i.id AND p.state <> 'closed') AS in_book
         FROM news_links l JOIN instruments i ON i.id = l.instrument_id
         WHERE l.news_id IN (`+place+`)
         ORDER BY i.name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var newsID string
		var l NewsLink
		if err := rows.Scan(&newsID, &l.Symbol, &l.Name, &l.InBook); err != nil {
			return nil, err
		}
		out[newsID] = append(out[newsID], l)
	}
	return out, rows.Err()
}

// addNewsLink attaches a symbol the owner typed to a story. The instrument is created inactive when
// the exchange quotes it but nobody holds it, so the chip is a link, not a position.
func addNewsLink(c *gin.Context, st *AppState) {
	id := strings.TrimSpace(c.Param("id"))
	var body struct {
		Symbol string `json:"symbol"`
		Name   string `json:"name"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || strings.TrimSpace(body.Symbol) == "" {
		respondErr(c, badRequest("a symbol is required"))
		return
	}
	instrumentID, err := news.InstrumentFor(st.Pool, body.Symbol, body.Name)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	if err := news.AddLink(st.Pool, id, instrumentID, news.ByUser); err != nil {
		respondErr(c, internalErr(err))
		return
	}
	respondLinks(c, st, id)
}

func removeNewsLink(c *gin.Context, st *AppState) {
	id := strings.TrimSpace(c.Param("id"))
	symbol := models.NormalizeSymbol(c.Param("symbol"))
	var instrumentID string
	err := st.Pool.QueryRow("SELECT id FROM instruments WHERE symbol = ?", symbol).Scan(&instrumentID)
	if err != nil {
		respondErr(c, badRequest("no such instrument"))
		return
	}
	if err := news.RemoveLink(st.Pool, id, instrumentID); err != nil {
		respondErr(c, internalErr(err))
		return
	}
	respondLinks(c, st, id)
}

func respondLinks(c *gin.Context, st *AppState, newsID string) {
	links, err := linksFor(st.Pool, []string{newsID})
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	rows := links[newsID]
	if rows == nil {
		rows = []NewsLink{}
	}
	c.JSON(http.StatusOK, gin.H{"links": rows})
}
