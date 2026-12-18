// Package sms sends text messages through a pluggable provider.
//
// Providers, easiest first:
//   - "log":     prints messages to the server log (development and dry runs)
//   - "smsgate": a spare Android phone with a Nigerian SIM (no sender ID needed)
//   - "twilio":  the existing Twilio account; Nigeria needs a registered
//     alphanumeric sender ID (about 3 weeks) for reliable delivery
//   - "termii":  Nigerian provider, planned last; needs an approved sender ID
//
// SMS_FALLBACK names a second provider tried when the first fails.
package sms

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
)

// Sender delivers one text message to one phone number in E.164 form.
type Sender interface {
	Send(ctx context.Context, to, body string) error
	Name() string
}

// Config selects and configures a provider.
type Config struct {
	Provider string // log | smsgate | twilio | termii
	Fallback string // optional second provider

	SMSGateURL      string
	SMSGateUser     string
	SMSGatePassword string

	TwilioAccountSID string
	TwilioAuthToken  string
	TwilioFrom       string

	TermiiAPIKey   string
	TermiiSenderID string
	TermiiChannel  string // dnd | generic
	TermiiBaseURL  string
}

// New returns the provider named in cfg.Provider (an empty provider means
// "log"), wrapped with cfg.Fallback when one is set.
func New(cfg Config) (Sender, error) {
	first, err := one(cfg, cfg.Provider)
	if err != nil {
		return nil, err
	}
	fb := strings.ToLower(strings.TrimSpace(cfg.Fallback))
	if fb == "" || fb == strings.ToLower(strings.TrimSpace(cfg.Provider)) {
		return first, nil
	}
	second, err := one(cfg, fb)
	if err != nil {
		return nil, fmt.Errorf("SMS_FALLBACK: %w", err)
	}
	return Fallback{first, second}, nil
}

func one(cfg Config, provider string) (Sender, error) {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "", "log":
		return &LogSender{}, nil
	case "smsgate":
		if cfg.SMSGateUser == "" || cfg.SMSGatePassword == "" {
			return nil, fmt.Errorf("sms: smsgate needs SMSGATE_USER and SMSGATE_PASSWORD from the gateway app")
		}
		return NewSMSGate(cfg.SMSGateURL, cfg.SMSGateUser, cfg.SMSGatePassword), nil
	case "twilio":
		if cfg.TwilioAccountSID == "" || cfg.TwilioAuthToken == "" || cfg.TwilioFrom == "" {
			return nil, fmt.Errorf("sms: twilio needs TWILIO_ACCOUNT_SID, TWILIO_AUTH_TOKEN and SMS_FROM")
		}
		return NewTwilio(cfg.TwilioAccountSID, cfg.TwilioAuthToken, cfg.TwilioFrom), nil
	case "termii":
		if cfg.TermiiAPIKey == "" || cfg.TermiiSenderID == "" {
			return nil, fmt.Errorf("sms: termii needs TERMII_API_KEY and SMS_FROM (approved sender ID)")
		}
		return NewTermii(cfg.TermiiAPIKey, cfg.TermiiSenderID, cfg.TermiiChannel, cfg.TermiiBaseURL), nil
	default:
		return nil, fmt.Errorf("sms: unknown provider %q (use log, smsgate, twilio or termii)", provider)
	}
}

// LogSender writes messages to the log instead of sending them.
type LogSender struct{}

func (LogSender) Name() string { return "log" }

func (LogSender) Send(_ context.Context, to, body string) error {
	log.Printf("[sms:log] to=%s body=%q", MaskPhone(to), body)
	return nil
}

// Recorder keeps sent messages in memory. Used in tests.
type Recorder struct {
	mu   sync.Mutex
	Sent []Message
	Err  error
}

type Message struct{ To, Body string }

func (r *Recorder) Name() string { return "recorder" }

func (r *Recorder) Send(_ context.Context, to, body string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Err != nil {
		return r.Err
	}
	r.Sent = append(r.Sent, Message{To: to, Body: body})
	return nil
}

func (r *Recorder) Messages() []Message {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Message, len(r.Sent))
	copy(out, r.Sent)
	return out
}

// MaskPhone hides the middle of a phone number for logs.
func MaskPhone(p string) string {
	if len(p) <= 6 {
		return "***"
	}
	return p[:4] + strings.Repeat("*", len(p)-6) + p[len(p)-2:]
}
