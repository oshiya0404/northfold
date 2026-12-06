package api

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/oshiya0404/northfold/internal/market"
)

func TestMarketNeedsLogin(t *testing.T) {
	ts := newTestServer(t)
	anon := newBrowser(t, ts)
	for _, p := range []string{"/api/market/quote/AAPL", "/api/market/bars/AAPL", "/api/market/search?q=a", "/api/market/stream?symbols=AAPL"} {
		if code := anon.call("GET", p, "", nil); code != http.StatusUnauthorized {
			t.Errorf("%s without login = %d", p, code)
		}
	}
}

func TestQuoteBarsSearch(t *testing.T) {
	ts := newTestServer(t)
	b := newBrowser(t, ts)
	b.signup("a@example.com")

	var q struct {
		Symbol      string  `json:"symbol"`
		Price       int64   `json:"priceCents"`
		ChangeCents int64   `json:"changeCents"`
		ChangePct   float64 `json:"changePct"`
		Source      string  `json:"source"`
	}
	if code := b.call("GET", "/api/market/quote/aapl", "", &q); code != http.StatusOK || q.Symbol != "AAPL" || q.Price <= 0 || q.Source != "simulated" {
		t.Fatalf("quote = %d %+v", code, q)
	}

	var chart struct {
		Bars []market.Bar `json:"bars"`
	}
	if code := b.call("GET", "/api/market/bars/SPY?range=1M", "", &chart); code != http.StatusOK || len(chart.Bars) == 0 {
		t.Fatalf("bars = %d, %d bars", code, len(chart.Bars))
	}

	var found []market.Asset
	b.call("GET", "/api/market/search?q=bank", "", &found)
	if len(found) != 2 {
		t.Fatalf("search bank = %+v", found)
	}
}

func TestMarketErrors(t *testing.T) {
	ts := newTestServer(t)
	b := newBrowser(t, ts)
	b.signup("a@example.com")
	var e map[string]string
	cases := []struct {
		path string
		want int
	}{
		{"/api/market/quote/ZZZZ", http.StatusNotFound},            // unknown
		{"/api/market/quote/AAPL;DROP", http.StatusBadRequest},     // not a ticker
		{"/api/market/bars/AAPL?range=10Y", http.StatusBadRequest}, // bad range
		{"/api/market/stream?symbols=", http.StatusBadRequest},     // nothing to stream
	}
	for _, c := range cases {
		if code := b.call("GET", c.path, "", nil); code != c.want {
			t.Errorf("%s = %d, want %d", c.path, code, c.want)
		}
	}
	if code := b.call("GET", "/api/market/quote/CNR.TO", "", &e); code != http.StatusNotFound || !strings.Contains(e["error"], "CNI") {
		t.Fatalf("CNR.TO should suggest CNI: %d %v", code, e)
	}
}

func TestLiveStreamSendsQuotes(t *testing.T) {
	ts, srv := newTestServerWithHandle(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv.StartMarket(ctx)

	b := newBrowser(t, ts)
	b.signup("a@example.com")

	req, _ := http.NewRequest("GET", ts.URL+"/api/market/stream?symbols=AAPL,SPY", nil)
	reqCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	res, err := b.c.Do(req.WithContext(reqCtx))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}

	seen := map[string]bool{}
	sc := bufio.NewScanner(res.Body)
	for sc.Scan() && len(seen) < 2 {
		line := sc.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var q struct {
			Symbol string `json:"symbol"`
			Price  int64  `json:"priceCents"`
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &q); err != nil || q.Price <= 0 {
			t.Fatalf("bad event %q", line)
		}
		seen[q.Symbol] = true
	}
	if !seen["AAPL"] || !seen["SPY"] {
		t.Fatalf("streamed symbols: %v", seen)
	}
}
