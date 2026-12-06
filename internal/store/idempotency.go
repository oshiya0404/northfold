package store

import (
	"database/sql"
	"errors"
	"time"
)

// KeyTTL is how long an idempotency key is remembered. Retries happen
// within seconds or minutes; a day is plenty.
const KeyTTL = 24 * time.Hour

var (
	ErrKeyReused     = errors.New("this Idempotency-Key was already used for a different request")
	ErrKeyInProgress = errors.New("a request with this Idempotency-Key is still being processed; retry shortly")
)

// SavedResponse is the first answer for a key, replayed on retries.
type SavedResponse struct {
	Status int
	Body   []byte
}

// ReserveKey claims a key before the request runs.
//
//   - New key: saved as "in progress"; returns (nil, nil): go ahead.
//   - Seen before, finished: returns the saved answer to replay.
//   - Seen before, still running: ErrKeyInProgress (two copies of the same
//     request arrived at once; only the first may run).
//   - Seen before with a different body: ErrKeyReused.
//
// Claiming with INSERT inside a transaction is what makes this safe when
// two retries arrive at the same moment: only one INSERT can win.
func (s *DB) ReserveKey(userID int, key, requestHash string, now time.Time) (*SavedResponse, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	// Forget keys older than a day (cheap thanks to the index).
	if _, err := tx.Exec(`DELETE FROM idempotency_keys WHERE created_at < ?`, ts(now.Add(-KeyTTL))); err != nil {
		return nil, err
	}

	var hash string
	var status sql.NullInt64
	var body []byte
	err = tx.QueryRow(`SELECT request_hash, status_code, response FROM idempotency_keys WHERE user_id = ? AND key = ?`,
		userID, key).Scan(&hash, &status, &body)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if _, err := tx.Exec(`INSERT INTO idempotency_keys (user_id, key, request_hash, created_at) VALUES (?, ?, ?, ?)`,
			userID, key, requestHash, ts(now)); err != nil {
			return nil, err
		}
		return nil, tx.Commit()
	case err != nil:
		return nil, err
	case hash != requestHash:
		return nil, ErrKeyReused
	case !status.Valid:
		return nil, ErrKeyInProgress
	}
	return &SavedResponse{Status: int(status.Int64), Body: body}, nil
}

// SaveResponse stores the answer for a key once the request has finished.
func (s *DB) SaveResponse(userID int, key string, status int, body []byte) error {
	_, err := s.db.Exec(`UPDATE idempotency_keys SET status_code = ?, response = ? WHERE user_id = ? AND key = ?`,
		status, body, userID, key)
	return err
}

// ReleaseKey forgets a key whose request failed on OUR side (a 5xx), so a
// retry is allowed to try again instead of replaying the error.
func (s *DB) ReleaseKey(userID int, key string) error {
	_, err := s.db.Exec(`DELETE FROM idempotency_keys WHERE user_id = ? AND key = ?`, userID, key)
	return err
}
