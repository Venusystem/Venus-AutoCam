// Package notify contains delivery adapters. Adapters report provider
// acceptance; delivery is confirmed separately through provider receipts.
package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"strings"
	"time"
)

type Message struct{ To, Subject, Body string }

// Receipt describes provider acceptance of a message.
type Receipt struct {
	ProviderID string
	CostMicros int64
}

type Sender interface {
	Send(context.Context, Message) (Receipt, error)
}

type SMTP struct{ Address, Username, Password, From string }

func (s SMTP) Send(ctx context.Context, m Message) (Receipt, error) {
	from, err := mail.ParseAddress(s.From)
	if err != nil {
		return Receipt{}, err
	}
	to, err := mail.ParseAddress(m.To)
	if err != nil {
		return Receipt{}, err
	}
	if strings.ContainsAny(m.Subject, "\r\n") {
		return Receipt{}, errors.New("invalid subject")
	}
	host, _, err := net.SplitHostPort(s.Address)
	if err != nil {
		return Receipt{}, err
	}
	conn, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", s.Address)
	if err != nil {
		return Receipt{}, err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(20 * time.Second))
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		return Receipt{}, err
	}
	defer c.Close()
	if ok, _ := c.Extension("STARTTLS"); !ok {
		return Receipt{}, errors.New("SMTP STARTTLS required")
	}
	if err = c.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
		return Receipt{}, err
	}
	if s.Username != "" {
		if err = c.Auth(smtp.PlainAuth("", s.Username, s.Password, host)); err != nil {
			return Receipt{}, err
		}
	}
	if err = c.Mail(from.Address); err != nil {
		return Receipt{}, err
	}
	if err = c.Rcpt(to.Address); err != nil {
		return Receipt{}, err
	}
	w, err := c.Data()
	if err != nil {
		return Receipt{}, err
	}
	id := fmt.Sprintf("<%d.venusguard@%s>", time.Now().UnixNano(), host)
	_, err = fmt.Fprintf(w, "From: %s\r\nTo: %s\r\nSubject: %s\r\nMessage-ID: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s",
		from.Address, to.Address, m.Subject, id, time.Now().UTC().Format(time.RFC1123Z), strings.ReplaceAll(m.Body, "\n", "\r\n"))
	if err != nil {
		return Receipt{}, err
	}
	if err = w.Close(); err != nil {
		return Receipt{}, err
	}
	return Receipt{ProviderID: id}, c.Quit()
}

// SMSHTTP posts {"to","message","reference"} to an HTTPS gateway. A JSON
// response with "id" or "message_id" (and optional "cost_micros") is recorded
// so delivery receipts can be matched. Provider-specific adapters can
// implement Sender directly.
type SMSHTTP struct {
	URL, Token        string
	DefaultCostMicros int64
	Client            *http.Client
}

func (s SMSHTTP) Send(ctx context.Context, m Message) (Receipt, error) {
	u, err := url.Parse(s.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return Receipt{}, errors.New("SMS gateway requires HTTPS")
	}
	b, _ := json.Marshal(map[string]string{"to": m.To, "message": m.Body})
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, s.URL, bytes.NewReader(b))
	if err != nil {
		return Receipt{}, err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+s.Token)
	c := s.Client
	if c == nil {
		c = &http.Client{Timeout: 15 * time.Second}
	}
	client := *c
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(r)
	if err != nil {
		return Receipt{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Receipt{}, fmt.Errorf("SMS HTTP %d", resp.StatusCode)
	}
	var body struct {
		ID         string `json:"id"`
		MessageID  string `json:"message_id"`
		CostMicros int64  `json:"cost_micros"`
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	_ = json.Unmarshal(raw, &body)
	rec := Receipt{ProviderID: body.ID, CostMicros: s.DefaultCostMicros}
	if rec.ProviderID == "" {
		rec.ProviderID = body.MessageID
	}
	if body.CostMicros > 0 {
		rec.CostMicros = body.CostMicros
	}
	return rec, nil
}

// SMSSegments estimates billable GSM-7 segments (UCS-2 when non-ASCII).
func SMSSegments(body string) int {
	n := len([]rune(body))
	single, multi := 160, 153
	for _, r := range body {
		if r > 127 {
			single, multi = 70, 67
			break
		}
	}
	if n <= single {
		return 1
	}
	return (n + multi - 1) / multi
}
