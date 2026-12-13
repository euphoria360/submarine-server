// Package mail delivers auth emails over SMTP, or writes them to the log (and
// optional in-memory outbox) when SMTP isn't configured so a self-hoster can
// still complete every flow.
package mail

import (
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"net/smtp"
	"regexp"
	"strings"
	"sync"
	"time"
)

type Mailer interface {
	Send(to, subject, body string) error
}

// OutboxEntry is a captured outgoing auth email stored in memory when SMTP is
// not configured.
type OutboxEntry struct {
	Time    time.Time
	To      string
	Subject string
	Code    string
	Body    string
}

var tokenCodeRE = regexp.MustCompile(`\b([0-9a-f]{32})\b`)

// Outbox is a bounded, thread-safe in-memory ring buffer of captured auth
// emails. Entries are never persisted to disk and are cleared on restart.
type Outbox struct {
	mu      sync.Mutex
	cap     int
	entries []OutboxEntry
}

// NewOutbox creates an Outbox that retains up to capacity recent entries.
func NewOutbox(capacity int) *Outbox {
	if capacity <= 0 {
		capacity = 50
	}
	return &Outbox{cap: capacity}
}

// Add records an email in the outbox, extracting any 32-character hex token.
func (o *Outbox) Add(to, subject, body string) {
	if o == nil {
		return
	}
	var code string
	if m := tokenCodeRE.FindStringSubmatch(body); m != nil {
		code = m[1]
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.entries = append(o.entries, OutboxEntry{
		Time:    time.Now().UTC(),
		To:      to,
		Subject: subject,
		Code:    code,
		Body:    body,
	})
	if len(o.entries) > o.cap {
		o.entries = append([]OutboxEntry(nil), o.entries[len(o.entries)-o.cap:]...)
	}
}

// List returns captured entries ordered newest-first.
func (o *Outbox) List() []OutboxEntry {
	if o == nil {
		return nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]OutboxEntry, len(o.entries))
	for i, e := range o.entries {
		out[len(o.entries)-1-i] = e
	}
	return out
}

// Clear removes all captured entries from memory.
func (o *Outbox) Clear() {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.entries = nil
}

// LogMailer prints messages (tokens included) to the server log and
// optionally records them in an in-memory Outbox.
type LogMailer struct {
	Log    *slog.Logger
	Outbox *Outbox
}

func (m LogMailer) Send(to, subject, body string) error {
	if m.Outbox != nil {
		m.Outbox.Add(to, subject, body)
	}
	if m.Log != nil {
		m.Log.Info("email not sent (SMTP not configured)", "to", to, "subject", subject, "body", body)
	}
	return nil
}

type SMTPConfig struct {
	Host     string
	Port     string
	Username string
	Password string
	From     string
	// Security is "starttls" (default), "tls" (implicit TLS, usually port
	// 465) or "none".
	Security string
}

type SMTPMailer struct{ Cfg SMTPConfig }

func (m SMTPMailer) Send(to, subject, body string) error {
	c := m.Cfg
	addr := net.JoinHostPort(c.Host, c.Port)
	tlsCfg := &tls.Config{ServerName: c.Host}

	var client *smtp.Client
	var err error
	if c.Security == "tls" {
		conn, derr := tls.DialWithDialer(&net.Dialer{Timeout: 15 * time.Second}, "tcp", addr, tlsCfg)
		if derr != nil {
			return derr
		}
		client, err = smtp.NewClient(conn, c.Host)
	} else {
		conn, derr := net.DialTimeout("tcp", addr, 15*time.Second)
		if derr != nil {
			return derr
		}
		client, err = smtp.NewClient(conn, c.Host)
	}
	if err != nil {
		return err
	}
	defer client.Close()

	if c.Security == "" || c.Security == "starttls" {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return fmt.Errorf("smtp server %s does not offer STARTTLS", addr)
		}
		if err := client.StartTLS(tlsCfg); err != nil {
			return err
		}
	}
	if c.Username != "" {
		if err := client.Auth(smtp.PlainAuth("", c.Username, c.Password, c.Host)); err != nil {
			return err
		}
	}
	if err := client.Mail(c.From); err != nil {
		return err
	}
	if err := client.Rcpt(to); err != nil {
		return err
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	msg := strings.Join([]string{
		"From: " + c.From,
		"To: " + to,
		"Subject: " + subject,
		"Date: " + time.Now().UTC().Format(time.RFC1123Z),
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=utf-8",
		"",
		strings.ReplaceAll(body, "\n", "\r\n"),
	}, "\r\n")
	if _, err := w.Write([]byte(msg)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return client.Quit()
}
