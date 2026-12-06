-- 003_trading.sql: watchlists and paper trading (simulated money, real prices).

-- Each user gets a paper-trading cash balance ($100,000 of pretend money).
CREATE TABLE paper_cash (
    user_id    INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    cash_cents INTEGER NOT NULL CHECK (cash_cents >= 0)        -- can never go negative
);

-- Stocks the user is keeping an eye on.
CREATE TABLE watchlist (
    user_id  INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    symbol   TEXT    NOT NULL,
    added_at TEXT    NOT NULL,
    PRIMARY KEY (user_id, symbol)                              -- each symbol once per user
);

-- Every buy/sell request. Market orders fill right away at the live price;
-- limit orders wait as 'open' until the price reaches the limit.
CREATE TABLE orders (
    id                INTEGER PRIMARY KEY,
    user_id           INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    symbol            TEXT    NOT NULL,
    side              TEXT    NOT NULL CHECK (side IN ('buy', 'sell')),
    type              TEXT    NOT NULL CHECK (type IN ('market', 'limit')),
    quantity          INTEGER NOT NULL CHECK (quantity > 0),   -- whole shares
    limit_price_cents INTEGER CHECK (limit_price_cents > 0),   -- only for limit orders
    status            TEXT    NOT NULL CHECK (status IN ('open', 'filled', 'cancelled', 'rejected')),
    fill_price_cents  INTEGER,
    created_at        TEXT    NOT NULL,
    filled_at         TEXT,
    CHECK ((type = 'limit') = (limit_price_cents IS NOT NULL)) -- limit orders need a price, market orders must not have one
);
CREATE INDEX orders_by_user ON orders(user_id, created_at);
CREATE INDEX open_orders ON orders(status) WHERE status = 'open';   -- fast "which orders still wait?"

-- What each user owns right now. Updated in the same transaction as each fill.
CREATE TABLE holdings (
    user_id        INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    symbol         TEXT    NOT NULL,
    quantity       INTEGER NOT NULL CHECK (quantity > 0),      -- a sold-out position is deleted, not 0
    avg_cost_cents INTEGER NOT NULL CHECK (avg_cost_cents > 0),
    PRIMARY KEY (user_id, symbol)
);

-- Portfolio value over time, for the "your portfolio" chart.
CREATE TABLE portfolio_snapshots (
    user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    at          TEXT    NOT NULL,
    value_cents INTEGER NOT NULL,
    PRIMARY KEY (user_id, at)
);
