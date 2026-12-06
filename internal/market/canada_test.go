package market

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestCanadianTickersPointToUSListing(t *testing.T) {
	p := New("", "") // no keys -> simulator, still guarded
	_, err := p.Quote(context.Background(), "CNR.TO")
	var ce *CanadianError
	if !errors.As(err, &ce) || ce.USSymbol != "CNI" || !strings.Contains(err.Error(), "CNI") {
		t.Fatalf("CNR.TO should point to CNI, got %v", err)
	}
	_, err = p.Bars(context.Background(), "XEQT.TO", Day)
	if !errors.As(err, &ce) || ce.USSymbol != "" {
		t.Fatalf("XEQT.TO has no US listing, got %v", err)
	}
}

func TestSearchingTorontoTickerFindsUSListing(t *testing.T) {
	p := New("", "")
	got, err := p.Search(context.Background(), "shop.to")
	if err != nil || len(got) == 0 || got[0].Symbol != "SHOP" {
		t.Fatalf("searching shop.to should find SHOP, got %+v %v", got, err)
	}
}

func TestUSTickersPassThrough(t *testing.T) {
	p := New("", "")
	q, err := p.Quote(context.Background(), "RY")
	if err != nil || q.Price <= 0 {
		t.Fatalf("RY should be priced, got %+v %v", q, err)
	}
}

func TestNewPicksProvider(t *testing.T) {
	if New("", "").Name() != "simulated" {
		t.Error("no keys should mean the simulator")
	}
	if New("id", "").Name() != "simulated" {
		t.Error("half the keys should still mean the simulator")
	}
	if New("id", "secret").Name() != "alpaca-iex" {
		t.Error("both keys should mean live Alpaca data")
	}
}
