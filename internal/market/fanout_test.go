package market

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// countingProvider counts calls to the data provider, and moves the price
// by a cent on every call so each poll is a real update worth sending.
type countingProvider struct {
	Provider
	calls atomic.Int64
}

func (c *countingProvider) Quote(ctx context.Context, s string) (Quote, error) {
	n := c.calls.Add(1)
	return Quote{Symbol: s, Price: 100_00 + n, PrevClose: 100_00, Time: time.Now()}, nil
}

// The point of the hub, measured: 500 viewers watching the same stock
// cost the same number of data-provider calls as ONE viewer would.
func TestFanOut500ViewersOneFeed(t *testing.T) {
	p := &countingProvider{Provider: NewSimulated()}
	h := NewHub(p)
	// Speed time up for the test: poll every 50ms (real: every 3s or more).
	h.minInterval, h.callsPerMinute = 50*time.Millisecond, 1200
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go h.Run(ctx)

	const viewers = 500
	var delivered atomic.Int64
	var wg sync.WaitGroup
	for range viewers {
		sub := h.Subscribe([]string{"AAPL"})
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-sub.C:
					delivered.Add(1)
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	time.Sleep(time.Second)
	cancel()
	wg.Wait()

	calls := p.calls.Load()
	t.Logf("%d viewers received %d quotes from %d provider calls (%.0f deliveries per call)",
		viewers, delivered.Load(), calls, float64(delivered.Load())/float64(calls))
	// Polling every 50ms for 1s is about 20 calls. Without the hub, every
	// viewer polling on its own would be about 500 × 20 = 10,000.
	if calls > 30 {
		t.Fatalf("%d provider calls for one stock: viewers are not sharing the feed", calls)
	}
	if delivered.Load() < viewers*10 {
		t.Fatalf("only %d quotes delivered to %d viewers", delivered.Load(), viewers)
	}
}
