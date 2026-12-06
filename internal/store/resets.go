package store

import (
	"database/sql"
	"errors"
	"time"
)

// CreatePasswordReset stores a one-time reset token (its hash) for a user.
func (s *DB) CreatePasswordReset(userID int, tokenHash string, now time.Time, ttl time.Duration) error {
	_, err := s.db.Exec(`INSERT INTO password_resets (token_hash, user_id, created_at, expires_at) VALUES (?, ?, ?, ?)`,
		tokenHash, userID, ts(now), ts(now.Add(ttl)))
	return err
}

// RecentResetExists reports whether a reset was requested since `since`.
// Used to stop someone flooding a person's inbox with reset emails.
func (s *DB) RecentResetExists(userID int, since time.Time) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM password_resets WHERE user_id = ? AND created_at > ?`,
		userID, ts(since)).Scan(&n)
	return n > 0, err
}

// ResetPassword uses a reset token to set a new password. All in one
// transaction, so it either fully happens or not at all:
//  1. the token must exist, be unused and not expired
//  2. the password hash is replaced
//  3. every outstanding reset link for this user stops working
//  4. every existing login is ended (if an attacker was logged in, they're out)
func (s *DB) ResetPassword(tokenHash, newPasswordHash string, now time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() // does nothing if Commit already succeeded

	var userID int
	err = tx.QueryRow(`SELECT user_id FROM password_resets
		WHERE token_hash = ? AND used_at IS NULL AND expires_at > ?`, tokenHash, ts(now)).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	steps := []struct {
		q    string
		args []any
	}{
		{`UPDATE users SET password_hash = ? WHERE id = ?`, []any{newPasswordHash, userID}},
		{`UPDATE password_resets SET used_at = ? WHERE user_id = ? AND used_at IS NULL`, []any{ts(now), userID}},
		{`DELETE FROM sessions WHERE user_id = ?`, []any{userID}},
	}
	for _, st := range steps {
		if _, err := tx.Exec(st.q, st.args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}
