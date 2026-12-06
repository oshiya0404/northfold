package auth

import (
	"strings"
	"testing"
)

func TestCorrectPasswordMatches(t *testing.T) {
	h, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckPassword(h, "correct horse battery"); err != nil {
		t.Fatalf("right password rejected: %v", err)
	}
}

func TestWrongPasswordFails(t *testing.T) {
	h, _ := HashPassword("correct horse battery")
	for _, guess := range []string{"correct horse batter", "Correct horse battery", "", "correct horse battery "} {
		if err := CheckPassword(h, guess); err != ErrWrongPassword {
			t.Errorf("guess %q: got %v, want ErrWrongPassword", guess, err)
		}
	}
}

func TestPasswordIsNeverStored(t *testing.T) {
	h, _ := HashPassword("my-secret-pw")
	if strings.Contains(h, "my-secret-pw") {
		t.Fatal("the hash contains the password itself")
	}
}

func TestSamePasswordGetsDifferentHashes(t *testing.T) {
	a, _ := HashPassword("password123")
	b, _ := HashPassword("password123")
	if a == b {
		t.Fatal("two hashes of the same password are identical; the salt isn't random")
	}
	// ...but both still check out.
	if CheckPassword(a, "password123") != nil || CheckPassword(b, "password123") != nil {
		t.Fatal("salted hashes should still verify")
	}
}

func TestTamperedHashFails(t *testing.T) {
	h, _ := HashPassword("correct horse battery")
	parts := strings.Split(h, "$")
	parts[3] = strings.Repeat("A", len(parts[3])) // attacker swaps in their own hash
	if CheckPassword(strings.Join(parts, "$"), "correct horse battery") == nil {
		t.Fatal("tampered hash accepted")
	}
	for _, junk := range []string{"", "plaintext", "md5$abc", "pbkdf2-sha256$x$y$z"} {
		if CheckPassword(junk, "anything") == nil {
			t.Errorf("junk hash %q accepted", junk)
		}
	}
}

func TestPasswordLengthRules(t *testing.T) {
	if _, err := HashPassword("short"); err != ErrPasswordTooShort {
		t.Errorf("5 chars: got %v", err)
	}
	if _, err := HashPassword(strings.Repeat("a", 129)); err != ErrPasswordTooLong {
		t.Errorf("129 chars: got %v", err)
	}
	if _, err := HashPassword("pässwörd"); err != nil { // 8 characters, accents count once
		t.Errorf("8 accented chars should be allowed: %v", err)
	}
}
