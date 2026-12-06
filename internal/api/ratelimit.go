package api

import (
	"fmt"
	"math"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/oshiya0404/northfold/internal/ratelimit"
)

// How many attempts each form allows. Generous enough that a real person
// who mistypes never notices; far too slow for an automated guesser
// (5 guesses per 15 minutes is about 480 a day, not millions).
func newLimits(now func() time.Time) limits {
	return limits{
		loginEmail: ratelimit.New(5, 15*time.Minute, now),  // per account
		loginIP:    ratelimit.New(50, 15*time.Minute, now), // per IP: shared Wi-Fi (a campus) has many users
		signupIP:   ratelimit.New(10, time.Hour, now),
		forgotIP:   ratelimit.New(5, 15*time.Minute, now), // each one can send an email
		resetIP:    ratelimit.New(10, 15*time.Minute, now),
	}
}

// clientIP is the address the request came from.
//
// It deliberately ignores the X-Forwarded-For header: anyone can type any
// value into it, so trusting it would let an attacker pretend to be a new
// IP on every request. (Behind a trusted proxy you'd read the proxy's
// header instead, and only that.)
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// tooMany answers 429 Too Many Requests, with Retry-After in seconds
// (the standard header browsers and scripts understand).
func tooMany(w http.ResponseWriter, wait time.Duration) {
	secs := int(math.Ceil(wait.Seconds()))
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	mins := (secs + 59) / 60
	msg := fmt.Sprintf("Too many attempts. Try again in %d minute", mins)
	if mins != 1 {
		msg += "s"
	}
	writeErr(w, http.StatusTooManyRequests, fmt.Errorf("%s.", msg))
}
