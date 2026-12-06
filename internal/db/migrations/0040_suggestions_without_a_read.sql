CREATE TABLE watch_suggestions_new (
    id          TEXT PRIMARY KEY,
    symbol      TEXT NOT NULL,
    name        TEXT NOT NULL,
    reason      TEXT NOT NULL,
    confidence  TEXT NOT NULL,
    headline_id TEXT,
    read_id     TEXT REFERENCES news_reads(id) ON DELETE CASCADE,
    status      TEXT NOT NULL DEFAULT 'pending',
    created_at  TEXT NOT NULL,
    expires_at  TEXT NOT NULL
);
INSERT INTO watch_suggestions_new
    (id, symbol, name, reason, confidence, headline_id, read_id, status, created_at, expires_at)
    SELECT id, symbol, name, reason, confidence, headline_id, read_id, status, created_at, expires_at
      FROM watch_suggestions;
DROP TABLE watch_suggestions;
ALTER TABLE watch_suggestions_new RENAME TO watch_suggestions;
CREATE INDEX IF NOT EXISTS watch_suggestions_by_status ON watch_suggestions (status, created_at DESC);
