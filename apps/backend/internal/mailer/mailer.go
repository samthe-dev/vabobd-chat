// Package mailer sends transactional email. The Brevo client is used when
// BREVO_API_KEY is set; otherwise the log-only mailer is used (dev mode) —
// it records that a mail would have been sent, never a password or token.
package mailer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"
)

type Mailer interface {
	Send(ctx context.Context, to, subject, textBody, htmlBody string) error
}

// BrevoMailer sends via the Brevo SMTP API v3.
type BrevoMailer struct {
	APIKey string
	Sender string
	HTTP   *http.Client
}

func NewBrevo(apiKey, sender string) *BrevoMailer {
	return &BrevoMailer{APIKey: apiKey, Sender: sender, HTTP: &http.Client{Timeout: 10 * time.Second}}
}

func (b *BrevoMailer) Send(ctx context.Context, to, subject, textBody, htmlBody string) error {
	payload, _ := json.Marshal(map[string]any{
		"sender":      map[string]string{"email": b.Sender},
		"to":          []map[string]string{{"email": to}},
		"subject":     subject,
		"textContent": textBody,
		"htmlContent": htmlBody,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://api.brevo.com/v3/smtp/email", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("api-key", b.APIKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := b.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("brevo: unexpected status %d", resp.StatusCode)
	}
	return nil
}

// LogMailer is the dev fallback: it logs the intent, never the token.
// The email address itself is not logged either (PII minimisation).
type LogMailer struct{ Log *slog.Logger }

func (l *LogMailer) Send(ctx context.Context, to, subject, textBody, htmlBody string) error {
	l.Log.Info("mail send (log-only mailer, BREVO_API_KEY not set)", "subject", subject)
	return nil
}
