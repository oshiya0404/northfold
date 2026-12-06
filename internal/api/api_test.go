package api

import (
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oshiya0404/northfold/internal/db"
	"github.com/oshiya0404/northfold/internal/store"
)

// newTestServer runs the real router on a throwaway database, with "today"
// fixed to June 2026 so results don't change as the calendar moves.
func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	srv := New(store.NewDB(conn), false)
	srv.now = func() time.Time { return time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC) }
	ts := httptest.NewServer(srv.Routes())
	t.Cleanup(ts.Close)
	return ts
}

// browser is a client with its own cookie jar, like one person's browser.
type browser struct {
	t  *testing.T
	ts *httptest.Server
	c  *http.Client
}

func newBrowser(t *testing.T, ts *httptest.Server) *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{t, ts, &http.Client{Jar: jar}}
}

func (b *browser) call(method, path, body string, out any) int {
	b.t.Helper()
	req, _ := http.NewRequest(method, b.ts.URL+path, strings.NewReader(body))
	if method != "GET" {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := b.c.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	if out != nil {
		json.NewDecoder(res.Body).Decode(out)
	}
	return res.StatusCode
}

func (b *browser) signup(email string) {
	b.t.Helper()
	if code := b.call("POST", "/api/signup", `{"email":"`+email+`","password":"correct horse"}`, nil); code != http.StatusCreated {
		b.t.Fatalf("signup %s = %d", email, code)
	}
}

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }

func TestMoneyEndpointsRequireLogin(t *testing.T) {
	ts := newTestServer(t)
	anon := newBrowser(t, ts)
	for _, path := range []string{"/api/me", "/api/profile", "/api/accounts", "/api/transactions", "/api/summary"} {
		if code := anon.call("GET", path, "", nil); code != http.StatusUnauthorized {
			t.Errorf("GET %s without login = %d, want 401", path, code)
		}
	}
	if code := anon.call("GET", "/health", "", nil); code != http.StatusOK {
		t.Errorf("health should stay public, got %d", code)
	}
}

func TestSignupLoginLogout(t *testing.T) {
	ts := newTestServer(t)
	b := newBrowser(t, ts)
	b.signup("oshiya@example.com")

	var me store.User
	if code := b.call("GET", "/api/me", "", &me); code != http.StatusOK || me.Email != "oshiya@example.com" {
		t.Fatalf("after signup /me = %d %+v", code, me)
	}
	if code := b.call("POST", "/api/logout", "", nil); code != http.StatusNoContent {
		t.Fatalf("logout = %d", code)
	}
	if code := b.call("GET", "/api/me", "", nil); code != http.StatusUnauthorized {
		t.Fatalf("after logout /me = %d, want 401", code)
	}

	if code := b.call("POST", "/api/login", `{"email":"OSHIYA@example.com","password":"correct horse"}`, nil); code != http.StatusOK {
		t.Fatalf("login = %d", code)
	}
	if code := b.call("GET", "/api/me", "", nil); code != http.StatusOK {
		t.Fatal("not logged in after login")
	}
}

func TestLoginErrorsDontRevealWhichEmailsExist(t *testing.T) {
	ts := newTestServer(t)
	newBrowser(t, ts).signup("real@example.com")
	b := newBrowser(t, ts)

	var wrongPw, noUser map[string]string
	c1 := b.call("POST", "/api/login", `{"email":"real@example.com","password":"nope nope"}`, &wrongPw)
	c2 := b.call("POST", "/api/login", `{"email":"ghost@example.com","password":"nope nope"}`, &noUser)
	if c1 != http.StatusUnauthorized || c2 != http.StatusUnauthorized || wrongPw["error"] != noUser["error"] {
		t.Fatalf("responses differ: %d %v vs %d %v", c1, wrongPw, c2, noUser)
	}
}

