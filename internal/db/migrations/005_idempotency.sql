-- 005_idempotency.sql: "do this only once" keys for placing orders.
--
-- A phone sends "buy 10 AAPL", the network drops before the answer comes
-- back, and the app retries. Without protection that buys 20. With it, the
-- app sends the same Idempotency-Key header both times; the server sees
-- the key again and replays the first answer instead of buying again.

CREATE TABLE idempotency_keys (
    user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    key          TEXT    NOT NULL,
    request_hash TEXT    NOT NULL,   -- SHA-256 of the request body: same key + different order = mistake
    status_code  INTEGER,            -- NULL while the first request is still running
    response     TEXT,               -- the saved answer, replayed on retries
    created_at   TEXT    NOT NULL,
    PRIMARY KEY (user_id, key)       -- keys are per user: two people can't collide
);
CREATE INDEX idempotency_keys_by_age ON idempotency_keys(created_at);   -- fast cleanup of old keys
