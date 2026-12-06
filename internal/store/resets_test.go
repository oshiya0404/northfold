package store

import (
	"testing"
	"time"
)

func TestResetPasswordFlow(t *testing.T) {
	s := newTestDB(t)
	u, _ := s.CreateUser("a@example.com", "old-hash")
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	s.CreateSession(u.ID, "session1", now.Add(time.Hour))
	s.CreatePasswordReset(u.ID, "reset1", now, 30*time.Minute)
	s.CreatePasswordReset(u.ID, "reset2", now, 30*time.Minute)

	if err := s.ResetPassword("reset1", "new-hash", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, hash, _ := s.UserByEmail("a@example.com"); hash != "new-hash" {
		t.Fatalf("hash = %q, want new-hash", hash)
	}
	if _, err := s.UserBySession("session1", now); err != ErrNotFound {
		t.Fatal("existing logins should end after a reset")
	}
	if err := s.ResetPassword("reset1", "x", now.Add(2*time.Minute)); err != ErrNotFound {
		t.Fatal("a link must only work once")
	}
	if err := s.ResetPassword("reset2", "x", now.Add(2*time.Minute)); err != ErrNotFound {
		t.Fatal("other outstanding links should stop working too")
	}
}

func TestResetLinkExpires(t *testing.T) {
	s := newTestDB(t)
	u, _ := s.CreateUser("a@example.com", "old-hash")
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	s.CreatePasswordReset(u.ID, "r", now, 30*time.Minute)
	if err := s.ResetPassword("r", "new", now.Add(31*time.Minute)); err != ErrNotFound {
		t.Fatalf("expired link worked: %v", err)
	}
	if _, hash, _ := s.UserByEmail("a@example.com"); hash != "old-hash" {
		t.Fatal("password changed by an expired link")
	}
}

func TestRecentResetExists(t *testing.T) {
	s := newTestDB(t)
	u, _ := s.CreateUser("a@example.com", "h")
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	if recent, _ := s.RecentResetExists(u.ID, now.Add(-time.Minute)); recent {
		t.Fatal("no resets yet")
	}
	s.CreatePasswordReset(u.ID, "r", now, time.Hour)
	if recent, _ := s.RecentResetExists(u.ID, now.Add(-time.Minute)); !recent {
		t.Fatal("just-created reset not found")
	}
}
