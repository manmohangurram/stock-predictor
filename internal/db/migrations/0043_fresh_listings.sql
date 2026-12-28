-- IPO stocks in their first week of trading: discovered from the exchange's IPO list and the
-- symbol's first daily bar, priced live every minute, and kept for the Watching page and the
-- short-term plan.
CREATE TABLE IF NOT EXISTS fresh_listings (
    symbol       TEXT PRIMARY KEY,
    name         TEXT NOT NULL,
    band_low     REAL,
    band_high    REAL,
    listed_on    TEXT NOT NULL,
    open_price   REAL NOT NULL,
    last_price   REAL NOT NULL,
    price_at     TEXT NOT NULL,
    last_looked  REAL NOT NULL,
    triggered_at TEXT,
    tape         TEXT,
    updated_at   TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS fresh_listings_by_listing ON fresh_listings (listed_on);
