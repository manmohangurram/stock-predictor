-- Watching is the room a stock waits in; a fund has no stop to wait for, so its row has no page.
DELETE FROM watchlist WHERE class <> 'stock';
