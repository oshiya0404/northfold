package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestTokensAreUniqueAndLong(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 1000; i++ {
		tok, _, err := NewToken()
		if err != nil {
			t.Fatal(err)
		}
		if len(tok) < 43 { // 32 bytes in base64 = 43 characters
			t.Fatalf("token too short: %q", tok)
		}
		if seen[tok] {
			t.Fatal("duplicate token")
		}
		seen[tok] = true
	}
}

func TestDatabaseStoresHashNotToken(t *testing.T) {
	tok, hash, _ := NewToken()
	if hash == tok {
		t.Fatal("hash equals the token")
	}
	if HashToken(tok) != hash {
		t.Fatal("hashing the same token must give the same hash (that's how we look it up)")
	}
}

func TestCookieIsHardened(t *testing.T) {
	rec := httptest.NewRecorder()
	SetCookie(rec, "abc", time.Hour, true)
	c := rec.Result().Cookies()[0]
	if c.Name != CookieName || c.Value != "abc" || c.MaxAge != 3600 {
		t.Fatalf("unexpected cookie %+v", c)
	}
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
		t.Fatalf("cookie missing protections: %+v", c)
	}
}

func TestClearCookieExpiresIt(t *testing.T) {
	rec := httptest.NewRecorder()
	ClearCookie(rec, false)
	c := rec.Result().Cookies()[0]
	if c.MaxAge >= 0 || c.Value != "" {
		t.Fatalf("logout cookie should be empty and expired: %+v", c)
	}
}

func TestTokenFromRequest(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	if TokenFrom(r) != "" {
		t.Fatal("no cookie should mean no token")
	}
	r.AddCookie(&http.Cookie{Name: CookieName, Value: "xyz"})
	if TokenFrom(r) != "xyz" {
		t.Fatal("token not read from cookie")
	}
}
