package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestWatchlistEndpoints(t *testing.T) {
	ts := newTestServer(t)
	b := newBrowser(t, ts)
	b.signup("a@example.com")

	var list []string
	if code := b.call("GET", "/api/watchlist", "", &list); code != http.StatusOK || len(list) != 0 {
		t.Fatalf("new user's watchlist = %d %v", code, list)
	}
	b.call("PUT", "/api/watchlist/spy", "", &list)
	b.call("PUT", "/api/watchlist/AAPL", "", &list)
	b.call("PUT", "/api/watchlist/AAPL", "", &list) // twice is fine
	if fmt.Sprint(list) != "[SPY AAPL]" {
		t.Fatalf("after adding: %v", list)
	}
	b.call("DELETE", "/api/watchlist/SPY", "", &list)
	if fmt.Sprint(list) != "[AAPL]" {
		t.Fatalf("after removing: %v", list)
	}
}

func TestWatchlistRejectsBadSymbols(t *testing.T) {
	ts := newTestServer(t)
	b := newBrowser(t, ts)
	b.signup("a@example.com")
	var e map[string]string
	cases := map[string]int{
		"/api/watchlist/ZZZZ":    http.StatusNotFound,   // not a real stock
		"/api/watchlist/BAD!":    http.StatusBadRequest, // not a ticker
		"/api/watchlist/XEQT.TO": http.StatusNotFound,   // Canadian-only listing
	}
	for path, want := range cases {
		if code := b.call("PUT", path, "", nil); code != want {
			t.Errorf("PUT %s = %d, want %d", path, code, want)
		}
	}
	if code := b.call("PUT", "/api/watchlist/RY.TO", "", &e); code != http.StatusNotFound || !strings.Contains(e["error"], "RY") {
		t.Fatalf("RY.TO should point to RY: %d %v", code, e)
	}
	if code := b.call("DELETE", "/api/watchlist/MSFT", "", nil); code != http.StatusNotFound {
		t.Fatalf("removing a stock that isn't there = %d", code)
	}
}
