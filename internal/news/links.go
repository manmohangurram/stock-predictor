package news

import (
	"database/sql"

	"stock-predictor/internal/db/repo"
)

// Sources a link can have. Only an automatic one is ever replaced by a later read.
const (
	ByMatch = "match"
	ByModel = "model"
	ByUser  = "user"
)

// AddLink records that a story is about an instrument, keeping the source of the first one.
func AddLink(pool *sql.DB, newsID, instrumentID, by string) error {
	return repo.For(pool).NewsLinks.Add(newsID, instrumentID, by)
}

// RemoveLink forgets one link, whatever wrote it.
func RemoveLink(pool *sql.DB, newsID, instrumentID string) error {
	return repo.For(pool).NewsLinks.Remove(newsID, instrumentID)
}

// ReplaceLinks swaps the automatic links of one story for what a read answered, leaving the owner's
// own links alone. An empty list leaves the story unlinked.
func ReplaceLinks(pool *sql.DB, newsID string, instrumentIDs []string) error {
	return repo.For(pool).NewsLinks.Replace(newsID, instrumentIDs, ByUser, ByModel)
}

// InstrumentFor finds the tracked instrument a symbol names, inventing an inactive row when the
// symbol is quoted but nobody holds it.
func InstrumentFor(pool *sql.DB, symbol, name string) (string, error) {
	return repo.For(pool).NewsInstruments.EnsureStock(symbol, name)
}
