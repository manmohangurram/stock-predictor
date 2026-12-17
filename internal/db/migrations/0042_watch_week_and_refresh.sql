ALTER TABLE watchlist ADD COLUMN refreshed_at TEXT;

-- A watched name is kept a week from its last state change; rows written under the six-month lease
-- are capped to a week from the upgrade.
UPDATE watchlist
   SET lease_until = strftime('%Y-%m-%dT%H:%M:%S.000000000+00:00', 'now', '+7 days')
 WHERE lease_until > strftime('%Y-%m-%dT%H:%M:%S.000000000+00:00', 'now', '+7 days');
