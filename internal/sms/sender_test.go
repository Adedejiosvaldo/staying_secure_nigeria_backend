package sms

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNew(t *testing.T) {
	if s, err := New(Config{}); err != nil || s.Name() != "log" {
		t.Fatalf("empty provider should be log: %v %v", s, err)
	}
	if _, err := New(Config{Provider: "twilio"}); err == nil {
		t.Fatal("twilio without credentials should fail")
	}
	if _, err := New(Config{Provider: "carrier-pigeon"}); err == nil {
		t.Fatal("unknown provider should fail")
	}
}

func TestTermiiPayload(t *testing.T) {
	var got map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sms/send" {
			t.Errorf("path %s", r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(200)
	}))
	defer srv.Close()
	s := NewTermii("key", "SafeTrace", "", srv.URL+"/")
	if err := s.Send(context.Background(), "+2348030000001", "hello"); err != nil {
		t.Fatal(err)
	}
	if got["to"] != "2348030000001" || got["channel"] != "dnd" || got["from"] != "SafeTrace" || got["sms"] != "hello" {
		t.Errorf("payload %+v", got)
	}
}

func TestMaskPhone(t *testing.T) {
	if got := MaskPhone("+2348031234567"); got != "+234********67" {
		t.Errorf("MaskPhone = %s", got)
	}
}

func TestSMSGatePayload(t *testing.T) {
	b, err := smsGatePayload("+2348031234567", "hello")
	if err != nil {
		t.Fatal(err)
	}
	if got := string(b); got != `{"textMessage":{"text":"hello"},"phoneNumbers":["+2348031234567"]}` {
		t.Fatalf("payload = %s", got)
	}
}

func TestSMSGateSendsWithBasicAuth(t *testing.T) {
	var gotUser, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, _, _ = r.BasicAuth()
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	g := NewSMSGate(srv.URL+"/3rdparty/v1", "gw", "pw")
	if err := g.Send(context.Background(), "+2348031234567", "hi"); err != nil {
		t.Fatal(err)
	}
	if gotUser != "gw" || gotPath != "/3rdparty/v1/messages" {
		t.Fatalf("user %q path %q", gotUser, gotPath)
	}
}

type failing struct{}

func (failing) Name() string                               { return "failing" }
func (failing) Send(context.Context, string, string) error { return errors.New("down") }

func TestFallback(t *testing.T) {
	rec := &Recorder{}
	f := Fallback{failing{}, rec}
	if err := f.Send(context.Background(), "+2348031234567", "x"); err != nil || len(rec.Sent) != 1 {
		t.Fatalf("fallback should use the second sender: %v, %d sent", err, len(rec.Sent))
	}
	s, err := New(Config{Provider: "log", Fallback: "smsgate", SMSGateUser: "u", SMSGatePassword: "p"})
	if err != nil || s.Name() != "log+smsgate" {
		t.Fatalf("New with fallback: %v %v", s, err)
	}
}
