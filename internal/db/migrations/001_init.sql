-- 001_init.sql: the first version of the database.
-- Every row of money data belongs to a user, so one user can never see another's.

CREATE TABLE users (
    id            INTEGER PRIMARY KEY,
    email         TEXT    NOT NULL UNIQUE COLLATE NOCASE,  -- "A@x.com" and "a@x.com" are the same user
    password_hash TEXT    NOT NULL,                        -- never the password itself
    created_at    TEXT    NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE sessions (
    token_hash TEXT    PRIMARY KEY,                        -- hash of the login cookie, not the cookie
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at TEXT    NOT NULL
);

CREATE TABLE profiles (
    user_id              INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    birth_year           INTEGER NOT NULL,
    fhsa_opened_year     INTEGER NOT NULL DEFAULT 0,       -- 0 = no FHSA
    rrsp_limit_noa_cents INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE accounts (
    id          INTEGER PRIMARY KEY,
    user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    institution TEXT    NOT NULL,
    type        TEXT    NOT NULL CHECK (type IN ('TFSA', 'FHSA', 'RRSP'))
);
CREATE INDEX accounts_by_user ON accounts(user_id);

CREATE TABLE transactions (
    id           INTEGER PRIMARY KEY,
    account_id   INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    date         TEXT    NOT NULL,                         -- YYYY-MM-DD
    kind         TEXT    NOT NULL CHECK (kind IN ('deposit', 'withdrawal')),
    amount_cents INTEGER NOT NULL CHECK (amount_cents > 0)
);
CREATE INDEX transactions_by_account ON transactions(account_id);
