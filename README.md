# Northfold

**Your TFSA, FHSA and RRSP room across every bank, in one place, with a warning *before* a deposit puts you over the limit.**

![Dashboard](docs/dashboard.png)

## Why

Contribution room belongs to **you**, not to a bank. Most people spread their TFSA, FHSA and RRSP across more than one bank or brokerage, and each app only sees its own deposits. Common investing apps tell you to check your CRA account instead of tracking your room, and the CRA's own numbers can be months out of date. Go over the limit and the CRA charges **1% of the excess every month**.

Northfold combines deposits from every institution and applies the CRA rules itself.

## Features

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
cmd/northfold/     main.go: starts the server
internal/rules/    the CRA math (pure functions, no web or database code)
internal/store/    MODEL: accounts, transactions, profile → one JSON file
internal/api/      CONTROLLER: REST endpoints, JSON in and out
web/               VIEW: HTML, CSS and JS, embedded into the Go binary
```

- **Go, standard library only (zero dependencies).** The 1.22 router (`"POST /api/check"`), `encoding/json`, `embed`, and `httptest` for API tests.
- **Money is stored in integer cents**, never floats.
- **Rules are pure functions**, so every CRA rule has its own unit test.
- **The JSON file is written atomically** (temp file + rename), so a crash can't corrupt it. A mutex makes the store safe across concurrent requests.
- **The store sits behind its own methods**, so PostgreSQL can replace the JSON file without touching the rules or the API.
- **CI** runs `gofmt`, `go vet` and `go test -race` on every push.

| Endpoint | Purpose |
|---|---|
| `GET/PUT /api/profile` | Birth year, FHSA open year, RRSP limit from your NOA |
| `GET/POST /api/accounts` | Accounts at any institution |
| `GET/POST /api/transactions`, `DELETE /api/transactions/{id}` | Deposits and withdrawals |
| `GET /api/summary?year=` | Room in each account type |
| `POST /api/check` | What happens if I deposit this? |
| `GET /api/suggest?incomeCents=&firstHome=` | Where should my next dollar go? |

## Run it

```bash
go run ./cmd/northfold      # open http://localhost:8080
go test ./...
```

Your data stays on your computer in `data/northfold.json`, which is excluded from Git.

## Limitations and next steps

- It assumes Canadian residency since age 18, and that moves between TFSAs were direct transfers.
- The RRSP room comes from your NOA rather than being rebuilt from your income history.
- The next-dollar ranking is a rule of thumb, not financial advice.
- **Next:** PostgreSQL, user accounts, CSV import of bank statements, and a net-worth view.
