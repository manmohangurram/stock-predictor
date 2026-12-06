CREATE TABLE IF NOT EXISTS ipos (
    id             TEXT PRIMARY KEY,
    symbol         TEXT,
    name           TEXT NOT NULL,
    price_low      REAL,
    price_high     REAL,
    lot            REAL,
    applied_qty    REAL NOT NULL DEFAULT 0,
    applied_price  REAL,
    allotted_qty   REAL NOT NULL DEFAULT 0,
    subscription   REAL,
    opens_at       TEXT,
    closes_at      TEXT,
    allots_at      TEXT,
    lists_at       TEXT NOT NULL,
    status         TEXT NOT NULL DEFAULT 'applied',
    outcome_reason TEXT,
    picked_at      TEXT,
    created_at     TEXT NOT NULL,
    updated_at     TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS ipos_by_listing ON ipos (lists_at);
CREATE INDEX IF NOT EXISTS ipos_by_symbol ON ipos (symbol);
CREATE UNIQUE INDEX IF NOT EXISTS ipos_by_name ON ipos (name COLLATE NOCASE);

CREATE TABLE IF NOT EXISTS nse_ipos (
    symbol       TEXT PRIMARY KEY,
    name         TEXT NOT NULL,
    price_low    REAL,
    price_high   REAL,
    board        TEXT,
    opens_at     TEXT,
    closes_at    TEXT,
    status       TEXT,
    subscription REAL,
    synced_at    TEXT NOT NULL
);
