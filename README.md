# Northfold

**Your TFSA, FHSA and RRSP room across every bank, in one place, plus live markets and paper trading with $100,000 of practice money.**

![Stock page with chart and buy ticket](docs/stock.png)

![Dashboard](docs/dashboard.png)

## Why

Contribution room belongs to **you**, not to a bank. Most people spread their TFSA, FHSA and RRSP across more than one bank or brokerage, and each app only sees its own deposits. Common investing apps tell you to check your CRA account instead of tracking your room, and the CRA's own numbers can be months out of date. Go over the limit and the CRA charges **1% of the excess every month**.

Northfold combines deposits from every institution and applies the CRA rules itself.

## Features

- **Accounts for many users:** sign up, log in, log out, a show-password toggle, and **forgot-password links by email**. Each person only ever sees their own data.
- **Room for all three accounts**, combined across institutions.
- **Real CRA rules:**
  - **TFSA:** yearly limits since 2009, starting the year you turn 18. Withdrawals come back as room only on **January 1 of the next year**, which is the classic accidental over-contribution.
  - **FHSA:** $8,000 a year, at most $8,000 of unused room carried forward, $40,000 lifetime. Withdrawals don't restore room.
  - **RRSP:** tracked against your Notice of Assessment limit, with the $2,000 buffer before penalties.
- **"Can I deposit this?"** tells you, before you deposit, how much would be over and roughly what it would cost per month.
- **"Where should my next dollar go?"** ranks TFSA, FHSA and RRSP with a reason for each.

![Check and suggest](docs/check-and-suggest.png)

### Markets

- **Live prices** streamed to the browser (Server-Sent Events), with green/red flashes when a price moves.
- **Index tiles:** S&P 500, NASDAQ-100, Dow and the Canadian market (through ETFs that track them).
- **Search** any stock by name or ticker, and keep a **watchlist** of up to 20.
- **Stock pages** with a hand-drawn SVG chart (1D / 1W / 1M / 1Y): price and date axes, volume bars, a previous-close line, and a hover crosshair. Open, high, low and volume underneath.
- **Canadian companies** trade through their US listings (e.g. `RY`, `TD`, `SHOP`, `CNI`). Typing a TSX ticker like `RY.TO` points you to the US one.

![Markets](docs/markets.png)

### Paper trading

- **$100,000 of practice money** per user, with real prices.
- **Market orders** fill right away at the live price. The server sets the price; the browser never can.
- **Limit orders** ("buy only at $90 or less") wait until the price gets there. A background **matcher** fills them, oldest first, and ignores stale prices when the market is closed.
- **No double-spending:** a waiting buy sets its cash aside, and a waiting sell sets its shares aside. Every fill moves cash, shares and the order record in **one database transaction**.
- **Two-step confirm** (review, then confirm), like real trading apps.
- **Retries can't double-buy:** each order carries an `Idempotency-Key`. If the connection drops and the app retries, the server replays the first answer instead of placing a second order. That holds even when the copies arrive at the same moment.
- **Portfolio page:**
  - total value, all-time gain and today's change;
  - a value chart (1D to ALL), saved every 15 minutes;
  - holdings with average cost, live value, gain, today's change and weight;
  - an **activity** list where waiting orders can be cancelled.

![Portfolio](docs/portfolio.png)

## How it's built

**Design notes:** [docs/DESIGN.md](docs/DESIGN.md) explains each major decision (problem, what I built, the trade-off, measured outcome), including the double-entry ledger, the race-condition-proof trading engine, idempotent retries and the shared price feed.

```
cmd/northfold/        main.go: starts the server, reads settings from environment variables
cmd/loadtest/         sends realistic traffic to a running server and reports latency percentiles
internal/rules/       the CRA math (pure functions, no web or database code)
internal/db/          opens SQLite, runs numbered migrations (migrations/001_init.sql, ...)
internal/store/       MODEL: users, sessions, resets, accounts, transactions, watchlist, orders, holdings
internal/auth/        password hashing, session tokens, cookies
internal/mail/        sends email (SMTP), or prints it locally
internal/market/      market data: a Provider interface, live (Alpaca) and simulated sources, the price hub
internal/trading/     the background matcher that fills limit orders
internal/api/         CONTROLLER: REST endpoints, login middleware, JSON in and out
web/                  VIEW: HTML, CSS and JS, embedded into the Go binary
```

