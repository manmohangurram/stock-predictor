package api

import (
	"database/sql"
	"net/http"
	"stock-predictor/internal/db/repo"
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

	filter := strings.ToLower(strings.TrimSpace(c.Query("filter")))
	stories, total, err := repo.NewNewsStories(st.Pool).Page(filter, limit, offset)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	out := []NewsRow{}
	ids := []string{}
	for _, story := range stories {
		out = append(out, NewsRow{
			ID: story.ID, PublishedAt: story.PublishedAt, Title: story.Title,
			Publisher: story.Publisher, URL: story.URL, Body: story.Body, Links: []NewsLink{},
		})
		ids = append(ids, story.ID)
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
	chips, err := repo.NewNewsLinks(pool).Chips(ids)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]NewsLink, len(chips))
	for newsID, list := range chips {
		links := make([]NewsLink, len(list))
		for i, chip := range list {
			links[i] = NewsLink{Symbol: chip.Symbol, Name: chip.Name, InBook: chip.InBook}
		}
		out[newsID] = links
	}
	return out, nil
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
	instrumentID, err := repo.NewInstruments(st.Pool).IDBySymbolExact(symbol)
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
