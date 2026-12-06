// Command northfold starts the web server.
//
// Run it with:  go run ./cmd/northfold
// Then open:    http://localhost:8080
package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"github.com/oshiya0404/northfold/internal/api"
	"github.com/oshiya0404/northfold/internal/db"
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

	addr := ":" + getenv("PORT", "8080")
	log.Printf("Northfold running on http://localhost%s (database: %s)", addr, dbPath)
	log.Fatal(http.ListenAndServe(addr, api.New(st, secure).Routes()))
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
