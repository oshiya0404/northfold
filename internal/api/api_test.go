package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oshiya0404/northfold/internal/store"
)

// newTestServer starts the real router on a throwaway data file, with
// "today" fixed to June 2026 so results don't change as the calendar moves.
func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "n.json"))
	if err != nil {
		t.Fatal(err)
	}
	srv := New(st)
	srv.now = func() time.Time { return time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC) }
	ts := httptest.NewServer(srv.Routes())
	t.Cleanup(ts.Close)
	return ts
}

func call(t *testing.T, ts *httptest.Server, method, path, body string, out any) int {
	t.Helper()
	req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if out != nil {
		json.NewDecoder(res.Body).Decode(out)
	}
	return res.StatusCode
}

func TestFullFlowTwoBanksOneTFSALimit(t *testing.T) {
	ts := newTestServer(t)

	if code := call(t, ts, "GET", "/api/summary", "", nil); code != http.StatusConflict {
		t.Fatalf("summary before profile = %d, want 409", code)
	}
	call(t, ts, "PUT", "/api/profile", `{"birthYear":2008,"fhsaOpenedYear":0,"rrspLimitNoaCents":0}`, nil)

	var td, ws store.Account
	call(t, ts, "POST", "/api/accounts", `{"institution":"TD","type":"TFSA"}`, &td)
	call(t, ts, "POST", "/api/accounts", `{"institution":"Wealthsimple","type":"TFSA"}`, &ws)
	for _, id := range []int{td.ID, ws.ID} {
		body := `{"accountId":` + itoa(id) + `,"date":"2026-03-01","kind":"deposit","amountCents":500000}`
		if code := call(t, ts, "POST", "/api/transactions", body, nil); code != http.StatusCreated {
			t.Fatalf("add txn = %d", code)
		}
	}

	var sum Summary
	if code := call(t, ts, "GET", "/api/summary", "", &sum); code != http.StatusOK {
		t.Fatalf("summary = %d", code)
	}
	// Turned 18 in 2026 -> $7,000 room; $10,000 deposited across two banks.
	if sum.TFSA.Room != -300000 {
		t.Fatalf("TFSA room = %v, want -$3,000.00", sum.TFSA.Room)
	}
	if sum.FHSA.Room != 0 {
		t.Fatalf("no FHSA opened, room should be 0, got %v", sum.FHSA.Room)
	}
}

func TestCheckWarnsBeforeOverContributing(t *testing.T) {
	ts := newTestServer(t)
	call(t, ts, "PUT", "/api/profile", `{"birthYear":2008,"fhsaOpenedYear":0,"rrspLimitNoaCents":0}`, nil)
	var a store.Account
	call(t, ts, "POST", "/api/accounts", `{"institution":"TD","type":"TFSA"}`, &a)
	call(t, ts, "POST", "/api/transactions", `{"accountId":`+itoa(a.ID)+`,"date":"2026-03-01","kind":"deposit","amountCents":500000}`, nil)

	var res struct {
		OK     bool  `json:"ok"`
		Excess int64 `json:"excess"`
	}
	call(t, ts, "POST", "/api/check", `{"type":"TFSA","amountCents":500000}`, &res)
	if res.OK || res.Excess != 300000 {
		t.Fatalf("depositing $5,000 with $2,000 left should flag $3,000 excess, got %+v", res)
	}

	var sug []struct{ Account string }
	call(t, ts, "GET", "/api/suggest?incomeCents=4000000&firstHome=false", "", &sug)
	if len(sug) != 1 || sug[0].Account != "TFSA" {
		t.Fatalf("only the TFSA has room, got %+v", sug)
	}
}

func TestBadInputIsRejected(t *testing.T) {
	ts := newTestServer(t)
	cases := []struct{ method, path, body string }{
		{"POST", "/api/accounts", `{"institution":"TD","type":"CHEQUING"}`},
		{"POST", "/api/accounts", `{"institutio":"TD","type":"TFSA"}`}, // typo in field name
		{"PUT", "/api/profile", `{"birthYear":1800}`},
		{"POST", "/api/transactions", `not json`},
	}
	for _, c := range cases {
		if code := call(t, ts, c.method, c.path, c.body, nil); code != http.StatusBadRequest {
			t.Errorf("%s %s %s -> %d, want 400", c.method, c.path, c.body, code)
		}
	}
	if code := call(t, ts, "POST", "/api/transactions",
		`{"accountId":42,"date":"2026-01-01","kind":"deposit","amountCents":100}`, nil); code != http.StatusNotFound {
		t.Errorf("unknown account -> %d, want 404", code)
	}
}

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }
