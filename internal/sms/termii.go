package sms

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Termii sends through Termii's Messaging API. It is the last provider in the
// plan: it needs an account, funded wallet and an approved sender ID first.
// Not used unless SMS_PROVIDER=termii.
type Termii struct {
	apiKey   string
	senderID string
	channel  string
	baseURL  string
	http     *http.Client
}

// baseURL is the API address shown in the Termii dashboard; empty uses the
// long-standing default.
func NewTermii(apiKey, senderID, channel, baseURL string) *Termii {
	if channel == "" {
		channel = "dnd" // delivers to numbers on the Do-Not-Disturb list
	}
	if baseURL == "" {
		baseURL = "https://api.ng.termii.com"
	}
	return &Termii{
		apiKey:   apiKey,
		senderID: senderID,
		channel:  channel,
		baseURL:  strings.TrimRight(baseURL, "/"),
		http:     &http.Client{Timeout: 15 * time.Second},
	}
}

func (t *Termii) Name() string { return "termii" }

func (t *Termii) Send(ctx context.Context, to, body string) error {
	payload := map[string]string{
		"api_key": t.apiKey,
		"to":      strings.TrimPrefix(to, "+"),
		"from":    t.senderID,
		"sms":     body,
		"type":    "plain",
		"channel": t.channel,
	}
	b, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.baseURL+"/api/sms/send", bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := t.http.Do(req)
	if err != nil {
		return fmt.Errorf("termii send: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("termii send: status %d", resp.StatusCode)
	}
	return nil
}
