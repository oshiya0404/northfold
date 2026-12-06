package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/oshiya0404/northfold/internal/db"
)

// newTestDB gives each test its own fresh SQLite file.
func newTestDB(t testing.TB) *DB {
	t.Helper()
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return NewDB(conn)
}

func TestCreateAndFindUser(t *testing.T) {
	s := newTestDB(t)
	u, err := s.CreateUser("  Oshiya@Example.com ", "hash123")
	if err != nil {
		t.Fatal(err)
	}
	if u.Email != "oshiya@example.com" || u.ID == 0 {
		t.Fatalf("got %+v, want normalized email and an id", u)
	}
	found, hash, err := s.UserByEmail("OSHIYA@example.com")
	if err != nil || found.ID != u.ID || hash != "hash123" {
		t.Fatalf("lookup failed: %+v %q %v", found, hash, err)
	}
}

func TestDuplicateEmailRejected(t *testing.T) {
	s := newTestDB(t)
	s.CreateUser("a@example.com", "h")
	if _, err := s.CreateUser("A@EXAMPLE.COM", "h"); err != ErrEmailTaken {
		t.Fatalf("got %v, want ErrEmailTaken", err)
	}
}

func TestInvalidEmails(t *testing.T) {
	s := newTestDB(t)
	for _, e := range []string{"", "not-an-email", "a@", "Oshiya <a@example.com>"} {
		if _, err := s.CreateUser(e, "h"); err == nil {
			t.Errorf("%q should be rejected", e)
		}
	}
}

func TestSQLInjectionIsJustText(t *testing.T) {
	s := newTestDB(t)
	s.CreateUser("victim@example.com", "h")
	// If this were pasted into SQL it would delete every user.
	s.UserByEmail("x@example.com'; DELETE FROM users; --")
	if _, _, err := s.UserByEmail("victim@example.com"); err != nil {
		t.Fatal("users table was damaged by an injection attempt")
	}
}

func TestSessionLifecycle(t *testing.T) {
	s := newTestDB(t)
	u, _ := s.CreateUser("a@example.com", "h")
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	if err := s.CreateSession(u.ID, "tokhash", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	got, err := s.UserBySession("tokhash", now)
	if err != nil || got.ID != u.ID {
		t.Fatalf("logged-in lookup failed: %+v %v", got, err)
	}
	if _, err := s.UserBySession("tokhash", now.Add(2*time.Hour)); err != ErrNotFound {
		t.Fatalf("expired session should count as logged out, got %v", err)
	}
	if _, err := s.UserBySession("someone-elses-guess", now); err != ErrNotFound {
		t.Fatalf("unknown token should be ErrNotFound, got %v", err)
	}

	s.DeleteSession("tokhash")
	if _, err := s.UserBySession("tokhash", now); err != ErrNotFound {
		t.Fatal("still logged in after logout")
	}
}

func TestDeleteExpiredSessions(t *testing.T) {
	s := newTestDB(t)
	u, _ := s.CreateUser("a@example.com", "h")
	now := time.Now()
	s.CreateSession(u.ID, "old", now.Add(-time.Hour))
	s.CreateSession(u.ID, "fresh", now.Add(time.Hour))
	if n, err := s.DeleteExpiredSessions(now); err != nil || n != 1 {
		t.Fatalf("removed %d (%v), want 1", n, err)
	}
	if _, err := s.UserBySession("fresh", now); err != nil {
		t.Fatal("the fresh session was removed too")
	}
}
