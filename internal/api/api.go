// Package api is the Controller layer: it turns HTTP requests into calls on
// the store (Model) and the rules, and sends back JSON for the web page (View).
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/oshiya0404/northfold/internal/auth"
	"github.com/oshiya0404/northfold/internal/mail"
	"github.com/oshiya0404/northfold/internal/market"
	"github.com/oshiya0404/northfold/internal/ratelimit"
	"github.com/oshiya0404/northfold/internal/rules"
	"github.com/oshiya0404/northfold/internal/store"
	"github.com/oshiya0404/northfold/internal/trading"
	"github.com/oshiya0404/northfold/web"
)

// Config holds settings that differ between your laptop and production.
type Config struct {
	SecureCookies bool            // true in production (HTTPS)
	BaseURL       string          // e.g. https://northfold.app, used in emailed links
	Mailer        mail.Mailer     // how emails are sent
	Market        market.Provider // live prices (or the simulator)
}

type Server struct {
	db            *store.DB
	now           func() time.Time // swappable so tests can pick "today"
	secureCookies bool
	baseURL       string
	mailer        mail.Mailer
	market        market.Provider
	hub           *market.Hub
	limits        limits
}

// limits slow down password guessing and form spam (see ratelimit.go).
type limits struct {
	loginEmail, loginIP, signupIP, forgotIP, resetIP *ratelimit.Limiter
}

func New(db *store.DB, cfg Config) *Server {
	if cfg.Mailer == nil {
		cfg.Mailer = mail.LogMailer{}
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = "http://localhost:8080"
	}
	if cfg.Market == nil {
		cfg.Market = market.New("", "") // simulator
	}
	s := &Server{db: db, now: time.Now, secureCookies: cfg.SecureCookies,
		baseURL: strings.TrimRight(cfg.BaseURL, "/"), mailer: cfg.Mailer,
		market: cfg.Market, hub: market.NewHub(cfg.Market)}
	s.limits = newLimits(func() time.Time { return s.now() })
	return s
}

// StartMarket runs the live price loop, the limit-order matcher and the
// portfolio snapshot job in the background until ctx ends.
func (s *Server) StartMarket(ctx context.Context) {
	go s.hub.Run(ctx)
	// Background job that fills limit orders when the price gets there.
	m := &trading.Matcher{DB: s.db, Hub: s.hub, Now: s.now, Every: 5 * time.Second}
	go m.Run(ctx)
	// Saves everyone's account value every 15 minutes for the history chart.
	go s.runSnapshots(ctx)
}

// Routes uses Go's built-in router: "METHOD /path/{param}".
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })

	// Public: anyone can call these.
	mux.HandleFunc("POST /api/signup", s.signup)
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("POST /api/logout", s.logout)
	mux.HandleFunc("POST /api/password/forgot", s.forgotPassword)
	mux.HandleFunc("POST /api/password/reset", s.resetPassword)

	// Private: s.private(...) rejects anyone who isn't logged in (401).
	mux.HandleFunc("GET /api/me", s.private(s.me))
	mux.HandleFunc("GET /api/profile", s.private(s.getProfile))
	mux.HandleFunc("PUT /api/profile", s.private(s.putProfile))
	mux.HandleFunc("GET /api/accounts", s.private(s.listAccounts))
	mux.HandleFunc("POST /api/accounts", s.private(s.addAccount))
	mux.HandleFunc("GET /api/transactions", s.private(s.listTransactions))
	mux.HandleFunc("POST /api/transactions", s.private(s.addTransaction))
	mux.HandleFunc("DELETE /api/transactions/{id}", s.private(s.deleteTransaction))
	mux.HandleFunc("GET /api/summary", s.private(s.summary))
	mux.HandleFunc("POST /api/check", s.private(s.check))
	mux.HandleFunc("GET /api/suggest", s.private(s.suggest))

	// Markets (logged in only, which also protects the data provider's rate limit).
	mux.HandleFunc("GET /api/market/quote/{symbol}", s.private(s.quote))
	mux.HandleFunc("GET /api/market/bars/{symbol}", s.private(s.bars))
	mux.HandleFunc("GET /api/market/search", s.private(s.search))
	mux.HandleFunc("GET /api/market/stream", s.private(s.stream))
	mux.HandleFunc("GET /api/watchlist", s.private(s.getWatchlist))
	mux.HandleFunc("PUT /api/watchlist/{symbol}", s.private(s.addWatch))
	mux.HandleFunc("DELETE /api/watchlist/{symbol}", s.private(s.removeWatch))

	// Paper trading (pretend money, real prices).
	mux.HandleFunc("GET /api/portfolio", s.private(s.getPortfolio))
	mux.HandleFunc("GET /api/portfolio/history", s.private(s.portfolioHistory))
	mux.HandleFunc("GET /api/orders", s.private(s.listOrders))
	mux.HandleFunc("POST /api/orders", s.private(s.idempotent(s.placeOrder))) // retries can't double-buy
	mux.HandleFunc("DELETE /api/orders/{id}", s.private(s.cancelOrder))
	mux.HandleFunc("GET /api/ledger", s.private(s.getLedger))

	mux.Handle("GET /", http.FileServerFS(web.Files)) // the web page (View)
	return jsonOnly(mux)
}

