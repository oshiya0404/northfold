package api

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func stringsReader(s string) io.Reader { return strings.NewReader(s) }

func login(b *browser, email, password string) int {
	return b.call("POST", "/api/login", `{"email":"`+email+`","password":"`+password+`"}`, nil)
}

func TestLoginLocksAfterFiveTries(t *testing.T) {
	ts, srv := newTestServerWithHandle(t)
	b := newBrowser(t, ts)
	b.signup("a@example.com")
	start := srv.now()

	for i := range 5 {
		if code := login(b, "a@example.com", "wrong password"); code != http.StatusUnauthorized {
			t.Fatalf("wrong try %d = %d", i+1, code)
		}
	}
	// 6th try is refused even with the RIGHT password: the guesser can't
	// tell whether they finally got it.
	if code := login(b, "A@Example.com ", "correct horse"); code != http.StatusTooManyRequests {
		t.Fatalf("6th try = %d, want 429 (and email case/spaces must not dodge the limit)", code)
	}
	// Same answer for an email that doesn't exist, so the lock doesn't
	// reveal which emails have accounts.
	for range 5 {
		login(b, "nobody@example.com", "x")
	}
	if code := login(b, "nobody@example.com", "x"); code != http.StatusTooManyRequests {
		t.Fatalf("unknown email after 5 tries = %d, want 429", code)
	}

	// 15 minutes later it works again.
	srv.now = func() time.Time { return start.Add(16 * time.Minute) }
	if code := login(b, "a@example.com", "correct horse"); code != http.StatusOK {
		t.Fatalf("after waiting = %d", code)
	}
}

func TestSuccessfulLoginResetsTheCount(t *testing.T) {
	ts := newTestServer(t)
	b := newBrowser(t, ts)
	b.signup("a@example.com")
	for range 4 {
		login(b, "a@example.com", "typo")
	}
	login(b, "a@example.com", "correct horse") // 5th attempt succeeds and clears the count
	for i := range 4 {
		if code := login(b, "a@example.com", "typo"); code != http.StatusUnauthorized {
			t.Fatalf("try %d after a good login = %d, want 401 (count should restart)", i+1, code)
		}
	}
}

func TestRetryAfterHeaderAndMessage(t *testing.T) {
	ts := newTestServer(t)
	b := newBrowser(t, ts)
	for range 5 {
		login(b, "a@example.com", "x")
	}
	res, err := b.c.Post(ts.URL+"/api/login", "application/json",
		stringsReader(`{"email":"a@example.com","password":"x"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusTooManyRequests || res.Header.Get("Retry-After") != "900" {
		t.Fatalf("status %d, Retry-After %q, want 429 and 900 seconds", res.StatusCode, res.Header.Get("Retry-After"))
	}
}

func TestForgotPasswordIsLimited(t *testing.T) {
	ts := newTestServer(t)
	b := newBrowser(t, ts)
	for i := range 5 {
		if code := b.call("POST", "/api/password/forgot", `{"email":"a@example.com"}`, nil); code != http.StatusOK {
			t.Fatalf("request %d = %d", i+1, code)
		}
	}
	if code := b.call("POST", "/api/password/forgot", `{"email":"a@example.com"}`, nil); code != http.StatusTooManyRequests {
		t.Fatalf("6th reset request = %d, want 429", code)
	}
}

func TestSpoofedForwardedForIsIgnored(t *testing.T) {
	ts := newTestServer(t)
	b := newBrowser(t, ts)
	try := func(fakeIP string) int {
		req, _ := http.NewRequest("POST", ts.URL+"/api/password/forgot", stringsReader(`{"email":"a@example.com"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-For", fakeIP) // pretending to be someone new each time
		res, err := b.c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	for i := range 5 {
		try("10.0.0." + string(rune('1'+i)))
	}
	if code := try("10.0.0.99"); code != http.StatusTooManyRequests {
		t.Fatalf("a fake X-Forwarded-For dodged the limit: %d", code)
	}
}
