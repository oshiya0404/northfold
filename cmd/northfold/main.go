// Command northfold starts the web server.
//
// Run it with:  go run ./cmd/northfold
// Then open:    http://localhost:8080
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/oshiya0404/northfold/internal/api"
	"github.com/oshiya0404/northfold/internal/db"
	"github.com/oshiya0404/northfold/internal/mail"
	"github.com/oshiya0404/northfold/internal/market"
	"github.com/oshiya0404/northfold/internal/store"
)

func main() {
	dbPath := getenv("NORTHFOLD_DB", "data/northfold.db")
	if err := os.MkdirAll("data", 0o755); err != nil {
		log.Fatal(err)
	}
	conn, err := db.Open(dbPath)
	if err != nil {
		log.Fatal(err)
	}
	defer conn.Close()
	st := store.NewDB(conn)

	// Clean up expired logins once an hour, in the background (a goroutine).
	go func() {
		for range time.Tick(time.Hour) {
			if n, err := st.DeleteExpiredSessions(time.Now()); err == nil && n > 0 {
				log.Printf("removed %d expired sessions", n)
			}
		}
	}()

	// Over plain http://localhost, cookies can't be "Secure". Set
	// NORTHFOLD_SECURE_COOKIES=true when deployed behind HTTPS.
	secure := os.Getenv("NORTHFOLD_SECURE_COOKIES") == "true"

	// Email: with SMTP_HOST set, reset links are really emailed. Without it
	// (local development) they're printed in this terminal instead.
	var mailer mail.Mailer = mail.LogMailer{}
	if host := os.Getenv("SMTP_HOST"); host != "" {
		mailer = mail.SMTP{
			Host:     host,
			Port:     getenv("SMTP_PORT", "587"),
			Username: os.Getenv("SMTP_USERNAME"),
			Password: os.Getenv("SMTP_PASSWORD"),
			From:     getenv("SMTP_FROM", os.Getenv("SMTP_USERNAME")),
		}
	}

	// Market data: live from Alpaca when both keys are set, simulated otherwise.
	prices := market.New(os.Getenv("ALPACA_KEY_ID"), os.Getenv("ALPACA_SECRET_KEY"))
	log.Printf("market data source: %s", prices.Name())

	addr := ":" + getenv("PORT", "8080")
	srv := api.New(st, api.Config{
		SecureCookies: secure,
		BaseURL:       getenv("NORTHFOLD_BASE_URL", "http://localhost"+addr),
		Mailer:        mailer,
		Market:        prices,
	})
	srv.StartMarket(context.Background())
	log.Printf("Northfold running on http://localhost%s (database: %s)", addr, dbPath)
	log.Fatal(http.ListenAndServe(addr, srv.Routes()))
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
