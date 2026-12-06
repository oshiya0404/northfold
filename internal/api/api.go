// Package api is the Controller layer: it turns HTTP requests into calls on
// the store (Model) and the rules, and sends back JSON for the web page (View).
package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/oshiya0404/northfold/internal/rules"
	"github.com/oshiya0404/northfold/internal/store"
	"github.com/oshiya0404/northfold/web"
)

type Server struct {
	store *store.Store
	now   func() time.Time // swappable so tests can pick "today"
}

func New(s *store.Store) *Server { return &Server{store: s, now: time.Now} }

// Routes uses Go 1.22's built-in router: "METHOD /path/{param}".
func (s *Server) Routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /api/profile", s.getProfile)
	mux.HandleFunc("PUT /api/profile", s.putProfile)
	mux.HandleFunc("GET /api/accounts", s.listAccounts)
	mux.HandleFunc("POST /api/accounts", s.addAccount)
	mux.HandleFunc("GET /api/transactions", s.listTransactions)
	mux.HandleFunc("POST /api/transactions", s.addTransaction)
	mux.HandleFunc("DELETE /api/transactions/{id}", s.deleteTransaction)
	mux.HandleFunc("GET /api/summary", s.summary)
	mux.HandleFunc("POST /api/check", s.check)
	mux.HandleFunc("GET /api/suggest", s.suggest)
	mux.Handle("GET /", http.FileServerFS(web.Files)) // the web page (View)
	return mux
}

// ---------- helpers ----------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)) // reject bodies over 1 MB
	dec.DisallowUnknownFields()                                   // typos in field names become errors, not silent zeros
	return dec.Decode(v)
}

func (s *Server) year(r *http.Request) int {
	if y, err := strconv.Atoi(r.URL.Query().Get("year")); err == nil && y >= 2009 {
		return y
	}
	return s.now().Year()
}

// ---------- profile ----------

func (s *Server) getProfile(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.Profile())
}

func (s *Server) putProfile(w http.ResponseWriter, r *http.Request) {
	var p store.Profile
	if err := readJSON(w, r, &p); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.SetProfile(p); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// ---------- accounts ----------

func (s *Server) listAccounts(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.Accounts())
}

func (s *Server) addAccount(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Institution string            `json:"institution"`
		Type        store.AccountType `json:"type"`
	}
	if err := readJSON(w, r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	a, err := s.store.AddAccount(in.Institution, in.Type)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, a)
}

// ---------- transactions ----------

func (s *Server) listTransactions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.Transactions())
}

func (s *Server) addTransaction(w http.ResponseWriter, r *http.Request) {
	var in struct {
		AccountID int         `json:"accountId"`
		Date      string      `json:"date"`
		Kind      rules.Kind  `json:"kind"`
		Amount    rules.Cents `json:"amountCents"`
	}
	if err := readJSON(w, r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	t, err := s.store.AddTransaction(in.AccountID, in.Date, in.Kind, in.Amount)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, errors.New("account not found"))
	case err != nil:
		writeErr(w, http.StatusBadRequest, err)
	default:
		writeJSON(w, http.StatusCreated, t)
	}
}

func (s *Server) deleteTransaction(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("bad id"))
		return
	}
	if err := s.store.DeleteTransaction(id); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------- summary: the room in every account type ----------

type Summary struct {
	Year int              `json:"year"`
	TFSA rules.TFSAResult `json:"tfsa"`
	FHSA rules.FHSAResult `json:"fhsa"`
	RRSP rules.RRSPResult `json:"rrsp"`
}

func (s *Server) buildSummary(year int) Summary {
	p := s.store.Profile()
	sum := Summary{
		Year: year,
		TFSA: rules.TFSARoom(p.BirthYear, year, s.store.TxnsFor(store.TFSA)),
		FHSA: rules.FHSAResult{Year: year}, // no FHSA opened = no FHSA room
		RRSP: rules.RRSPRoom(year, p.RRSPLimitNOA, s.store.TxnsFor(store.RRSP)),
	}
	if p.FHSAOpenedYear != 0 {
		sum.FHSA = rules.FHSARoom(p.FHSAOpenedYear, year, s.store.TxnsFor(store.FHSA))
	}
	return sum
}

func (s *Server) summary(w http.ResponseWriter, r *http.Request) {
	if s.store.Profile().BirthYear == 0 {
		writeErr(w, http.StatusConflict, errors.New("set up your profile first"))
		return
	}
	writeJSON(w, http.StatusOK, s.buildSummary(s.year(r)))
}

// ---------- "can I deposit this?" and "where should my next dollar go?" ----------

// roomFor returns what's left in one account type this year.
func roomFor(sum Summary, accountType string) (rules.Cents, bool) {
	switch accountType {
	case "TFSA":
		return sum.TFSA.Room, true
	case "FHSA":
		return sum.FHSA.Remaining, true
	case "RRSP":
		return sum.RRSP.Remaining, true
	}
	return 0, false
}

func (s *Server) check(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Type   string      `json:"type"`
		Amount rules.Cents `json:"amountCents"`
	}
	if err := readJSON(w, r, &in); err != nil || in.Amount <= 0 {
		writeErr(w, http.StatusBadRequest, errors.New("need a type and a positive amountCents"))
		return
	}
	if s.store.Profile().BirthYear == 0 {
		writeErr(w, http.StatusConflict, errors.New("set up your profile first"))
		return
	}
	room, ok := roomFor(s.buildSummary(s.now().Year()), in.Type)
	if !ok {
		writeErr(w, http.StatusBadRequest, errors.New("type must be TFSA, FHSA or RRSP"))
		return
	}
	writeJSON(w, http.StatusOK, rules.CheckDeposit(in.Type, room, in.Amount))
}

func (s *Server) suggest(w http.ResponseWriter, r *http.Request) {
	if s.store.Profile().BirthYear == 0 {
		writeErr(w, http.StatusConflict, errors.New("set up your profile first"))
		return
	}
	q := r.URL.Query()
	income, _ := strconv.ParseInt(q.Get("incomeCents"), 10, 64)
	sum := s.buildSummary(s.now().Year())
	writeJSON(w, http.StatusOK, rules.NextDollar(q.Get("firstHome") == "true", rules.Cents(income),
		sum.TFSA.Room, sum.FHSA.Remaining, sum.RRSP.Remaining))
}
