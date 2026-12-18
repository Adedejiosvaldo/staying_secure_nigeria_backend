package sms

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// SMSGate sends through a spare Android phone running the open-source
// "SMS Gateway for Android" app (sms-gate.app, Apache-2.0). Texts go out from
// that phone's own Nigerian SIM as ordinary person-to-person messages, so no
// sender ID registration, KYC letters or DND route are needed. That makes it the
// easiest way to run a 10–20 person test.
//
// Trade-offs: the phone must stay charged and online, and in cloud mode the
// texts pass through the app's public relay. Pair it with a fallback provider
// (SMS_FALLBACK) once one is set up.
type SMSGate struct {
	baseURL  string
	user     string
	password string
	http     *http.Client
}

// NewSMSGate takes the API base URL: the public cloud
// (https://api.sms-gate.app/3rdparty/v1) or a private server.
func NewSMSGate(baseURL, user, password string) *SMSGate {
	if baseURL == "" {
		baseURL = "https://api.sms-gate.app/3rdparty/v1"
	}
	return &SMSGate{
		baseURL:  strings.TrimRight(baseURL, "/"),
		user:     user,
		password: password,
		http:     &http.Client{Timeout: 20 * time.Second},
	}
}

func (g *SMSGate) Name() string { return "smsgate" }

type smsGateMessage struct {
	TextMessage  smsGateText `json:"textMessage"`
	PhoneNumbers []string    `json:"phoneNumbers"`
}

type smsGateText struct {
	Text string `json:"text"`
}

func smsGatePayload(to, body string) ([]byte, error) {
	return json.Marshal(smsGateMessage{TextMessage: smsGateText{Text: body}, PhoneNumbers: []string{to}})
}

func (g *SMSGate) Send(ctx context.Context, to, body string) error {
	b, err := smsGatePayload(to, body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.baseURL+"/messages", bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.SetBasicAuth(g.user, g.password)
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.http.Do(req)
	if err != nil {
		return fmt.Errorf("smsgate: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("smsgate: status %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	// 202 means the relay queued it for the phone, not that the phone sent it.
	return nil
}

// Fallback tries each sender in order and stops at the first success.
type Fallback []Sender

func (f Fallback) Name() string {
	names := make([]string, len(f))
	for i, s := range f {
		names[i] = s.Name()
	}
	return strings.Join(names, "+")
}

func (f Fallback) Send(ctx context.Context, to, body string) error {
	var errs []string
	for _, s := range f {
		if err := s.Send(ctx, to, body); err != nil {
			errs = append(errs, err.Error())
			continue
		}
		return nil
	}
	return fmt.Errorf("sms: every provider failed: %s", strings.Join(errs, "; "))
}
