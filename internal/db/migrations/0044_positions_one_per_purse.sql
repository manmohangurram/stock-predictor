-- One position row per instrument and purse.
UPDATE positions
   SET qty = (SELECT SUM(p.qty) FROM positions p
               WHERE p.instrument_id = positions.instrument_id
                 AND p.mode = positions.mode AND p.state = 'open'),
       avg_cost = COALESCE((SELECT SUM(p.qty * p.avg_cost) / NULLIF(SUM(p.qty), 0) FROM positions p
                             WHERE p.instrument_id = positions.instrument_id
                               AND p.mode = positions.mode AND p.state = 'open'), 0),
       opened_at = (SELECT MIN(p.opened_at) FROM positions p
                     WHERE p.instrument_id = positions.instrument_id
                       AND p.mode = positions.mode AND p.state = 'open')
 WHERE state = 'open'
   AND id IN (SELECT MAX(p.id) FROM positions p WHERE p.state = 'open'
               GROUP BY p.instrument_id, p.mode HAVING COUNT(*) > 1);

DELETE FROM positions
 WHERE state = 'open'
   AND id NOT IN (SELECT MAX(p.id) FROM positions p WHERE p.state = 'open'
                   GROUP BY p.instrument_id, p.mode);

DELETE FROM positions
 WHERE state = 'closed'
   AND EXISTS (
     SELECT 1 FROM positions p
      WHERE p.instrument_id = positions.instrument_id
        AND p.mode = positions.mode
        AND (p.state = 'open' OR (p.state = 'closed' AND p.id > positions.id))
   );

CREATE UNIQUE INDEX IF NOT EXISTS positions_one_per_purse ON positions (instrument_id, mode);
