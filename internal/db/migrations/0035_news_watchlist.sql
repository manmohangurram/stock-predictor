-- A watched name is its own row, not an instruments row: an archived instrument may be watched and
-- a brand-new symbol has no instrument at all. tape is the last closes the scan stored, so a row
-- can draw its spark without a second table.
CREATE TABLE IF NOT EXISTS watchlist (
    id          TEXT PRIMARY KEY,
    symbol      TEXT NOT NULL UNIQUE,
    name        TEXT NOT NULL,
    class       TEXT NOT NULL DEFAULT 'stock',
    added_by    TEXT NOT NULL DEFAULT 'user',
    added_at    TEXT NOT NULL,
    lease_until TEXT NOT NULL,
    state       TEXT NOT NULL DEFAULT 'watching',
    fell_pct    REAL,
    sessions    INTEGER,
    tape        TEXT
);
CREATE INDEX IF NOT EXISTS watchlist_by_added ON watchlist (added_at DESC);

-- One story may name several stocks, so attribution is a join table rather than a column.
CREATE TABLE IF NOT EXISTS news_links (
    news_id       TEXT NOT NULL REFERENCES news(id) ON DELETE CASCADE,
    instrument_id TEXT NOT NULL REFERENCES instruments(id) ON DELETE CASCADE,
    PRIMARY KEY (news_id, instrument_id)
);
CREATE INDEX IF NOT EXISTS news_links_by_instrument ON news_links (instrument_id);

-- The columns above are the shape a watched row is read in; the wire needs the inverse of
-- news_by_instrument, which leads with the stock and cannot answer "newest stories" alone.
CREATE INDEX IF NOT EXISTS news_by_published ON news (published_at DESC);

INSERT OR IGNORE INTO news_links (news_id, instrument_id)
SELECT n.id, n.instrument_id FROM news n
  JOIN instruments i ON i.id = n.instrument_id
 WHERE n.instrument_id IS NOT NULL;
