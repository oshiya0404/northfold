package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"regexp"

	"github.com/oshiya0404/northfold/internal/store"
)

// Idempotency keys: "do this only once, even if I send it twice".
//
// The client makes up a random key for each new order and sends it in the
// Idempotency-Key header. If the network drops and the client sends the
// same request again with the same key, the server replays the first
// answer instead of placing a second order. (Payment APIs work this way.)

var keyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,100}$`)

// idempotent wraps a handler. Requests without a key run normally.
func (s *Server) idempotent(next handlerWithUser) handlerWithUser {
	return func(w http.ResponseWriter, r *http.Request, u store.User) {
		key := r.Header.Get("Idempotency-Key")
		if key == "" {
			next(w, r, u)
			return
		}
		if !keyPattern.MatchString(key) {
			writeErr(w, http.StatusBadRequest, errors.New("Idempotency-Key must be 8-100 letters, digits, - or _"))
			return
		}

		// Read the body so we can fingerprint it, then put it back for the handler.
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		sum := sha256.Sum256(append([]byte(r.Method+" "+r.URL.Path+"\n"), body...))

		saved, err := s.db.ReserveKey(u.ID, key, hex.EncodeToString(sum[:]), s.now())
		switch {
		case errors.Is(err, store.ErrKeyReused):
			writeErr(w, http.StatusUnprocessableEntity, err)
			return
		case errors.Is(err, store.ErrKeyInProgress):
			w.Header().Set("Retry-After", "1")
			writeErr(w, http.StatusConflict, err) // 409: the first copy is still running
			return
		case err != nil:
			serverErr(w, err)
			return
		case saved != nil:
			// Seen before: send the same answer again, and say it's a replay.
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Idempotent-Replayed", "true")
			w.WriteHeader(saved.Status)
			w.Write(saved.Body)
			return
		}

		// First time: run the real handler, capture its answer, save it.
		rec := &recorder{header: http.Header{}, status: http.StatusOK}
		next(rec, r, u)
		if rec.status >= 500 {
			s.db.ReleaseKey(u.ID, key) // our fault: let a retry try again
		} else {
			// 4xx answers are saved too: retrying "not enough cash" gives the same answer.
			if err := s.db.SaveResponse(u.ID, key, rec.status, rec.body.Bytes()); err != nil {
				s.db.ReleaseKey(u.ID, key)
			}
		}
		for k, v := range rec.header {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.status)
		w.Write(rec.body.Bytes())
	}
}

// recorder is a ResponseWriter that keeps the response in memory.
type recorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *recorder) Header() http.Header         { return r.header }
func (r *recorder) Write(b []byte) (int, error) { return r.body.Write(b) }
func (r *recorder) WriteHeader(status int)      { r.status = status }
