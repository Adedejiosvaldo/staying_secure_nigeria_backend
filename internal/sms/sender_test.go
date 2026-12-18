package sms

import (
	"context"
	"encoding/json"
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
