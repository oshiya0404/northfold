# Northfold: design notes

How Northfold is built, and **why**. Each section follows the same shape:

- **Problem:** what had to be solved.
- **What I built:** the design.
- **The decision:** the trade-off.
- **Outcome:** what was measured.

Numbers come from the tests and the load test in the repository (see "Performance and correctness, measured" in the [README](../README.md)).

```mermaid
flowchart LR
    B[Browser<br/>HTML, CSS, JS] -- JSON over HTTPS --> API
    B -- Server-Sent Events --> HUB
    subgraph Go server
      API[api: handlers,<br/>login, rate limits,<br/>idempotency] --> STORE[store: SQL]
      API --> RULES[rules: CRA math<br/>pure functions]
      HUB[market hub:<br/>one feed, many viewers] --> P[Provider interface]
      M[trading matcher] --> HUB
      M --> STORE
      SNAP[snapshot job] --> STORE
    end
    P --> LIVE[Alpaca: live]
    P --> SIM[Simulator: offline]
    STORE --> DB[(SQLite<br/>WAL mode)]
```

---

## 1. Contribution room across every institution

**Problem.** TFSA, FHSA and RRSP room belongs to the person, not the bank. People hold accounts at several institutions, and each one only sees its own deposits. Common investing apps point you to the CRA's website, whose numbers can be months behind. Going over the limit costs 1% of the excess every month. The rules have traps: a TFSA withdrawal only becomes room again on **January 1 of the next year**, and FHSA carry-forward is capped at $8,000.

**What I built.** `internal/rules` holds the CRA rules as **pure functions**: no database, no web code, just inputs and outputs. The app adds up deposits from every institution and passes them in.

**The decision.**
- **Pure functions** make the most important logic the easiest to test thoroughly.
- **Money is integer cents**, never floats: 0.1 + 0.2 ≠ 0.3 in floating point, and a tax tool can't be off by a cent.

**Outcome.**
- An **oracle test**: a second, deliberately simple TFSA calculator (the CRA worksheet method, one year at a time) must match the real one on **10,000 random histories**.
- Go's **fuzzer** tried **1.7 million** histories in 30 seconds and found no disagreement.
- **Property tests** cover rules that must hold for any input:
  - entering deposits in a different order never changes room;
  - **splitting a deposit across banks never changes room**;
  - FHSA room never exceeds $40,000 over a lifetime.
- **4 deliberately introduced bugs** (same-year withdrawal refunds, eligibility at 17, uncapped carry-forward, no lifetime cap) were **all caught**.
- Rules package coverage: 98%.

---

## 2. Paper trading that can't create or lose money

**Problem.** Many requests can hit one account at the same time: double-clicks, two tabs, retries. The naive approach is "read the balance, check it, write the new balance." Two requests can both read $100,000 and both spend it. This is a classic **check-then-act race condition**.

**What I built.**
- Every trade runs in **one database transaction**: the order, the cash, the shares and the ledger entry are saved together or not at all.
- The cash check and the update are **one SQL statement**: `UPDATE … SET cash = cash − cost WHERE cash >= cost`. If no row changes, there wasn't enough money.
- **Limit orders reserve their resources when placed.** A waiting buy moves its cash to "reserved." A waiting sell's shares count as promised, so they can't be sold twice.
- A **background matcher** subscribes to live prices for every stock with a waiting order. It fills orders oldest-first, at the limit price or better.

**The decision.**
- *Reserving at placement vs checking at fill time.* Checking at fill time is simpler, but a user could place $500k of limit buys with $100k and have some fail unpredictably later. Reserving means an accepted order **will** be fillable. That's how brokers report "buying power."
- *Stale prices.* The matcher ignores quotes older than 15 minutes, so on a weekend it doesn't fill orders at Friday's price.

**Outcome.**
- A **stress test** runs 40 goroutines doing 4,000 random market orders, limit orders, cancels and fills. After **every round**, each account is rebuilt from its order history alone and must match to the cent.
- **50 simultaneous $3,000 buys** against $100,000: exactly **33 fill, 17 are refused, $1,000 is left**.
- **Mutation testing:** 3 deliberately introduced money bugs were all caught. The first version of the stress test **missed** one of them. A bug broke the books and a later trade hid it again. That's why the test now checks after every round.

