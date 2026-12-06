package mail

import "testing"

func TestSMTPRefusesHeaderInjection(t *testing.T) {
	m := SMTP{Host: "localhost", Port: "1", From: "app@example.com"}
	if err := m.Send("victim@example.com\r\nBcc: attacker@example.com", "hi", "body"); err == nil {
		t.Fatal("line break in To header should be refused before anything is sent")
	}
}
