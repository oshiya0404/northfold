// Package mail sends emails, e.g. password-reset links.
package mail

import (
	"fmt"
	"log"
	"net/smtp"
	"strings"
	"time"
)

// Mailer is anything that can send an email. The app only depends on this
// interface, so tests can swap in a fake, and production can use SMTP.
type Mailer interface {
	Send(to, subject, body string) error
}

// LogMailer prints emails to the server log instead of sending them.
// Used in local development, when no email account is configured.
type LogMailer struct{}

func (LogMailer) Send(to, subject, body string) error {
	log.Printf("EMAIL (not sent, no SMTP configured)\nTo: %s\nSubject: %s\n\n%s", to, subject, body)
	return nil
}

// SMTP sends real email through a mail server (Gmail, Outlook, SendGrid,
// Mailgun... all offer SMTP). Port 587 upgrades to an encrypted connection.
type SMTP struct {
	Host, Port, Username, Password, From string
}

func (m SMTP) Send(to, subject, body string) error {
	// Refuse line breaks in headers: otherwise someone could inject extra
	// headers (like a hidden Bcc) through an "email address".
	for _, v := range []string{to, subject, m.From} {
		if strings.ContainsAny(v, "\r\n") {
			return fmt.Errorf("invalid email header value")
		}
	}
	msg := strings.Join([]string{
		"From: " + m.From,
		"To: " + to,
		"Subject: " + subject,
		"Date: " + time.Now().Format(time.RFC1123Z),
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=UTF-8",
		"",
		body,
	}, "\r\n")
	auth := smtp.PlainAuth("", m.Username, m.Password, m.Host)
	return smtp.SendMail(m.Host+":"+m.Port, auth, m.From, []string{to}, []byte(msg))
}
