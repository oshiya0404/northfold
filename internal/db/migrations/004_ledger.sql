-- 004_ledger.sql: a double-entry ledger for paper-trading money.
--
-- Instead of only overwriting a balance, every movement of money is written
-- down as an ENTRY with two or more LINES, the way banks and accountants
-- keep books. Each entry's lines add up to exactly zero: money is never
-- created or destroyed, only moved between accounts.
--
-- Sign convention: + is a debit, - is a credit. Things you own (cash,
-- shares) have positive balances; where the money came from (the starting
-- $100k, profits) has negative balances.
--
-- Accounts, per user:
--   cash              money free to spend
--   reserved          money set aside for waiting limit buys
--   securities:AAPL   what you paid for the AAPL shares you still own
--   opening           the $100,000 you started with
--   realized_pnl      profit (negative balance) or loss (positive) from sales

CREATE TABLE ledger_entries (
    id       INTEGER PRIMARY KEY,
    user_id  INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    at       TEXT    NOT NULL,
    memo     TEXT    NOT NULL,                                 -- e.g. "Buy 10 AAPL at $230.00"
    order_id INTEGER REFERENCES orders(id)                     -- the order that caused it, if any
);
CREATE INDEX ledger_entries_by_user ON ledger_entries(user_id, id);

CREATE TABLE ledger_lines (
    entry_id     INTEGER NOT NULL REFERENCES ledger_entries(id) ON DELETE CASCADE,
    account      TEXT    NOT NULL CHECK (account IN ('cash', 'reserved', 'opening', 'realized_pnl')
                                         OR account LIKE 'securities:%'),
    amount_cents INTEGER NOT NULL CHECK (amount_cents <> 0)    -- a zero line means nothing
);
CREATE INDEX ledger_lines_by_entry ON ledger_lines(entry_id);

-- Users who traded before the ledger existed: one "opening balance" entry
-- that records where they stand today, so their books start balanced.
INSERT INTO ledger_entries (user_id, at, memo)
SELECT user_id, strftime('%Y-%m-%dT%H:%M:%SZ', 'now'), 'Opening balance (moved to the ledger)'
FROM paper_cash;

INSERT INTO ledger_lines (entry_id, account, amount_cents)
SELECT e.id, 'cash', p.cash_cents
FROM ledger_entries e JOIN paper_cash p ON p.user_id = e.user_id
WHERE p.cash_cents <> 0;

INSERT INTO ledger_lines (entry_id, account, amount_cents)
SELECT e.id, 'reserved', SUM(o.quantity * o.limit_price_cents)
FROM ledger_entries e JOIN orders o ON o.user_id = e.user_id AND o.side = 'buy' AND o.status = 'open'
GROUP BY e.id;

INSERT INTO ledger_lines (entry_id, account, amount_cents)
SELECT e.id, 'securities:' || h.symbol, h.quantity * h.avg_cost_cents
FROM ledger_entries e JOIN holdings h ON h.user_id = e.user_id;

-- The balancing line: minus everything above, so the entry sums to zero.
INSERT INTO ledger_lines (entry_id, account, amount_cents)
SELECT e.id, 'opening', -SUM(l.amount_cents)
FROM ledger_entries e JOIN ledger_lines l ON l.entry_id = e.id
GROUP BY e.id
HAVING SUM(l.amount_cents) <> 0;
