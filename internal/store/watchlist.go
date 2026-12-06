package store

import (
	"errors"
	"time"
)

// MaxWatchlist caps each user's list. It keeps the live price stream inside
// the data provider's limits and stops anyone stuffing the database.
const MaxWatchlist = 20

var ErrWatchlistFull = errors.New("your watchlist is full (20 stocks); remove one first")

// Watchlist returns the user's symbols, oldest first.
func (s *DB) Watchlist(userID int) ([]string, error) {
	// rowid is SQLite's insertion counter: it keeps the order right when two
	// stocks are added within the same second (same added_at).
	rows, err := s.db.Query(`SELECT symbol FROM watchlist WHERE user_id = ? ORDER BY added_at, rowid`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var sym string
		if err := rows.Scan(&sym); err != nil {
			return nil, err
		}
		out = append(out, sym)
	}
	return out, rows.Err()
}

// AddToWatchlist adds a symbol. Adding one that's already there is fine
// ("idempotent": doing it twice has the same result as doing it once).
// The caller checks the symbol is a real ticker first.
func (s *DB) AddToWatchlist(userID int, symbol string, now time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var count, already int
	if err := tx.QueryRow(`SELECT COUNT(*), COALESCE(SUM(symbol = ?), 0) FROM watchlist WHERE user_id = ?`,
		symbol, userID).Scan(&count, &already); err != nil {
		return err
	}
	if already > 0 {
		return nil
	}
	if count >= MaxWatchlist {
		return ErrWatchlistFull
	}
	if _, err := tx.Exec(`INSERT INTO watchlist (user_id, symbol, added_at) VALUES (?, ?, ?)`,
		userID, symbol, ts(now)); err != nil {
		return err
	}
	return tx.Commit()
}

// RemoveFromWatchlist removes a symbol (ErrNotFound if it wasn't there).
func (s *DB) RemoveFromWatchlist(userID int, symbol string) error {
	res, err := s.db.Exec(`DELETE FROM watchlist WHERE user_id = ? AND symbol = ?`, userID, symbol)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