---

## 3. Double-entry ledger and reconciliation

**Problem.** A balance column tells you *where you are*, not *how you got there*. If it's ever wrong, there's no way to find out why or to rebuild it.

**What I built.**
- Every movement of money is an **entry** with lines that **add up to exactly zero** (+ debit, − credit).
- The accounts are `cash`, `reserved`, `securities:<symbol>` (at cost), `opening` and `realized_pnl`. A sale, for example, writes three lines: cash in, shares out at cost, and the difference as profit or loss.
- `post()` **refuses any entry that doesn't balance**, so a bug can't save it.
- **Reconciliation** compares the ledger with the balances the app uses, inside one read transaction. The Portfolio page shows the result as "✓ Books balance."

**The decision.** *Ledger only, or ledger plus a balance table?* Computing the balance from the ledger on every request is the purest design, but it gets slower as history grows. I kept the balance table for fast reads and the atomic check above, wrote both in the same transaction, and **reconcile** them. That's how banks run a journal next to account balances.

**Outcome.**
- After the load test (6,894 orders): **0 unbalanced entries and 0 accounts out of reconciliation**.
- A test tampers with the database directly, adding **one cent** and deleting some shares, and reconciliation reports both.
- The ledger also produced a new feature: **realized vs unrealized profit**.

---

## 4. Retries that can't double-buy (idempotency)

**Problem.** A phone sends "buy 10," the server does it, and the connection drops before the answer arrives. The app can't tell whether the order went through. Retrying might buy 20; not retrying might buy 0.

**What I built.**
- The client creates a random **Idempotency-Key** per order and sends the same key on every retry.
- The server **claims the key with an INSERT** before running the order. Only one copy can win that insert, even if the copies arrive at the same moment.
- It then saves the answer. Later copies get the **saved answer replayed**, marked with an `Idempotent-Replayed` header.
- Reusing a key with a *different* order is rejected. A server-side failure (5xx) releases the key so a retry can run.

**The decision.** The key is claimed and the answer saved in separate steps around the handler. This keeps the trading code unchanged and the pattern reusable for any endpoint. The trade-off: if the server crashes **between** those steps, that key stays "in progress" until it expires (24 hours), and the client must use a new key. Saving the answer inside the trade's own transaction would close that gap, at the cost of coupling every endpoint to the idempotency table.

**Outcome.**
- **10 simultaneous copies of one order place 1 order.** With the protection removed on purpose, they place 10.
- A browser test **drops the connection after the server has acted**. The page retries with the same key and the user owns 10 shares, not 20.

---

## 5. Live market data on a free plan

**Problem.**
- Live prices for many viewers, but the free data plan allows about 200 calls a minute.
- Development and CI must work **with no internet and no API keys**.
- Free real-time data for Canadian exchanges isn't available.

**What I built.**
- A **`Provider` interface** with two implementations: Alpaca (live) and a **simulator** (a seeded random walk at several time scales). A decorator adds the Canadian-ticker rules, so `RY.TO` points you to `RY`.
- **One price hub** (publish/subscribe) polls each watched symbol on a budget of 150 calls a minute and fans each quote out to every subscriber: browser tabs, the matcher and the snapshot job.
- Prices reach the browser over **Server-Sent Events**.

**The decision.**
- *SSE vs WebSockets.* Prices only flow server → browser, so SSE's one-way stream is enough. It works over plain HTTP, and the browser reconnects by itself. WebSockets would add a protocol and code for a two-way channel nobody uses.
- *Canadian stocks.* I used the **US listings** of Canadian companies (prices in USD) rather than fake Canadian data, and say so in the interface.
- *The simulator.* It's deterministic (same stock + same minute = same price), so tests are repeatable and the chart always ends at the live quote.

**Outcome.**
- **500 viewers of one stock received 10,000 updates from 20 provider calls.** Without the hub that would be about 10,000.
- The whole app runs offline, which is how CI tests it.

---

## 6. Storage: SQLite

**Problem.** It needs real SQL (transactions, constraints, joins) without making every contributor run a database server.

