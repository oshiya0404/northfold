package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// send posts an order with an Idempotency-Key and returns status, body and
// whether the server says it replayed an earlier answer.
func send(t *testing.T, b *browser, key, body string) (int, map[string]any, bool) {
	t.Helper()
	req, _ := http.NewRequest("POST", b.ts.URL+"/api/orders", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	res, err := b.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var out map[string]any
	json.Unmarshal(raw, &out)
	return res.StatusCode, out, res.Header.Get("Idempotent-Replayed") == "true"
}

const buy10 = `{"symbol":"AAPL","side":"buy","type":"market","quantity":10}`

func TestRetryWithSameKeyBuysOnce(t *testing.T) {
	b, prices := newTradingServer(t)
	prices.set("AAPL", 200_00, 200_00)

	code1, first, replay1 := send(t, b, "order-abc-123", buy10)
	prices.set("AAPL", 210_00, 200_00) // the price moves before the retry
	code2, second, replay2 := send(t, b, "order-abc-123", buy10)

	if code1 != 201 || code2 != 201 || replay1 || !replay2 {
		t.Fatalf("codes %d/%d, replayed %v/%v: want 201 twice, only the second a replay", code1, code2, replay1, replay2)
	}
	if first["id"] != second["id"] || second["fillPriceCents"] != float64(200_00) {
		t.Fatalf("retry should return the SAME order at the first price: %v vs %v", first, second)
	}
	var p portfolio
	b.call("GET", "/api/portfolio", "", &p)
	if p.Positions[0].Quantity != 10 {
		t.Fatalf("own %d shares after a retried order, want 10 (not 20)", p.Positions[0].Quantity)
	}

	// A NEW key is a new order.
	send(t, b, "order-def-456", buy10)
	b.call("GET", "/api/portfolio", "", &p)
	if p.Positions[0].Quantity != 20 {
		t.Fatalf("a second, different order should buy again: %d shares", p.Positions[0].Quantity)
	}
}

func TestSameKeyDifferentOrderIsRefused(t *testing.T) {
	b, prices := newTradingServer(t)
	prices.set("AAPL", 200_00, 200_00)
	send(t, b, "order-abc-123", buy10)
	code, body, _ := send(t, b, "order-abc-123", `{"symbol":"AAPL","side":"buy","type":"market","quantity":99}`)
	if code != http.StatusUnprocessableEntity || !strings.Contains(body["error"].(string), "different request") {
		t.Fatalf("reused key = %d %v", code, body)
	}
}

func TestFailedOrderReplaysTheSameError(t *testing.T) {
	b, prices := newTradingServer(t)
	prices.set("AAPL", 200_00, 200_00)
	big := `{"symbol":"AAPL","side":"buy","type":"market","quantity":1000}` // $200,000 > $100,000
	c1, _, _ := send(t, b, "too-big-order", big)
	c2, _, replayed := send(t, b, "too-big-order", big)
	if c1 != 422 || c2 != 422 || !replayed {
		t.Fatalf("codes %d/%d replayed %v", c1, c2, replayed)
	}
}

func TestBadKeysAndNoKey(t *testing.T) {
	b, prices := newTradingServer(t)
	prices.set("AAPL", 200_00, 200_00)
	for _, key := range []string{"short", "has spaces in it", strings.Repeat("x", 101), "semi;colon;key"} {
		if code, _, _ := send(t, b, key, buy10); code != http.StatusBadRequest {
			t.Errorf("key %q = %d, want 400", key, code)
		}
	}
	// No key at all still works (just without retry protection).
	if code, _, _ := send(t, b, "", buy10); code != http.StatusCreated {
		t.Fatalf("no key = %d", code)
	}
}

// The real-world bug: the same request arrives twice AT THE SAME TIME
// (a retry fired before the first answer). Exactly one order may happen.
func TestSimultaneousRetriesBuyOnce(t *testing.T) {
	b, prices := newTradingServer(t)
	prices.set("AAPL", 200_00, 200_00)
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			send(t, b, "same-key-for-all", buy10)
		}()
	}
	wg.Wait()
	var orders []map[string]any
	b.call("GET", "/api/orders", "", &orders)
	if len(orders) != 1 {
		t.Fatalf("%d orders from 10 copies of one request, want 1", len(orders))
	}
}
