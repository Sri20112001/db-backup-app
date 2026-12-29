package services

import (
	"fmt"
	"net/smtp"
	"strings"
)

// Mailer sends alert emails over SMTP (stdlib only). A nil *Mailer, or one
// with an empty Host, is disabled: all sends become no-ops. Configure via
// SMTP_HOST/PORT/USER/PASSWORD/FROM; empty HOST disables email entirely.
type Mailer struct {
	host string
	port int
	user string
	pass string
	from string
}

func NewMailer(host string, port int, user, pass, from string) *Mailer {
	if host == "" {
		return nil
	}
	if port <= 0 {
		port = 587
	}
	if from == "" {
		from = user
	}
	return &Mailer{host: host, port: port, user: user, pass: pass, from: from}
}

func (m *Mailer) Enabled() bool { return m != nil && m.host != "" }

// Send delivers a plain-text email. smtp.SendMail negotiates STARTTLS when
// the server advertises it.
func (m *Mailer) Send(to []string, subject, body string) error {
	if !m.Enabled() || len(to) == 0 {
		return nil
	}
	var auth smtp.Auth
	if m.user != "" {
		auth = smtp.PlainAuth("", m.user, m.pass, m.host)
	}
	// Names chosen by customers end up in subjects and addresses: a line break
	// there would let them add headers of their own.
	clean := strings.NewReplacer("\r", " ", "\n", " ")
	for _, addr := range to {
		if strings.ContainsAny(addr, "\r\n") {
			return fmt.Errorf("invalid recipient address")
		}
	}
	msg := "From: " + m.from + "\r\n" +
		"To: " + strings.Join(to, ", ") + "\r\n" +
		"Subject: " + clean.Replace(subject) + "\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n\r\n" + body
	addr := fmt.Sprintf("%s:%d", m.host, m.port)
	return smtp.SendMail(addr, auth, m.from, to, []byte(msg))
}
