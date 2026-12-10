package auth

import (
	"context"
	"fmt"
	"log"
	"net/smtp"
	"sync"
	"time"
)

type MailSender interface {
	Send(ctx context.Context, to, subject, bodyText, actionURL string) error
}

type OutboxMessage struct {
	To        string    `json:"to"`
	Subject   string    `json:"subject"`
	ActionURL string    `json:"action_url"`
	SentAt    time.Time `json:"sent_at"`
}

// @spec AUTH-010, AUTH-012
type DevOutbox struct {
	mu       sync.Mutex
	messages []OutboxMessage
}

func NewDevOutbox() *DevOutbox {
	return &DevOutbox{}
}

func (d *DevOutbox) Send(_ context.Context, to, subject, _ string, actionURL string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	msg := OutboxMessage{
		To:        to,
		Subject:   subject,
		ActionURL: actionURL,
		SentAt:    time.Now().UTC(),
	}
	d.messages = append(d.messages, msg)
	if len(d.messages) > 100 {
		d.messages = d.messages[len(d.messages)-100:]
	}
	log.Printf("[DevOutbox] To=%s Subject=%q URL=%s", to, subject, actionURL)
	return nil
}

func (d *DevOutbox) Messages() []OutboxMessage {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]OutboxMessage, len(d.messages))
	copy(out, d.messages)
	return out
}

// @spec AUTH-010
type SMTPSender struct {
	Host string
	Port string
	User string
	Pass string
	From string
}

func (s *SMTPSender) Send(_ context.Context, to, subject, bodyText, actionURL string) error {
	addr := s.Host + ":" + s.Port
	var auth smtp.Auth
	if s.User != "" {
		auth = smtp.PlainAuth("", s.User, s.Pass, s.Host)
	}
	msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\n\r\n%s\n\n%s\r\n",
		s.From, to, subject, bodyText, actionURL)
	return smtp.SendMail(addr, auth, s.From, []string{to}, []byte(msg))
}
