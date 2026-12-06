// Package wire runs the daily read of the news wire and stores what it found.
package wire

// Item is one symbol a story is expected to move, and how far.
type Item struct {
	Symbol         string  `json:"symbol"`
	Direction      string  `json:"direction"`
	EffectSessions int     `json:"effect_sessions"`
	MovePct        float64 `json:"move_pct"`
	Why            string  `json:"why"`
}

// Watch is a name the read proposes for the waiting room.
type Watch struct {
	Symbol     string `json:"symbol"`
	Confidence string `json:"confidence"`
	Note       string `json:"note"`
	HeadlineID string `json:"headline_id,omitempty"`
}

// ReadResult is one article's answer.
type ReadResult struct {
	EventClass  string  `json:"event_class"`
	Disrupted   string  `json:"disrupted"`
	Items       []Item  `json:"items"`
	ShouldWatch []Watch `json:"should_watch"`
	Risk        string  `json:"risk"`
}

// Keep is one triage decision.
type Keep struct {
	Ref int    `json:"ref"`
	Why string `json:"why"`
}

// Read is the stored, day-long result the plans consume.
type Read struct {
	ID        string `json:"id"`
	Day       string `json:"day"`
	Risk      string `json:"risk"`
	Summary   string `json:"summary"`
	ItemsJSON string `json:"items_json"`
	Headlines int    `json:"headlines"`
	Articles  int    `json:"articles"`
	Model     string `json:"model"`
	CallID    int64  `json:"call_id"`
	CreatedAt string `json:"created_at"`
	Items     []Item `json:"items"`
}

// Suggestion is a low-confidence name waiting for approval.
type Suggestion struct {
	ID         string `json:"id"`
	Symbol     string `json:"symbol"`
	Name       string `json:"name"`
	Reason     string `json:"reason"`
	Confidence string `json:"confidence"`
	HeadlineID string `json:"headline_id"`
	ReadID     string `json:"read_id"`
	Status     string `json:"status"`
	CreatedAt  string `json:"created_at"`
	ExpiresAt  string `json:"expires_at"`
}

// Headline is one row of the seven-day wire.
type Headline struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Publisher   string `json:"publisher"`
	PublishedAt string `json:"published_at"`
	URL         string `json:"url"`
}
