-- Database-backed rate limits (plan sections 6.1 and 11): nothing is counted in process memory.

-- name: LockRateKey :exec
-- Serialises the count-then-insert of one (kind, key) inside the caller's transaction.
SELECT pg_advisory_xact_lock(hashtextextended(@kind::text || ':' || encode(@key_hash::bytea, 'hex'), 0));

-- name: CountRateEvents :one
SELECT count(*) FROM rate_events
WHERE kind = @kind AND key_hash = @key_hash
  AND occurred_at > now() - make_interval(secs => @window_seconds::double precision);

-- name: InsertRateEvent :exec
INSERT INTO rate_events (kind, key_hash, created_by, updated_by) VALUES (@kind, @key_hash, 'system', 'system');