- **Go** with the standard library plus one dependency: a pure-Go **SQLite** driver.
- **Database migrations** are numbered SQL files embedded in the binary. Each runs once, inside a transaction, and is logged in `schema_migrations`.
- **Money is stored in integer cents**, never floats.
- **The CRA rules are pure functions** with their own unit tests.
- **Market data sits behind a `Provider` interface.** With API keys it uses live data; without them it uses a simulator (a seeded random walk), so the app and tests run offline. A decorator adds the Canadian-ticker rules to either source.
- **One shared price hub** fetches each symbol once and fans quotes out to every viewer, the matcher and the snapshot job. A per-minute call budget keeps it inside the free data plan.
- **Background jobs** (price hub, order matcher, portfolio snapshots) are goroutines that stop cleanly when the server shuts down.
- **CI** runs `gofmt`, `go vet` and `go test -race` on every push. Tests use fake price sources, so trading numbers are checked exactly.

## Security

- **Passwords** are hashed with salted **PBKDF2-SHA256** (600,000 rounds, the OWASP recommendation). The real password is never stored. Comparisons take constant time.
- **Sessions** use 256-bit random tokens, and only their **hash** is saved. The cookie is `HttpOnly`, `SameSite=Lax` and `Secure` in production.
- **Per-user isolation:** every query filters by the logged-in user. Ownership is checked inside the SQL itself (`INSERT … SELECT … WHERE user_id = ?`). Tests confirm one user can't read, add to or delete another user's data.
- **SQL injection** is prevented with parameterized queries only.
- **Login and reset never reveal whether an email has an account:**
  - the error messages are identical;
  - unknown emails still do a full hash check, so timing matches;
  - reset emails are sent in the background.
