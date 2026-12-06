package market

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// fakeAlpaca is a pretend Alpaca server that answers with recorded-style JSON,
// so these tests check our real request and parsing code with no keys and no internet.
func fakeAlpaca(t *testing.T) (*Alpaca, *int32) {
	t.Helper()
	var assetCalls int32
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v2/stocks/{sym}/snapshot", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("APCA-API-KEY-ID") != "key" || r.Header.Get("APCA-API-SECRET-KEY") != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Query().Get("feed") != "iex" {
			t.Errorf("feed = %q, want iex", r.URL.Query().Get("feed"))
		}
		switch r.PathValue("sym") {
		case "AAPL":
			fmt.Fprint(w, `{"symbol":"AAPL",
				"latestTrade":{"t":"2026-12-04T15:30:01.5Z","x":"V","p":231.475,"s":100},
				"dailyBar":{"t":"2026-12-04T05:00:00Z","o":229.9,"h":232.1,"l":229.5,"c":231.47,"v":1200000},
				"prevDailyBar":{"t":"2026-12-03T05:00:00Z","o":228.0,"h":230.4,"l":227.6,"c":229.71,"v":1500000}}`)
		case "EMPTY":
			fmt.Fprint(w, `{"symbol":"EMPTY"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	mux.HandleFunc("GET /v2/stocks/{sym}/bars", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("timeframe") != "5Min" || q.Get("adjustment") != "all" || q.Get("start") == "" {
			t.Errorf("unexpected bars query: %s", r.URL.RawQuery)
		}
		if q.Get("page_token") == "" { // first page, with a token pointing to page 2
			fmt.Fprint(w, `{"bars":[{"t":"2026-12-04T14:30:00Z","o":230,"h":230.5,"l":229.8,"c":230.25,"v":5000}],
				"symbol":"AAPL","next_page_token":"p2"}`)
			return
		}
		fmt.Fprint(w, `{"bars":[{"t":"2026-12-04T14:35:00Z","o":230.25,"h":231,"l":230.1,"c":230.9,"v":4200}],
			"symbol":"AAPL","next_page_token":null}`)
	})
	mux.HandleFunc("GET /v2/assets", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&assetCalls, 1)
		fmt.Fprint(w, `[
			{"symbol":"AAPL","name":"Apple Inc. Common Stock","exchange":"NASDAQ","tradable":true},
			{"symbol":"AAL","name":"American Airlines Group Inc.","exchange":"NASDAQ","tradable":true},
			{"symbol":"APLE","name":"Apple Hospitality REIT, Inc.","exchange":"NYSE","tradable":true},
			{"symbol":"OLDCO","name":"Applied Delisted Corp","exchange":"OTC","tradable":false}]`)
	})
	mux.HandleFunc("GET /v2/stocks/LIMIT/snapshot", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	a := NewAlpaca("key", "secret")
	a.DataURL, a.TradingURL = srv.URL, srv.URL
	return a, &assetCalls
}

func TestAlpacaQuote(t *testing.T) {
	a, _ := fakeAlpaca(t)
	q, err := a.Quote(context.Background(), "AAPL")
	if err != nil {
		t.Fatal(err)
	}
	// $231.475 rounds to 23148 cents; yesterday's close $229.71 = 22971.
	if q.Price != 23148 || q.PrevClose != 22971 || q.Source != "alpaca-iex" || q.Delayed {
		t.Fatalf("got %+v", q)
	}
	if q.Time.IsZero() {
		t.Fatal("quote time not parsed")
	}
}

func TestAlpacaErrors(t *testing.T) {
	a, _ := fakeAlpaca(t)
	ctx := context.Background()
	if _, err := a.Quote(ctx, "NOPE"); err != ErrUnknownSymbol {
		t.Errorf("404 should be ErrUnknownSymbol, got %v", err)
	}
	if _, err := a.Quote(ctx, "EMPTY"); err != ErrUnknownSymbol {
		t.Errorf("no trade data should be ErrUnknownSymbol, got %v", err)
	}
	if _, err := a.Quote(ctx, "LIMIT"); err == nil || !strings.Contains(err.Error(), "rate limit") {
		t.Errorf("429 should explain the rate limit, got %v", err)
	}
	if _, err := a.Quote(ctx, "SHOP.TO"); err != ErrUnknownSymbol {
		t.Errorf("Canadian tickers must not be sent to Alpaca, got %v", err)
	}
	a.Secret = "wrong"
	if _, err := a.Quote(ctx, "AAPL"); err == nil || !strings.Contains(err.Error(), "keys rejected") {
		t.Errorf("bad keys should say so, got %v", err)
	}
}

func TestAlpacaBarsFollowsPages(t *testing.T) {
	a, _ := fakeAlpaca(t)
	bars, err := a.Bars(context.Background(), "AAPL", Day)
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 2 || bars[0].Close != 23025 || bars[1].High != 23100 {
		t.Fatalf("bars from both pages expected, got %+v", bars)
	}
}

func TestAlpacaSearchCachesAssetList(t *testing.T) {
	a, calls := fakeAlpaca(t)
	ctx := context.Background()
	got, err := a.Search(ctx, "aapl")
	if err != nil || len(got) == 0 || got[0].Symbol != "AAPL" {
		t.Fatalf("exact ticker first, got %+v %v", got, err)
	}
	got, _ = a.Search(ctx, "apple")
	if len(got) != 2 { // Apple Inc. + Apple Hospitality; the non-tradable one is skipped
		t.Fatalf("name search = %+v", got)
	}
	a.Search(ctx, "aa")
	if n := atomic.LoadInt32(calls); n != 1 {
		t.Fatalf("asset list downloaded %d times, want once (cached)", n)
	}
}

func TestIsCanadian(t *testing.T) {
	for sym, want := range map[string]bool{"SHOP.TO": true, "ABC.V": true, "AAPL": false, "BRK.B": false} {
		if IsCanadian(sym) != want {
			t.Errorf("IsCanadian(%q) = %v", sym, !want)
		}
	}
}
