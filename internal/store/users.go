package store

import (
	"database/sql"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
)

// DB is the SQL-backed store. Every method that touches money data takes a
// userID, so one user's request can never read or change another user's rows.
type DB struct {
	db *sql.DB
}

func NewDB(db *sql.DB) *DB { return &DB{db: db} }

// User is someone with a Northfold login. The password hash is deliberately
// NOT part of this struct, so it can never be sent to the browser by accident.
type User struct {
	ID        int    `json:"id"`
	Email     string `json:"email"`
	CreatedAt string `json:"createdAt"`
}

var ErrEmailTaken = errors.New("an account with that email already exists")

// NormalizeEmail trims spaces, lowercases, and checks it looks like an email.
func NormalizeEmail(email string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email || len(email) > 254 {
		return "", fmt.Errorf("%q is not a valid email", email)
	}
	return email, nil
}

// CreateUser saves a new user. The caller hashes the password first; this
// layer never sees a plain password.
func (s *DB) CreateUser(email, passwordHash string) (User, error) {
	email, err := NormalizeEmail(email)
	if err != nil {
		return User{}, err
	}
	// "?" placeholders: the driver sends values separately from the SQL text,
	// so an email like `x'; DROP TABLE users;--` is just text (no SQL injection).
	res, err := s.db.Exec(`INSERT INTO users (email, password_hash) VALUES (?, ?)`, email, passwordHash)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return User{}, ErrEmailTaken
		}
		return User{}, err
	}
	id, _ := res.LastInsertId()
	return s.userByID(int(id))
}

// UserByEmail returns the user and their password hash, for checking a login.
func (s *DB) UserByEmail(email string) (User, string, error) {
	email, err := NormalizeEmail(email)
	if err != nil {
		return User{}, "", ErrNotFound
	}
	var u User
	var hash string
	err = s.db.QueryRow(`SELECT id, email, created_at, password_hash FROM users WHERE email = ?`, email).
		Scan(&u.ID, &u.Email, &u.CreatedAt, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, "", ErrNotFound
	}
	return u, hash, err
}

func (s *DB) userByID(id int) (User, error) {
	var u User
	err := s.db.QueryRow(`SELECT id, email, created_at FROM users WHERE id = ?`, id).
		Scan(&u.ID, &u.Email, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

// ---------- sessions ----------

// Times are stored as UTC text like "2026-12-12T03:00:00Z". In that format,
// comparing the text gives the same answer as comparing the times.
func ts(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// CreateSession records a login. Only the token's HASH is stored.
func (s *DB) CreateSession(userID int, tokenHash string, expires time.Time) error {
	_, err := s.db.Exec(`INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (?, ?, ?)`,
		tokenHash, userID, ts(expires))
	return err
}

// UserBySession finds who is logged in. Expired sessions count as logged out.
func (s *DB) UserBySession(tokenHash string, now time.Time) (User, error) {
	var u User
	err := s.db.QueryRow(`
		SELECT u.id, u.email, u.created_at
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.expires_at > ?`, tokenHash, ts(now)).
		Scan(&u.ID, &u.Email, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

// DeleteSession logs out one browser.
func (s *DB) DeleteSession(tokenHash string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

// DeleteExpiredSessions cleans up old logins; returns how many were removed.
func (s *DB) DeleteExpiredSessions(now time.Time) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM sessions WHERE expires_at <= ?`, ts(now))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
