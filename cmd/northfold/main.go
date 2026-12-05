// Command northfold starts the web server.
//
// Run it with:  go run ./cmd/northfold
// Then open:    http://localhost:8080
package main

import (
	"log"
	"net/http"
	"os"

	"github.com/oshiya0404/northfold/internal/api"
	"github.com/oshiya0404/northfold/internal/store"
)

func main() {
	dataFile := getenv("NORTHFOLD_DATA", "data/northfold.json")
	st, err := store.Open(dataFile)
	if err != nil {
		log.Fatal(err)
	}

	addr := ":" + getenv("PORT", "8080")
	log.Printf("Northfold running on http://localhost%s (data: %s)", addr, dataFile)
	log.Fatal(http.ListenAndServe(addr, api.New(st).Routes()))
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
