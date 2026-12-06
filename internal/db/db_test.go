package db

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func openTest(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d, path
}

func count(t *testing.T, d *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := d.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestMigrationsRunOnlyOnce(t *testing.T) {
	d, path := openTest(t)
	first := count(t, d, `SELECT COUNT(*) FROM schema_migrations`)
	d.Close()

	again, err := Open(path) // like restarting the app
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if n := count(t, again, `SELECT COUNT(*) FROM schema_migrations`); n != first || n == 0 {
		t.Fatalf("migrations recorded: first %d, after restart %d", first, n)
	}
}

func TestForeignKeysAreEnforced(t *testing.T) {
	d, _ := openTest(t)
	if count(t, d, `PRAGMA foreign_keys`) != 1 {
		t.Fatal("foreign keys are OFF")
	}
	_, err := d.Exec(`INSERT INTO accounts (user_id, institution, type) VALUES (999, 'TD', 'TFSA')`)
	if err == nil {
		t.Fatal("an account for a user that doesn't exist should be rejected")
	}
}

func TestDeletingUserDeletesTheirData(t *testing.T) {
	d, _ := openTest(t)
	mustExec(t, d, `INSERT INTO users (id, email, password_hash) VALUES (1, 'a@x.com', 'h')`)
	mustExec(t, d, `INSERT INTO accounts (id, user_id, institution, type) VALUES (1, 1, 'TD', 'TFSA')`)
	mustExec(t, d, `INSERT INTO transactions (account_id, date, kind, amount_cents) VALUES (1, '2026-01-01', 'deposit', 500)`)

	mustExec(t, d, `DELETE FROM users WHERE id = 1`)
	if n := count(t, d, `SELECT COUNT(*) FROM transactions`); n != 0 {
		t.Fatalf("%d transactions left behind after deleting the user", n)
	}
}

func TestDatabaseRejectsBadData(t *testing.T) {
	d, _ := openTest(t)
	mustExec(t, d, `INSERT INTO users (id, email, password_hash) VALUES (1, 'Oshiya@x.com', 'h')`)
	mustExec(t, d, `INSERT INTO accounts (id, user_id, institution, type) VALUES (1, 1, 'TD', 'TFSA')`)
	bad := []string{
		`INSERT INTO users (email, password_hash) VALUES ('oshiya@X.COM', 'h')`,                                   // same email, different case
		`INSERT INTO accounts (user_id, institution, type) VALUES (1, 'TD', 'SAVINGS')`,                           // not TFSA/FHSA/RRSP
		`INSERT INTO transactions (account_id, date, kind, amount_cents) VALUES (1, '2026-01-01', 'deposit', -5)`, // negative amount
		`INSERT INTO transactions (account_id, date, kind, amount_cents) VALUES (1, '2026-01-01', 'gift', 5)`,     // unknown kind
	}
	for _, q := range bad {
		if _, err := d.Exec(q); err == nil {
			t.Errorf("should have been rejected: %s", q)
		}
	}
}

func mustExec(t *testing.T, d *sql.DB, q string) {
	t.Helper()
	if _, err := d.Exec(q); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}
