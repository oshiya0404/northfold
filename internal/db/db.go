// Package db opens the SQLite database and keeps its tables up to date.
package db

import (
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"sort"

	_ "modernc.org/sqlite" // the SQLite driver, written in pure Go (no C compiler needed)
)

// Migrations are numbered .sql files baked into the binary.
//
//go:embed migrations/*.sql
var migrations embed.FS

// Open opens (or creates) the database file and applies any new migrations.
func Open(path string) (*sql.DB, error) {
	// _pragma settings run on every connection:
	//   foreign_keys(1)    enforce REFERENCES rules (SQLite has them OFF by default!)
	//   journal_mode(WAL)  readers don't block writers
	//   busy_timeout(5000) wait up to 5s for a lock instead of failing at once
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// SQLite allows one writer at a time. One shared connection keeps writes
	// in order and avoids "database is locked" errors. Plenty for this app.
	db.SetMaxOpenConns(1)

	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("opening %s: %w", path, err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// migrate runs every migration file that hasn't run yet, in name order,
// and records it in schema_migrations so it never runs twice.
func migrate(db *sql.DB) error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version    TEXT PRIMARY KEY,
		applied_at TEXT NOT NULL DEFAULT (datetime('now')))`); err != nil {
		return err
	}

	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(files) // 001_..., 002_..., in order

	for _, name := range files {
		var done int
		if err := db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, name).Scan(&done); err != nil {
			return err
		}
		if done > 0 {
			continue
		}
		body, err := migrations.ReadFile(name)
		if err != nil {
			return err
		}
		// A transaction: either the whole migration applies, or none of it does.
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(string(body)); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations (version) VALUES (?)`, name); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