- **Rate limiting:** 5 login attempts per account and 50 per IP address every 15 minutes, plus limits on sign-ups and reset emails. Blocked requests get `429 Too Many Requests` with a `Retry-After` header. Locked accounts look the same whether or not the email exists, and a spoofed `X-Forwarded-For` header can't dodge the limit.
- **Password reset links** are single-use and expire after 30 minutes. Using one invalidates every other reset link and logs out every device. There's at most one reset email per minute per account.
- **CSRF** is blocked by `SameSite` cookies plus requiring `Content-Type: application/json` on every write.
- **XSS:** user text is escaped before being put on the page.
- **Request bodies** are capped at 1 MB, and unknown JSON fields are rejected (so a request can't sneak in its own price).
- **Trading checks run in the database:** "subtract the cost only if cash ≥ cost" is one SQL statement, so two orders at the same moment can't spend the same money.
- **Internal errors** are logged on the server. Users only see a generic message.

| Endpoint | Purpose |
|---|---|
| `POST /api/signup`, `/api/login`, `/api/logout` | Accounts and sessions |
| `POST /api/password/forgot`, `/api/password/reset` | Emailed reset link |
| `GET /api/me` | Who is logged in |
| `GET/PUT /api/profile` | Birth year, FHSA open year, RRSP limit from your NOA |
| `GET/POST /api/accounts` | Accounts at any institution |
| `GET/POST /api/transactions`, `DELETE /api/transactions/{id}` | Deposits and withdrawals |
| `GET /api/summary?year=` | Room in each account type |
| `POST /api/check` | What happens if I deposit this? |
| `GET /api/suggest?incomeCents=&firstHome=` | Where should my next dollar go? |
| `GET /api/market/quote/{symbol}`, `/api/market/bars/{symbol}?range=` | Price and chart data |
| `GET /api/market/search?q=` | Find a stock |
| `GET /api/market/stream?symbols=` | Live prices (Server-Sent Events) |
| `GET /api/watchlist`, `PUT/DELETE /api/watchlist/{symbol}` | Watchlist |
| `GET/POST /api/orders`, `DELETE /api/orders/{id}` | Place (with optional `Idempotency-Key` header), list and cancel orders |
| `GET /api/ledger` | Double-entry statement, account totals, reconciliation result |
| `GET /api/portfolio` | Holdings with live profit and loss |
| `GET /api/portfolio/history?range=` | Account value over time |

All endpoints except signup, login, logout and password reset require a login.

## Performance and correctness, measured

Measured on a 2-vCPU cloud VM (Intel Xeon 2.3 GHz), with the load generator running on the same machine and SQLite as the database.

| What | Result |
|---|---|
| Load test, 20 s, 32 concurrent workers, 8 users | **23,076 requests, about 1,150/s, 0 errors** |
| `POST /api/orders` latency (each is a full transaction plus a ledger entry) | p50 **21 ms**, p95 **48 ms**, p99 **65 ms** |
| `GET /api/portfolio` latency (live prices plus profit and loss) | p50 30 ms, p95 63 ms, p99 83 ms |
| Books after the load test (6,894 orders) | **0** unbalanced entries, **0** accounts out of reconciliation |
| Market order in the store (benchmark) | 0.74 ms per order, committed to disk |
| TFSA room with 100 transactions (benchmark) | 260 ns, 0 allocations |
| Price hub: 500 viewers on one stock for 1 s | 10,000 updates delivered from **20** data-provider calls (about 10,000 without the hub) |
| Concurrency stress test | 4,000 random operations from 40 goroutines: no money created or lost, checked after every round |
| 50 simultaneous $3,000 buys against $100,000 | exactly 33 filled, 17 refused, $1,000 left |
| 10 simultaneous retries of one order (same idempotency key) | 1 order placed (10 without the key) |
| CRA rules | 10,000 random histories against a reference calculator, plus a fuzzer (1.7 M cases in 30 s) |
| Tests | 144 tests, **81% statement coverage** (rules 98%, rate limiter 100%) |

Most of these tests were also run against **deliberately broken code** to confirm they fail when they should (mutation testing).

```bash
go run ./cmd/northfold                         # terminal 1
go run ./cmd/loadtest -duration 20s            # terminal 2
go test -bench=. -benchmem ./internal/store ./internal/rules
go test -cover ./...
```

## Run it

```bash
go run ./cmd/northfold      # open http://localhost:8080 and create an account
go test ./...
```

Data is saved in `data/northfold.db` (SQLite), which is excluded from Git.

| Setting (environment variable) | Default | Purpose |
|---|---|---|
| `PORT` | `8080` | Port to listen on |
| `NORTHFOLD_DB` | `data/northfold.db` | Database file |
| `NORTHFOLD_BASE_URL` | `http://localhost:8080` | Used to build links in emails |
| `NORTHFOLD_SECURE_COOKIES` | `false` | Set to `true` when served over HTTPS |
| `SMTP_HOST`, `SMTP_PORT`, `SMTP_USERNAME`, `SMTP_PASSWORD`, `SMTP_FROM` | not set | Send real emails. If unset, reset links are printed in the terminal |
| `ALPACA_KEY_ID`, `ALPACA_SECRET_KEY` | not set | Live market data (free Alpaca account). If unset, prices are simulated |

Secrets like `SMTP_PASSWORD` and the Alpaca keys belong in environment variables, never in the code or the repository.

## Limitations and next steps

- It assumes Canadian residency since age 18, and that moves between TFSAs were direct transfers.
- The RRSP room comes from your NOA rather than being rebuilt from your income history.
- The next-dollar ranking is a rule of thumb, not financial advice.
- **Paper trading only.** Real trading needs a licensed broker, identity checks and custody of client money.
- Prices are in **USD**, from US listings. Whole shares only, and no short selling.
- Market orders fill at the latest price even outside market hours; limit orders wait for fresh prices.
- No company fundamentals (P/E, market cap) or news yet.
- **Not yet built:** two-factor authentication. Rate limits are kept in memory, so they reset on restart and would need a shared store (like Redis) with more than one server.
- **Next:** AI-assisted insights on your portfolio, and fundamentals and news on stock pages.
