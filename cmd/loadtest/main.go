// Command loadtest sends realistic traffic to a running Northfold server
// and reports how fast it answers.
//
//	go run ./cmd/northfold                     # in one terminal
//	go run ./cmd/loadtest -duration 20s        # in another
//
// It signs up a few test users, then many workers at once keep doing what
// a real user does: look at their portfolio (most often), place small buy
// and sell orders, and check their order history. At the end it prints
// requests per second and latency percentiles for each kind of request.
//
// p50 is the typical (median) response time; p95 means 95% of requests
// were faster than this; p99 is the slow tail users occasionally feel.
package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"os"
	"slices"
	"sync"
	"time"
)

type result struct {
	kind    string
	latency time.Duration
	status  int
}

func main() {
	base := flag.String("url", "http://localhost:8080", "server to test")
	users := flag.Int("users", 8, "test accounts (sign-ups are limited to 10 per hour per IP)")
	workers := flag.Int("workers", 32, "requests in flight at once")
	duration := flag.Duration("duration", 20*time.Second, "how long to run")
	flag.Parse()

	// Each test user gets their own cookie jar: like separate browsers.
	run := hex.EncodeToString(randomBytes(4))
	clients := make([]*http.Client, *users)
	for i := range clients {
		jar, _ := cookiejar.New(nil)
		clients[i] = &http.Client{Jar: jar, Timeout: 10 * time.Second}
		email := fmt.Sprintf("loadtest-%s-%d@example.com", run, i)
		if code, _ := do(clients[i], "POST", *base+"/api/signup", `{"email":"`+email+`","password":"load test password"}`, nil); code != http.StatusCreated {
			log.Fatalf("sign-up %d failed with status %d (is the server running? sign-ups are limited to 10/hour per IP)", i, code)
		}
	}

	results := make(chan result, 10_000)
	stop := time.Now().Add(*duration)
	var wg sync.WaitGroup
	for w := range *workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := clients[w%*users]
			for i := 0; time.Now().Before(stop); i++ {
				var kind, method, path, body string
				var headers map[string]string
				switch i % 10 {
				case 0, 1, 2, 3, 4, 5: // 60%: look at the portfolio
					kind, method, path = "GET /api/portfolio", "GET", "/api/portfolio"
				case 6, 7, 8: // 30%: place a 1-share order, alternating buy and sell
					side := "buy"
					if (i/10)%2 == 1 {
						side = "sell"
					}
					kind, method, path = "POST /api/orders", "POST", "/api/orders"
					body = `{"symbol":"SPY","side":"` + side + `","type":"market","quantity":1}`
					headers = map[string]string{"Idempotency-Key": hex.EncodeToString(randomBytes(16))}
				case 9: // 10%: order history
					kind, method, path = "GET /api/orders", "GET", "/api/orders"
				}
				start := time.Now()
				code, _ := do(c, method, *base+path, body, headers)
				results <- result{kind, time.Since(start), code}
			}
		}()
	}
	go func() { wg.Wait(); close(results) }()

	byKind := map[string][]time.Duration{}
	codes := map[int]int{}
	total := 0
	for r := range results {
		byKind[r.kind] = append(byKind[r.kind], r.latency)
		codes[r.status]++
		total++
	}

	fmt.Printf("\n%d requests in %v from %d workers (%d users): %.0f requests/second\n",
		total, *duration, *workers, *users, float64(total)/duration.Seconds())
	fmt.Printf("status codes: %v\n\n", codes)
	fmt.Printf("%-22s %8s %9s %9s %9s\n", "request", "count", "p50", "p95", "p99")
	kinds := make([]string, 0, len(byKind))
	for k := range byKind {
		kinds = append(kinds, k)
	}
	slices.Sort(kinds)
	for _, k := range kinds {
		l := byKind[k]
		slices.Sort(l)
		fmt.Printf("%-22s %8d %9v %9v %9v\n", k, len(l), pct(l, 50), pct(l, 95), pct(l, 99))
	}
	if codes[500]+codes[502]+codes[0] > 0 {
		os.Exit(1) // server errors or timeouts: fail loudly
	}
}

// pct returns the p-th percentile of sorted latencies, rounded for reading.
func pct(sorted []time.Duration, p int) time.Duration {
	i := min(len(sorted)-1, len(sorted)*p/100)
	return sorted[i].Round(10 * time.Microsecond)
}

func do(c *http.Client, method, url, body string, headers map[string]string) (int, []byte) {
	req, err := http.NewRequest(method, url, bytes.NewBufferString(body))
	if err != nil {
		return 0, nil
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := c.Do(req)
	if err != nil {
		return 0, nil // network error or timeout
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}