func TestSignupRules(t *testing.T) {
	ts := newTestServer(t)
	b := newBrowser(t, ts)
	b.signup("a@example.com")
	cases := map[string]int{
		`{"email":"a@example.com","password":"correct horse"}`: http.StatusConflict,   // taken
		`{"email":"not-an-email","password":"correct horse"}`:  http.StatusBadRequest, // bad email
		`{"email":"b@example.com","password":"short"}`:         http.StatusBadRequest, // weak password
	}
	for body, want := range cases {
		if code := b.call("POST", "/api/signup", body, nil); code != want {
			t.Errorf("%s -> %d, want %d", body, code, want)
		}
	}
}

func TestFullFlowTwoBanksOneTFSALimit(t *testing.T) {
	ts := newTestServer(t)
	b := newBrowser(t, ts)
	b.signup("a@example.com")

	if code := b.call("GET", "/api/summary", "", nil); code != http.StatusConflict {
		t.Fatalf("summary before profile = %d, want 409", code)
	}
	b.call("PUT", "/api/profile", `{"birthYear":2008,"fhsaOpenedYear":0,"rrspLimitNoaCents":0}`, nil)

	var td, ws store.Account
	b.call("POST", "/api/accounts", `{"institution":"TD","type":"TFSA"}`, &td)
	b.call("POST", "/api/accounts", `{"institution":"Wealthsimple","type":"TFSA"}`, &ws)
	for _, id := range []int{td.ID, ws.ID} {
		body := `{"accountId":` + itoa(id) + `,"date":"2026-03-01","kind":"deposit","amountCents":500000}`
		if code := b.call("POST", "/api/transactions", body, nil); code != http.StatusCreated {
			t.Fatalf("add txn = %d", code)
		}
	}
	var sum Summary
	b.call("GET", "/api/summary", "", &sum)
	if sum.TFSA.Room != -300000 { // turned 18 in 2026: $7,000 room, $10,000 deposited
		t.Fatalf("TFSA room = %v, want -$3,000.00", sum.TFSA.Room)
	}

	var res struct {
		OK     bool  `json:"ok"`
		Excess int64 `json:"excess"`
	}
	b.call("POST", "/api/check", `{"type":"TFSA","amountCents":100000}`, &res)
	if res.OK || res.Excess != 400000 {
		t.Fatalf("check while already over: %+v", res)
	}
}

func TestUsersCannotSeeEachOther(t *testing.T) {
	ts := newTestServer(t)
	alice, bob := newBrowser(t, ts), newBrowser(t, ts)
	alice.signup("alice@example.com")
	bob.signup("bob@example.com")

	var acct store.Account
	alice.call("POST", "/api/accounts", `{"institution":"TD","type":"TFSA"}`, &acct)

	var bobsAccounts []store.Account
	bob.call("GET", "/api/accounts", "", &bobsAccounts)
	if len(bobsAccounts) != 0 {
		t.Fatal("Bob can see Alice's account")
	}
	body := `{"accountId":` + itoa(acct.ID) + `,"date":"2026-03-01","kind":"deposit","amountCents":100}`
	if code := bob.call("POST", "/api/transactions", body, nil); code != http.StatusNotFound {
		t.Fatalf("Bob depositing into Alice's account = %d, want 404", code)
	}
}

func TestNonJSONWritesAreRejected(t *testing.T) {
	ts := newTestServer(t)
	// A form post from another website can't set Content-Type: application/json.
	res, err := http.Post(ts.URL+"/api/login", "application/x-www-form-urlencoded", strings.NewReader("email=a"))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("form post = %d, want 415", res.StatusCode)
	}
}

func TestBadInputIsRejected(t *testing.T) {
	ts := newTestServer(t)
	b := newBrowser(t, ts)
	b.signup("a@example.com")
	cases := []struct{ method, path, body string }{
		{"POST", "/api/accounts", `{"institution":"TD","type":"CHEQUING"}`},
		{"POST", "/api/accounts", `{"institutio":"TD","type":"TFSA"}`}, // typo in field name
		{"PUT", "/api/profile", `{"birthYear":1800}`},
		{"POST", "/api/transactions", `not json`},
	}
	for _, c := range cases {
		if code := b.call(c.method, c.path, c.body, nil); code != http.StatusBadRequest {
			t.Errorf("%s %s %s -> %d, want 400", c.method, c.path, c.body, code)
		}
	}
}
