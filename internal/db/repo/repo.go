// Package repo is the one place SQL lives: a struct per table family, a method per query, and
// every value a query needs arrives as an argument.
package repo

import "database/sql"

type Repos struct {
	News        *News
	Instruments *Instruments
	Settings    *Settings
	Candidates  *Candidates
	Bars        *Bars
}

func New(pool *sql.DB) *Repos {
	return &Repos{
		News:        NewNews(pool),
		Instruments: NewInstruments(pool),
		Settings:    NewSettings(pool),
		Candidates:  NewCandidates(pool),
		Bars:        NewBars(pool),
	}
}
