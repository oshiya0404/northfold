package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"time"
)

// After logging in, the browser keeps a random "session token" in a cookie
// and sends it with every request. That's how the server knows it's you
// without asking for your password each time.
const (
	CookieName = "northfold_session"
	SessionTTL = 7 * 24 * time.Hour // log in again after a week
)

// NewToken makes a random session token and its hash.
//   - token goes to the browser (in the cookie)
//   - hash goes in the database
//
// If the database ever leaks, the hashes can't be used as cookies.
func NewToken() (token, hash string, err error) {
	b := make([]byte, 32) // 256 random bits: impossible to guess
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, HashToken(token), nil
}

// HashToken is a plain SHA-256. Unlike passwords, tokens are already long
// and random, so a fast hash is enough; there's nothing to brute-force.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// SetCookie stores the token in the browser for `ttl` (e.g. 7 days).
// MaxAge counts from when the browser receives it, so it works even if the
// server's clock and the browser's clock disagree.
//   - HttpOnly: JavaScript can't read it, so injected scripts can't steal it
//   - Secure:   only sent over HTTPS (turned off for local http development)
//   - SameSite: not sent when another website submits a form to ours (blocks CSRF)
func SetCookie(w http.ResponseWriter, token string, ttl time.Duration, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(ttl.Seconds()),
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// ClearCookie logs the browser out by replacing the cookie with an expired one.
func ClearCookie(w http.ResponseWriter, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// TokenFrom reads the session token from a request ("" if there isn't one).
func TokenFrom(r *http.Request) string {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return ""
	}
	return c.Value
}
