# Northfold

**Your TFSA, FHSA and RRSP room across every bank, in one place, with a warning *before* a deposit puts you over the limit.**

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

## How it's built

```
cmd/northfold/        main.go: starts the server, reads settings from environment variables
internal/rules/       the CRA math (pure functions, no web or database code)
internal/db/          opens SQLite, runs numbered migrations (migrations/001_init.sql, ...)
internal/store/       MODEL: users, sessions, password resets, accounts, transactions (SQL)
internal/auth/        password hashing, session tokens, cookies
internal/mail/        sends email (SMTP), or prints it locally
internal/api/         CONTROLLER: REST endpoints, login middleware, JSON in and out
web/                  VIEW: HTML, CSS and JS, embedded into the Go binary
```

- **Go** with the standard library plus one dependency: a pure-Go **SQLite** driver.
- **Database migrations** are numbered SQL files embedded in the binary. Each runs once, inside a transaction, and is logged in `schema_migrations`.
- **Money is stored in integer cents**, never floats.
- **The CRA rules are pure functions** with their own unit tests.
- **CI** runs `gofmt`, `go vet` and `go test -race` on every push.

## Security

- **Passwords** are hashed with salted **PBKDF2-SHA256** (600,000 rounds, the OWASP recommendation). The real password is never stored. Comparisons take constant time.
- **Sessions** use 256-bit random tokens, and only their **hash** is saved. The cookie is `HttpOnly`, `SameSite=Lax` and `Secure` in production.
- **Per-user isolation:** every query filters by the logged-in user. Ownership is checked inside the SQL itself (`INSERT … SELECT … WHERE user_id = ?`). Tests confirm one user can't read, add to or delete another user's data.
- **SQL injection** is prevented with parameterized queries only.
- **Login and reset never reveal whether an email has an account:**
  - the error messages are identical;
  - unknown emails still do a full hash check, so timing matches;
  - reset emails are sent in the background.
- **Password reset links** are single-use and expire after 30 minutes. Using one invalidates every other reset link and logs out every device. There's at most one reset email per minute per account.
- **CSRF** is blocked by `SameSite` cookies plus requiring `Content-Type: application/json` on every write.
- **XSS:** user text is escaped before being put on the page.
- **Request bodies** are capped at 1 MB, and unknown JSON fields are rejected.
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

All endpoints except signup, login, logout and password reset require a login.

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

Secrets like `SMTP_PASSWORD` belong in environment variables, never in the code or the repository.

## Limitations and next steps

- It assumes Canadian residency since age 18, and that moves between TFSAs were direct transfers.
- The RRSP room comes from your NOA rather than being rebuilt from your income history.
- The next-dollar ranking is a rule of thumb, not financial advice.
- **Not yet built:** login rate limiting and two-factor authentication.
- **Next:** live market data, watchlists, paper trading and a portfolio view.
