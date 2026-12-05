// Command northfold starts the web server.
//
// Run it with:  go run ./cmd/northfold
// Then open:    http://localhost:8080
package main

import (
	"log"
	"net/http"
)

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok"))
	})

	addr := ":8080"
	log.Printf("Northfold running on http://localhost%s", addr)
	log.Fatal(http.ListenAndServe(addr, mux))
}