**What I built.**
- SQLite through a **pure-Go driver** (no C compiler needed), in WAL mode with foreign keys on.
- **Numbered migrations** are embedded in the binary. Each runs once, inside a transaction.
- **Constraints in the schema:** cash can't go negative, limit orders must have a price, ledger lines can't be zero.

**The decision.** *SQLite vs Postgres.* For one server, SQLite is simpler to run, test (every test gets a fresh database file) and ship (one binary). It allows **one writer at a time**, and the app uses a single connection, so transactions never interleave.

The cost is that it can't scale out to several servers. The code would move to Postgres by changing the driver, using `SELECT … FOR UPDATE` or serializable transactions, and moving the in-memory rate limits to a shared store.

**Outcome.**
- **About 1,150 requests per second with 0 errors** on a 2-vCPU machine, with the load generator on the same machine.
- Orders: p50 21 ms, p95 48 ms.
- A market order takes 0.74 ms, committed to disk.

---

## 7. Security

**What I built.**
- **Passwords:** salted PBKDF2-SHA256 with 600,000 iterations, compared in constant time.
- **Sessions:** 256-bit random tokens, stored **only as hashes**, in `HttpOnly` + `SameSite` cookies.
- **Login and reset never reveal which emails have accounts:** identical errors, equal timing, background email sending.
- **Rate limiting:**
  - 5 login attempts per account and 50 per IP every 15 minutes;
  - limits on sign-ups and reset emails;
  - a spoofed `X-Forwarded-For` header can't dodge them.
- **Every query is scoped to the logged-in user.** Ownership is checked inside the SQL itself.
- **Prices always come from the server.** Unknown JSON fields are rejected, so a request can't sneak in its own price.

**The decision.** *PBKDF2 vs bcrypt or Argon2.* Argon2id is the stronger modern choice, but PBKDF2 is in Go's standard library and meets the OWASP iteration guidance. The trade-off was one fewer dependency. Rate limits live **in memory**: correct for one server, but they reset on restart.

**Outcome.**
- Tests show:
  - the 6th login attempt is refused even with the **correct** password, so a guesser can't tell when they've succeeded;
  - unknown emails lock out the same way;
  - 200 simultaneous requests let **exactly** the allowed number through.
- The rate limiter has 100% test coverage.

---

## 8. Frontend without a framework

**What I built.** Plain HTML, CSS and JavaScript, embedded in the Go binary. The charts are **hand-drawn SVG**: scaling functions map time and price onto pixels, with axes, gridlines, volume bars and a hover crosshair. One `plot()` function draws both the stock and portfolio charts.

**The decision.** With no build step, no npm dependencies and no chart library, the app is one binary with nothing to update, and every line of the interface can be explained. The cost is more hand-written code than a framework would need. That's fine at this size, but it wouldn't be for a large team.

---

## Testing approach

- **Example tests** for the cases I thought of.
- **Property, oracle and fuzz tests** for the ones I didn't.
- **Concurrency tests** with the race detector on.
- **End-to-end browser checks** for the interface.
- **Mutation testing** to check the tests themselves. I broke the code on purpose and confirmed the tests fail:

| Deliberate bug | Caught by |
|---|---|
| TFSA withdrawal refunded the same year | oracle and property tests |
| TFSA eligibility at 17 instead of 18 | oracle test and fuzzer |
| FHSA carry-forward not capped | property tests |
| FHSA $40,000 lifetime limit ignored | property tests |
| Reserved cash not released when a limit buy fills | stress test |
| Shares promised to a waiting sell could be sold again | stress test (after improving it) |
| Buys allowed without enough cash | stress test |
| Idempotency protection removed | 4 idempotency tests (10 orders instead of 1) |

The result is 144 tests at 81% statement coverage. CI runs `gofmt`, `go vet` and `go test -race` on every push.

## What I'd do next

- **Move the idempotency answer into the trade's own transaction** to close the crash gap described in section 4.
- **Postgres and a shared rate-limit store** (e.g. Redis) to run more than one server.
- **Queue market orders placed while the market is closed** for the next open, instead of filling at the last price.
- **Two-factor authentication.**
- **Risk analytics** (volatility, maximum drawdown, concentration warnings) backed by a measured backtest, rather than price prediction.
