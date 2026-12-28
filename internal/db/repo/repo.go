// Package repo is the one place SQL lives: a struct per table family, a method per query, and
// every value a query needs arrives as an argument.
package repo

import (
	"database/sql"
	"sync"
)

// Repos is every table family over one pool, built once at start-up and passed to whatever asks
// a question. The transaction wrappers (FillTx, CashLedgerTx, HousekeepingTx) are built per
// transaction and are not here.
type Repos struct {
	pool *sql.DB

	APICalls        *APICalls
	APIKeys         *APIKeys
	Auth            *Auth
	Bars            *Bars
	Candidates      *Candidates
	CashLedger      *CashLedger
	Fills           *Fills
	Fingerprints    *Fingerprints
	FreshListings   *FreshListings
	Instruments     *Instruments
	IPOApplications *IPOApplications
	IPOs            *IPOs
	McpCalls        *McpCalls
	Memos           *Memos
	News            *News
	NewsInstruments *NewsInstruments
	NewsLinks       *NewsLinks
	NewsStories     *NewsStories
	Notifications   *Notifications
	NSEIssues       *NSEIssues
	PlanCandidates  *PlanCandidates
	Positions       *Positions
	Runs            *Runs
	Settings        *Settings
	Signals         *Signals
	Suggestions     *Suggestions
	Watchlist       *Watchlist
	WireReads       *WireReads
}

func newSet(pool *sql.DB) *Repos {
	return &Repos{
		pool:            pool,
		APICalls:        NewAPICalls(pool),
		APIKeys:         NewAPIKeys(pool),
		Auth:            NewAuth(pool),
		Bars:            NewBars(pool),
		Candidates:      NewCandidates(pool),
		CashLedger:      NewCashLedger(pool),
		Fills:           NewFills(pool),
		Fingerprints:    NewFingerprints(pool),
		FreshListings:   NewFreshListings(pool),
		Instruments:     NewInstruments(pool),
		IPOApplications: NewIPOApplications(pool),
		IPOs:            NewIPOs(pool),
		McpCalls:        NewMcpCalls(pool),
		Memos:           NewMemos(pool),
		News:            NewNews(pool),
		NewsInstruments: NewNewsInstruments(pool),
		NewsLinks:       NewNewsLinks(pool),
		NewsStories:     NewNewsStories(pool),
		Notifications:   NewNotifications(pool),
		NSEIssues:       NewNSEIssues(pool),
		PlanCandidates:  NewPlanCandidates(pool),
		Positions:       NewPositions(pool),
		Runs:            NewRuns(pool),
		Settings:        NewSettings(pool),
		Signals:         NewSignals(pool),
		Suggestions:     NewSuggestions(pool),
		Watchlist:       NewWatchlist(pool),
		WireReads:       NewWireReads(pool),
	}
}

// Pool is the connection, for the rare caller that owns a transaction of its own.
func (r *Repos) Pool() *sql.DB { return r.pool }

var one sync.Map // *sql.DB -> *Repos

// For is the one set of repositories for this connection: the first caller builds it, everyone
// after gets the same pointers. A process has one pool, so a query never allocates a repository.
func For(pool *sql.DB) *Repos {
	if held, ok := one.Load(pool); ok {
		return held.(*Repos)
	}
	fresh := newSet(pool)
	actual, _ := one.LoadOrStore(pool, fresh)
	return actual.(*Repos)
}
