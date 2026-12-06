-- 002_password_resets.sql: one-time links for "forgot password".

CREATE TABLE password_resets (
    token_hash TEXT    PRIMARY KEY,                       -- hash of the emailed token, never the token
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TEXT    NOT NULL,
    expires_at TEXT    NOT NULL,
    used_at    TEXT                                       -- set once used; a link works only once
);
CREATE INDEX password_resets_by_user ON password_resets(user_id);
