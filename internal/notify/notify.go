package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"strings"
	"time"
)

type Message struct{ To, Subject, Body string }
type Sender interface {
	Send(context.Context, Message) error
}
type SMTP struct{ Address, Username, Password, From string }

func (s SMTP) Send(ctx context.Context, m Message) error {
	from, e := mail.ParseAddress(s.From)
	if e != nil {
		return e
	}
	to, e := mail.ParseAddress(m.To)
	if e != nil {
		return e
	}
	if strings.ContainsAny(m.Subject, "\r\n") {
		return errors.New("invalid subject")
	}
	host, _, e := net.SplitHostPort(s.Address)
	if e != nil {
		return e
	}
	conn, e := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", s.Address)
	if e != nil {
		return e
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(15 * time.Second))
	c, e := smtp.NewClient(conn, host)
	if e != nil {
		return e
	}
	defer c.Close()
	if ok, _ := c.Extension("STARTTLS"); !ok {
		return errors.New("SMTP STARTTLS required")
	}
	if e = c.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); e != nil {
		return e
	}
	if s.Username != "" {
		if e = c.Auth(smtp.PlainAuth("", s.Username, s.Password, host)); e != nil {
			return e
		}
	}
	if e = c.Mail(from.Address); e != nil {
		return e
	}
	if e = c.Rcpt(to.Address); e != nil {
		return e
	}
	w, e := c.Data()
	if e != nil {
		return e
	}
	_, e = fmt.Fprintf(w, "From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s", from.Address, to.Address, m.Subject, m.Body)
	if e != nil {
		return e
	}
	if e = w.Close(); e != nil {
		return e
	}
	return c.Quit()
}

// Generic HTTP gateway contract; provider-specific adapters are required unless gateway accepts this JSON.
type SMSHTTP struct{ URL, Token string }

func (s SMSHTTP) Send(ctx context.Context, m Message) error {
	u, e := url.Parse(s.URL)
	if e != nil || u.Scheme != "https" || u.Host == "" {
		return errors.New("SMS gateway requires HTTPS")
	}
	b, _ := json.Marshal(map[string]string{"to": m.To, "message": m.Body})
	r, e := http.NewRequestWithContext(ctx, "POST", s.URL, bytes.NewReader(b))
	if e != nil {
		return e
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+s.Token)
	c := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, e := c.Do(r)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("SMS HTTP %d", resp.StatusCode)
	}
	return nil
}
