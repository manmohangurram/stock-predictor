-- One model read of the wire per IST day: the risk word, the compact block the plans read, and the
-- structured items the page and the audit keep.
CREATE TABLE IF NOT EXISTS news_reads (
    id         TEXT PRIMARY KEY,
    day        TEXT NOT NULL UNIQUE,
    risk       TEXT NOT NULL,
    summary    TEXT NOT NULL,
    items_json TEXT NOT NULL,
    headlines  INTEGER NOT NULL,
    articles   INTEGER NOT NULL,
    model      TEXT,
    call_id    INTEGER,
    created_at TEXT NOT NULL
);

-- A low-confidence should_watch waits for the owner; approving it is the same add path as a
-- medium one, and the row stays for the audit either way.
CREATE TABLE IF NOT EXISTS watch_suggestions (
    id          TEXT PRIMARY KEY,
    symbol      TEXT NOT NULL,
    name        TEXT NOT NULL,
    reason      TEXT NOT NULL,
    confidence  TEXT NOT NULL,
    headline_id TEXT,
    read_id     TEXT NOT NULL REFERENCES news_reads(id) ON DELETE CASCADE,
    status      TEXT NOT NULL DEFAULT 'pending',
    created_at  TEXT NOT NULL,
    expires_at  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS watch_suggestions_by_status ON watch_suggestions (status, created_at DESC);

-- The read's reason for a name it proposed, shown on the Watching row and the instrument page.
ALTER TABLE watchlist ADD COLUMN note TEXT;
