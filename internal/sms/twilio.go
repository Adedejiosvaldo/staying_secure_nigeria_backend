package sms

import (
	"context"
	"fmt"

	"github.com/twilio/twilio-go"
	twilioApi "github.com/twilio/twilio-go/rest/api/v2010"
)

// Twilio sends through the project's existing Twilio account.
// For Nigeria, SMS_FROM should be a registered alphanumeric sender ID or a
// number Twilio allows for Nigerian delivery.
type Twilio struct {
	client *twilio.RestClient
	from   string
}

func NewTwilio(sid, token, from string) *Twilio {
	return &Twilio{
		client: twilio.NewRestClientWithParams(twilio.ClientParams{Username: sid, Password: token}),
		from:   from,
	}
}

func (t *Twilio) Name() string { return "twilio" }

func (t *Twilio) Send(_ context.Context, to, body string) error {
	params := &twilioApi.CreateMessageParams{}
	params.SetTo(to)
	params.SetFrom(t.from)
	params.SetBody(body)
	if _, err := t.client.Api.CreateMessage(params); err != nil {
		return fmt.Errorf("twilio send: %w", err)
	}
	return nil
}
