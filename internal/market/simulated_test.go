package market

import (
	"context"
	"testing"
	"time"
)

// A fixed moment so every run gives the same numbers.
var fixed = time.Date(2026, 12, 4, 15, 30, 0, 0, time.UTC) // a Friday, 10:30 am in New York

func newSim() *Simulated {
	return &Simulated{Now: func() time.Time { return fixed }}
}

func TestQuoteIsDeterministicAndSane(t *testing.T) {
	s := newSim()
	a, err := s.Quote(context.Background(), "AAPL")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := s.Quote(context.Background(), "AAPL")
	if a != b {
		t.Fatal("same symbol at the same minute must give the same quote")
	}
	// Base price is $230; the simulation stays within about ±15%.
	if a.Price < 19500 || a.Price > 26500 || a.PrevClose <= 0 || a.Source != "simulated" {
		t.Fatalf("implausible quote %+v", a)
	}
}

func TestPricesMoveOverTime(t *testing.T) {
	s := newSim()
	first, _ := s.Quote(context.Background(), "NVDA")
	s.Now = func() time.Time { return fixed.Add(3 * time.Hour) }
	later, _ := s.Quote(context.Background(), "NVDA")
	if first.Price == later.Price {
		t.Fatal("price never moves")
	}
}

func TestBarsAreValidCandles(t *testing.T) {
	s := newSim()
	want := map[Range]int{Day: 288, Week: 336, Month: 372, Year: 366}
	for r, n := range want {
		bars, err := s.Bars(context.Background(), "SHOP.TO", r)
		if err != nil {
			t.Fatal(err)
		}
		if len(bars) != n {
			t.Errorf("%s: %d bars, want %d", r, len(bars), n)
		}
		for i, b := range bars {
			if b.Low > b.Open || b.Low > b.Close || b.High < b.Open || b.High < b.Close || b.Low <= 0 {
				t.Fatalf("%s bar %d is not a valid candle: %+v", r, i, b)
			}
			if i > 0 && !b.Time.After(bars[i-1].Time) {
				t.Fatalf("%s bars out of order at %d", r, i)
			}
		}
	}
}

func TestChartEndsAtTheLiveQuote(t *testing.T) {
	s := newSim()
	q, _ := s.Quote(context.Background(), "SPY")
	bars, _ := s.Bars(context.Background(), "SPY", Day)
	last := bars[len(bars)-1].Close
	if d := last - q.Price; d < -100 || d > 100 { // within $1: the chart and the quote agree
		t.Fatalf("chart ends at %d but quote is %d", last, q.Price)
	}
}

func TestUnknownSymbolAndBadRange(t *testing.T) {
	s := newSim()
	if _, err := s.Quote(context.Background(), "ZZZZ"); err != ErrUnknownSymbol {
		t.Errorf("quote: %v", err)
	}
	if _, err := s.Bars(context.Background(), "AAPL", "5Y"); err == nil {
		t.Error("5Y range should be rejected")
	}
}

func TestSearchRanksExactTickerFirst(t *testing.T) {
	s := newSim()
	got, _ := s.Search(context.Background(), "td")
	if len(got) == 0 || got[0].Symbol != "TD.TO" {
		t.Fatalf("searching 'td' should put TD.TO first, got %+v", got)
	}
	got, _ = s.Search(context.Background(), "bank")
	if len(got) != 2 {
		t.Fatalf("'bank' should match RBC and TD by name, got %+v", got)
	}
	if got, _ := s.Search(context.Background(), "   "); len(got) != 0 {
		t.Fatal("empty search should return nothing")
	}
}

func TestNormalizeSymbol(t *testing.T) {
	good := map[string]string{" shop.to ": "SHOP.TO", "aapl": "AAPL", "BRK.B": "BRK.B"}
	for in, want := range good {
		if got, err := NormalizeSymbol(in); err != nil || got != want {
			t.Errorf("%q -> %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "AAPL; DROP", "../etc", "TOOLONGSYMBOL", "A.B.C"} {
		if _, err := NormalizeSymbol(bad); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
}

func TestChangePct(t *testing.T) {
	q := Quote{Price: 10150, PrevClose: 10000}
	if q.Change() != 150 || q.ChangePct() != 1.5 {
		t.Fatalf("got %d, %.2f%%", q.Change(), q.ChangePct())
	}
	if (Quote{Price: 5}).ChangePct() != 0 {
		t.Fatal("no previous close should mean 0%, not a crash")
	}
}