// ---------- middleware ----------

// handlerWithUser is a handler that already knows who is logged in.
type handlerWithUser func(w http.ResponseWriter, r *http.Request, u store.User)

// private is "middleware": code that runs BEFORE the real handler.
// It reads the session cookie, looks up the user, and only then calls next.
func (s *Server) private(next handlerWithUser) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := auth.TokenFrom(r)
		if token == "" {
			writeErr(w, http.StatusUnauthorized, errors.New("please log in"))
			return
		}
		u, err := s.db.UserBySession(auth.HashToken(token), s.now())
		if err != nil {
			writeErr(w, http.StatusUnauthorized, errors.New("please log in"))
			return
		}
		next(w, r, u)
	}
}

// jsonOnly makes every request that changes data (POST/PUT/DELETE) say it is
// JSON. Browsers won't send that header from another site's form without
// permission, so this blocks cross-site request forgery (CSRF) a second way,
// on top of the SameSite cookie.
func jsonOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if ct != "application/json" {
				writeErr(w, http.StatusUnsupportedMediaType, errors.New("send JSON with Content-Type: application/json"))
				return
			}
		}
		next.ServeHTTP(w, r)
	})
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

// serverErr logs the real problem but shows the user a generic message,
// so database details never leak to the browser.
func serverErr(w http.ResponseWriter, err error) {
	log.Printf("internal error: %v", err)
	writeErr(w, http.StatusInternalServerError, errors.New("something went wrong"))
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

// ---------- sign up / log in / log out ----------

type credentials struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// startSession logs the user in: new token, hash saved, cookie sent.
func (s *Server) startSession(w http.ResponseWriter, u store.User) error {
	token, hash, err := auth.NewToken()
	if err != nil {
		return err
	}
	expires := s.now().Add(auth.SessionTTL)
	if err := s.db.CreateSession(u.ID, hash, expires); err != nil {
		return err
	}
	auth.SetCookie(w, token, auth.SessionTTL, s.secureCookies)
	return nil
}

func (s *Server) signup(w http.ResponseWriter, r *http.Request) {
	if ok, wait := s.limits.signupIP.Take(clientIP(r)); !ok {
		tooMany(w, wait)
		return
	}
	var c credentials
	if err := readJSON(w, r, &c); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	hash, err := auth.HashPassword(c.Password)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	u, err := s.db.CreateUser(c.Email, hash)
	switch {
	case errors.Is(err, store.ErrEmailTaken):
		writeErr(w, http.StatusConflict, err)
		return
	case err != nil:
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.startSession(w, u); err != nil {
		serverErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, u)
}

// A real hash of a throwaway password, used when the email doesn't exist.
var dummyHash, _ = auth.HashPassword("not-a-real-password")

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if err := readJSON(w, r, &c); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	// Two limits: per account (stops guessing one person's password) and
	// per IP address (stops one attacker trying many accounts). Every
	// attempt counts; a successful login clears the account's count.
	emailKey := strings.ToLower(strings.TrimSpace(c.Email)) // "A@x.com " and "a@x.com" share one count
	okEmail, waitEmail := s.limits.loginEmail.Take(emailKey)
	okIP, waitIP := s.limits.loginIP.Take(clientIP(r))
	if !okEmail || !okIP {
		tooMany(w, max(waitEmail, waitIP))
		return
	}
	u, hash, err := s.db.UserByEmail(c.Email)
	if errors.Is(err, store.ErrNotFound) {
		// Still do a full password check so "no such email" takes as long as
		// "wrong password". Otherwise attackers could time the response to
		// find out which emails have accounts.
		auth.CheckPassword(dummyHash, c.Password)
		writeErr(w, http.StatusUnauthorized, auth.ErrWrongPassword)
		return
	}
	if err != nil {
		serverErr(w, err)
		return
	}
	if err := auth.CheckPassword(hash, c.Password); err != nil {
		// Same message as above: never reveal whether the email exists.
		writeErr(w, http.StatusUnauthorized, auth.ErrWrongPassword)
		return
	}
	s.limits.loginEmail.Reset(emailKey)
	if err := s.startSession(w, u); err != nil {
		serverErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if token := auth.TokenFrom(r); token != "" {
		s.db.DeleteSession(auth.HashToken(token))
	}
	auth.ClearCookie(w, s.secureCookies)
	w.WriteHeader(http.StatusNoContent)
}

// ---------- forgot / reset password ----------

const (
	resetTTL      = 30 * time.Minute // reset links work for 30 minutes
	resetCooldown = time.Minute      // at most one reset email per minute per account
)

func (s *Server) forgotPassword(w http.ResponseWriter, r *http.Request) {
	if ok, wait := s.limits.forgotIP.Take(clientIP(r)); !ok {
		tooMany(w, wait)
		return
	}
	var in struct {
		Email string `json:"email"`
	}
	if err := readJSON(w, r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	// Always the same answer, whether or not the email has an account, so
	// this form can't be used to discover who uses Northfold.
	writeJSON(w, http.StatusOK, map[string]string{
		"message": "If an account exists for that email, we've sent a reset link. It works for 30 minutes.",
	})

	u, _, err := s.db.UserByEmail(in.Email)
	if err != nil {
		return // unknown email: quietly do nothing
	}
	now := s.now()
	if recent, err := s.db.RecentResetExists(u.ID, now.Add(-resetCooldown)); err != nil || recent {
		return
	}
	token, hash, err := auth.NewToken()
	if err != nil {
		log.Printf("reset token: %v", err)
		return
	}
	if err := s.db.CreatePasswordReset(u.ID, hash, now, resetTTL); err != nil {
		log.Printf("saving reset: %v", err)
		return
	}
	link := s.baseURL + "/?reset=" + token
	body := "Hi,\n\nSomeone (hopefully you) asked to reset your Northfold password.\n" +
		"Open this link within 30 minutes to choose a new one:\n\n" + link + "\n\n" +
		"If you didn't ask for this, you can ignore this email. Your password won't change.\n"
	// Send in the background (a goroutine) so the response takes the same
	// time either way; a slow email server would otherwise give it away.
	go func() {
		if err := s.mailer.Send(u.Email, "Reset your Northfold password", body); err != nil {
			log.Printf("sending reset email: %v", err)
		}
	}()
}

func (s *Server) resetPassword(w http.ResponseWriter, r *http.Request) {
	if ok, wait := s.limits.resetIP.Take(clientIP(r)); !ok {
		tooMany(w, wait)
		return
	}
	var in struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if err := readJSON(w, r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	err = s.db.ResetPassword(auth.HashToken(in.Token), hash, s.now())
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusBadRequest, errors.New("this reset link is invalid or has expired; request a new one"))
	case err != nil:
		serverErr(w, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) me(w http.ResponseWriter, r *http.Request, u store.User) {
	writeJSON(w, http.StatusOK, u)
}

// ---------- profile ----------

func (s *Server) getProfile(w http.ResponseWriter, r *http.Request, u store.User) {
	p, err := s.db.Profile(u.ID)
	if err != nil {
		serverErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) putProfile(w http.ResponseWriter, r *http.Request, u store.User) {
	var p store.Profile
	if err := readJSON(w, r, &p); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.db.SetProfile(u.ID, p); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// ---------- accounts ----------

func (s *Server) listAccounts(w http.ResponseWriter, r *http.Request, u store.User) {
	accts, err := s.db.Accounts(u.ID)
	if err != nil {
		serverErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, accts)
}

func (s *Server) addAccount(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Institution string            `json:"institution"`
		Type        store.AccountType `json:"type"`
	}
	if err := readJSON(w, r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	a, err := s.db.AddAccount(u.ID, in.Institution, in.Type)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, a)
}

// ---------- transactions ----------

func (s *Server) listTransactions(w http.ResponseWriter, r *http.Request, u store.User) {
	txns, err := s.db.Transactions(u.ID)
	if err != nil {
		serverErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, txns)
}

func (s *Server) addTransaction(w http.ResponseWriter, r *http.Request, u store.User) {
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
	t, err := s.db.AddTransaction(u.ID, in.AccountID, in.Date, in.Kind, in.Amount)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, errors.New("account not found"))
	case err != nil:
		writeErr(w, http.StatusBadRequest, err)
	default:
		writeJSON(w, http.StatusCreated, t)
	}
}

func (s *Server) deleteTransaction(w http.ResponseWriter, r *http.Request, u store.User) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("bad id"))
		return
	}
	if err := s.db.DeleteTransaction(u.ID, id); err != nil {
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

var errNoProfile = errors.New("set up your profile first")

func (s *Server) buildSummary(userID, year int) (Summary, error) {
	p, err := s.db.Profile(userID)
	if err != nil {
		return Summary{}, err
	}
	if p.BirthYear == 0 {
		return Summary{}, errNoProfile
	}
	txns := map[store.AccountType][]rules.Txn{}
	for _, t := range []store.AccountType{store.TFSA, store.FHSA, store.RRSP} {
		if txns[t], err = s.db.TxnsFor(userID, t); err != nil {
			return Summary{}, err
		}
	}
	sum := Summary{
		Year: year,
		TFSA: rules.TFSARoom(p.BirthYear, year, txns[store.TFSA]),
		FHSA: rules.FHSAResult{Year: year}, // no FHSA opened = no FHSA room
		RRSP: rules.RRSPRoom(year, p.RRSPLimitNOA, txns[store.RRSP]),
	}
	if p.FHSAOpenedYear != 0 {
		sum.FHSA = rules.FHSARoom(p.FHSAOpenedYear, year, txns[store.FHSA])
	}
	return sum, nil
}

// summaryOrErr writes the right error and returns ok=false if it can't build one.
func (s *Server) summaryOrErr(w http.ResponseWriter, userID, year int) (Summary, bool) {
	sum, err := s.buildSummary(userID, year)
	switch {
	case errors.Is(err, errNoProfile):
		writeErr(w, http.StatusConflict, err)
		return sum, false
	case err != nil:
		serverErr(w, err)
		return sum, false
	}
	return sum, true
}

func (s *Server) summary(w http.ResponseWriter, r *http.Request, u store.User) {
	if sum, ok := s.summaryOrErr(w, u.ID, s.year(r)); ok {
		writeJSON(w, http.StatusOK, sum)
	}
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

func (s *Server) check(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Type   string      `json:"type"`
		Amount rules.Cents `json:"amountCents"`
	}
	if err := readJSON(w, r, &in); err != nil || in.Amount <= 0 {
		writeErr(w, http.StatusBadRequest, errors.New("need a type and a positive amountCents"))
		return
	}
	sum, ok := s.summaryOrErr(w, u.ID, s.now().Year())
	if !ok {
		return
	}
	room, ok := roomFor(sum, in.Type)
	if !ok {
		writeErr(w, http.StatusBadRequest, errors.New("type must be TFSA, FHSA or RRSP"))
		return
	}
	writeJSON(w, http.StatusOK, rules.CheckDeposit(in.Type, room, in.Amount))
}

func (s *Server) suggest(w http.ResponseWriter, r *http.Request, u store.User) {
	sum, ok := s.summaryOrErr(w, u.ID, s.now().Year())
	if !ok {
		return
	}
	q := r.URL.Query()
	income, _ := strconv.ParseInt(q.Get("incomeCents"), 10, 64)
	writeJSON(w, http.StatusOK, rules.NextDollar(q.Get("firstHome") == "true", rules.Cents(income),
		sum.TFSA.Room, sum.FHSA.Remaining, sum.RRSP.Remaining))
}
