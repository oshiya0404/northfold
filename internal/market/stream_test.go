package market

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// tickingProvider returns a new price on every call, so the hub always has news.
type tickingProvider struct{ calls int64 }

func (p *tickingProvider) Name() string { return "ticking" }
func (p *tickingProvider) Quote(ctx context.Context, sym string) (Quote, error) {
	n := atomic.AddInt64(&p.calls, 1)
	return Quote{Symbol: sym, Price: 10000 + n, PrevClose: 10000}, nil
}
func (p *tickingProvider) Bars(context.Context, string, Range) ([]Bar, error) { return nil, nil }
func (p *tickingProvider) Search(context.Context, string) ([]Asset, error)    { return nil, nil }

func receive(t *testing.T, s *Subscription) Quote {
	t.Helper()
	select {
	case q := <-s.C:
		return q
	case <-time.After(2 * time.Second):
		t.Fatal("no quote received")
		return Quote{}
	}
}

func nothing(t *testing.T, s *Subscription) {
	t.Helper()
	select {
	case q := <-s.C:
		t.Fatalf("unexpected quote %+v", q)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestIntervalStaysWithinBudget(t *testing.T) {
	h := NewHub(&tickingProvider{})
	cases := map[int]time.Duration{1: 3 * time.Second, 10: 4 * time.Second, 30: 12 * time.Second}
	for n, want := range cases {
		if got := h.interval(n); got != want {
			t.Errorf("%d symbols: every %v, want %v", n, got, want)
		}
		if calls := float64(n) * float64(time.Minute) / float64(h.interval(n)); calls > 150 {
			t.Errorf("%d symbols would make %.0f calls/min", n, calls)
		}
	}
}

func TestPublishGoesOnlyToWatchers(t *testing.T) {
	h := NewHub(&tickingProvider{})
	apple := h.Subscribe([]string{"AAPL"})
	spy := h.Subscribe([]string{"SPY"})

	h.publish(Quote{Symbol: "AAPL", Price: 100})
	if q := receive(t, apple); q.Price != 100 {
		t.Fatalf("got %+v", q)
	}
	nothing(t, spy)

	h.publish(Quote{Symbol: "AAPL", Price: 100}) // same price again
	nothing(t, apple)
}

func TestNewSubscriberGetsLastPriceImmediately(t *testing.T) {
	h := NewHub(&tickingProvider{})
	h.publish(Quote{Symbol: "NVDA", Price: 14000})
	late := h.Subscribe([]string{"NVDA"})
	if q := receive(t, late); q.Price != 14000 {
		t.Fatalf("got %+v", q)
	}
}

func TestSlowSubscriberDoesNotBlock(t *testing.T) {
	h := NewHub(&tickingProvider{})
	h.Subscribe([]string{"AAPL"}) // never reads its channel
	done := make(chan struct{})
	go func() {
		for i := 0; i < 500; i++ { // far more than the channel holds
			h.publish(Quote{Symbol: "AAPL", Price: Cents(i + 1)})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("publish blocked on a slow subscriber")
	}
}

func TestRunStreamsAndStops(t *testing.T) {
	p := &tickingProvider{}
	h := NewHub(p)
	h.minInterval = 10 * time.Millisecond
	h.callsPerMinute = 1_000_000 // no throttling in the test

	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { h.Run(ctx); close(stopped) }()

	s := h.Subscribe([]string{"AAPL"})
	first, second := receive(t, s), receive(t, s)
	if second.Price <= first.Price {
		t.Fatalf("prices should keep updating: %d then %d", first.Price, second.Price)
	}
	h.Unsubscribe(s)

	cancel()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop after cancel")
	}
}

func TestOnlyWatchedSymbolsAreFetched(t *testing.T) {
	p := &tickingProvider{}
	h := NewHub(p)
	h.minInterval = 10 * time.Millisecond
	h.callsPerMinute = 1_000_000
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go h.Run(ctx)

	time.Sleep(50 * time.Millisecond) // nobody watching yet
	if n := atomic.LoadInt64(&p.calls); n != 0 {
		t.Fatalf("made %d calls with no viewers", n)
	}
}

// Many tabs opening and closing while prices stream. Run with -race to
// prove the locking is correct.
func TestManySubscribersConcurrently(t *testing.T) {
	h := NewHub(&tickingProvider{})
	h.minInterval = time.Millisecond
	h.callsPerMinute = 1_000_000
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go h.Run(ctx)

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s := h.Subscribe([]string{"AAPL", "SPY", []string{"MSFT", "TSLA"}[i%2]})
			select { // (t.Fatal isn't allowed outside the test's own goroutine)
			case <-s.C:
			case <-time.After(2 * time.Second):
				t.Error("a subscriber got no quote")
			}
			h.Unsubscribe(s)
		}(i)
	}
	wg.Wait()
}

func TestNewViewersGetPricesWithoutWaiting(t *testing.T) {
	p := &tickingProvider{}
	h := NewHub(p)
	h.minInterval = time.Hour // the regular schedule would make us wait an hour
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go h.Run(ctx)
	time.Sleep(20 * time.Millisecond)

	s := h.Subscribe([]string{"AAPL"})
	receive(t, s) // arrives right away thanks to the wake-up

	before := atomic.LoadInt64(&p.calls)
	for i := 0; i < 20; i++ { // 20 more tabs on the same stock
		h.Subscribe([]string{"AAPL"})
	}
	time.Sleep(50 * time.Millisecond)
	if extra := atomic.LoadInt64(&p.calls) - before; extra != 0 {
		t.Fatalf("already-priced stock was fetched %d extra times", extra)
	}
}
