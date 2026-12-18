package tripmode

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/adedejiosvaldo/safetrace/backend/internal/sms"
)

var lagos = DefaultDarkHours().Loc

// at returns a Lagos local time on 2 Jan 2027.
func at(h, m int) time.Time { return time.Date(2027, 1, 2, h, m, 0, 0, lagos) }

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

func newTestService(t *testing.T, start time.Time) (*Service, *MemStore, *sms.Recorder, *clock) {
	t.Helper()
	cor, err := LoadCorridors("")
	if err != nil {
		t.Fatal(err)
	}
	st := NewMemStore()
	rec := &sms.Recorder{}
	svc := NewService(st, rec, cor)
	ck := &clock{t: start}
	svc.Now = ck.Now
	svc.Log = log.New(io.Discard, "", 0)
	svc.RetryDelay = time.Millisecond
	return svc, st, rec, ck
}

func TestNormalizePhone(t *testing.T) {
	cases := map[string]string{
		"0803 123 4567":     "+2348031234567",
		"+234 803 123 4567": "+2348031234567",
		"2348031234567":     "+2348031234567",
		"8031234567":        "+2348031234567",
		"+44 7700 900123":   "+447700900123",
	}
	for in, want := range cases {
		got, err := NormalizePhone(in)
		if err != nil || got != want {
			t.Errorf("NormalizePhone(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "12345", "0803-ABC-4567"} {
		if _, err := NormalizePhone(bad); err == nil {
			t.Errorf("NormalizePhone(%q) should fail", bad)
		}
	}
}

func TestCorridorMatch(t *testing.T) {
	c, _ := LoadCorridors("")
	if name, ok := c.Match(9.60, 7.36); !ok || !strings.Contains(name, "Kaduna") {
		t.Errorf("point on Abuja-Kaduna road not matched: %q %v", name, ok)
	}
	if _, ok := c.Match(6.52, 3.38); ok { // Lagos Island
		t.Error("Lagos should not match any corridor")
	}
}

func TestDarkHours(t *testing.T) {
	d := DefaultDarkHours()
	for _, tc := range []struct {
		t    time.Time
		dark bool
	}{{at(18, 29), false}, {at(18, 30), true}, {at(23, 0), true}, {at(5, 59), true}, {at(6, 0), false}, {at(12, 0), false}} {
		if got := d.IsDark(tc.t); got != tc.dark {
			t.Errorf("IsDark(%s) = %v, want %v", tc.t.Format("15:04"), got, tc.dark)
		}
	}
}

func trip(start time.Time, eta time.Time, lat, lng float64) *Trip {
	return &Trip{
		ID: "t1", Traveller: "Ade", Phone: "+2348000000000", Destination: "Kaduna",
		StartedAt: start, ETA: eta, LastSeenAt: start,
		Fixes: []Fix{{At: start, Lat: lat, Lng: lng, Battery: 60}},
	}
}

func TestDecideLadder(t *testing.T) {
	c, _ := LoadCorridors("")
	dark := DefaultDarkHours()
	cfg := DefaultLadder()

	// Daytime, off-corridor: soft ladder.
	tr := trip(at(10, 0), at(16, 0), 6.52, 3.38)
	for _, tc := range []struct {
		silent time.Duration
		stage  int
	}{{29 * time.Minute, 0}, {30 * time.Minute, 1}, {45 * time.Minute, 2}, {60 * time.Minute, 3}} {
		d := Decide(tr, at(10, 0).Add(tc.silent), c, dark, cfg)
		if d.Stage != tc.stage || d.HighRisk {
			t.Errorf("day, silent %s: stage %d high %v, want %d", tc.silent, d.Stage, d.HighRisk, tc.stage)
		}
	}

	// After dark on the Abuja-Kaduna road: full alert after 10 minutes.
	tr = trip(at(19, 0), at(23, 0), 9.60, 7.36)
	if d := Decide(tr, at(19, 9), c, dark, cfg); d.Stage != 0 {
		t.Errorf("9 min silent on corridor: stage %d, want 0", d.Stage)
	}
	d := Decide(tr, at(19, 10), c, dark, cfg)
	if d.Stage != StageFullAlert || !d.HighRisk || d.Reason != ReasonSilentHighRisk {
		t.Errorf("10 min silent on corridor after dark: %+v", d)
	}

	// Same road in daylight: soft ladder.
	tr = trip(at(13, 0), at(17, 0), 9.60, 7.36)
	if d := Decide(tr, at(13, 10), c, dark, cfg); d.Stage != 0 || d.HighRisk {
		t.Errorf("daytime corridor should not be high risk: %+v", d)
	}

	// Traveller-flagged road after dark counts as high risk.
	tr = trip(at(20, 0), at(23, 0), 6.52, 3.38)
	tr.RiskyRoute = true
	if d := Decide(tr, at(20, 10), c, dark, cfg); d.Stage != StageFullAlert {
		t.Errorf("flagged road after dark: %+v", d)
	}

	// Late but still reporting: soft note at most, never full.
	tr = trip(at(8, 0), at(12, 0), 6.52, 3.38)
	tr.LastSeenAt = at(14, 55)
	d = Decide(tr, at(15, 0), c, dark, cfg)
	if d.Stage != StageSoftNote || d.Reason != ReasonLate {
		t.Errorf("3h late but reporting: %+v", d)
	}

	// Forgotten trip closes 12 hours after arrival time.
	tr = trip(at(8, 0), at(10, 0), 6.52, 3.38)
	tr.LastSeenAt = at(21, 59)
	if d := Decide(tr, at(22, 0), c, dark, cfg); !d.Close {
		t.Errorf("trip 12h past arrival should close: %+v", d)
	}
}

func TestLowRiskLadderEndToEnd(t *testing.T) {
	svc, st, rec, ck := newTestService(t, at(9, 0))
	ctx := context.Background()
	dev, _, err := svc.Register(ctx, "Ade", "08030000001")
	if err != nil {
		t.Fatal(err)
	}
	tr, err := svc.StartTrip(ctx, dev, StartRequest{
		Destination: "Ibadan", ETA: at(13, 0),
		Contacts: []Contact{{"Mum", "08030000002"}, {"Tolu", "08030000003"}},
		Details:  Details{Plate: "kja 123 xy", Company: "GUO", DriverPhone: "08030000004", IMEI: "356938035643809"},
		Fix:      &Fix{Lat: 6.6, Lng: 3.4, Battery: 12},
	})
	if err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	if got := len(rec.Messages()); got != 2 {
		t.Fatalf("trip start should text both contacts, got %d", got)
	}

	ck.Add(30 * time.Minute)
	svc.Tick(ctx)
	svc.Wait()
	msgs := rec.Messages()
	if len(msgs) != 3 || msgs[2].To != dev.Phone || !strings.Contains(msgs[2].Body, "I'm OK") {
		t.Fatalf("30 min: traveller should be asked; got %+v", msgs)
	}
	svc.Tick(ctx) // same minute again: nothing new
	svc.Wait()
	if len(rec.Messages()) != 3 {
		t.Fatal("a second tick must not resend")
	}

	ck.Add(15 * time.Minute)
	svc.Tick(ctx)
	svc.Wait()
	msgs = rec.Messages()
	if len(msgs) != 5 || !strings.Contains(msgs[4].Body, "probably died") {
		t.Fatalf("45 min: soft battery note to both contacts; got %+v", msgs[3:])
	}

	ck.Add(15 * time.Minute)
	svc.Tick(ctx)
	svc.Wait()
	msgs = rec.Messages()
	full := msgs[5:]
	if len(full) != 6 { // 3 messages x 2 contacts (no earlier trail with one fix)
		t.Fatalf("60 min: full alert, want 6 messages, got %d: %+v", len(full), full)
	}
	joined := ""
	for _, m := range full {
		joined += m.Body + "\n"
	}
	for _, want := range []string{"SafeTrace ALERT", "KJA 123 XY", "GUO", "+2348030000004", "356938035643809", "112", "code word", "maps.google.com"} {
		if !strings.Contains(joined, want) {
			t.Errorf("full alert missing %q", want)
		}
	}

	// Phone comes back: contacts hear it, ladder resets.
	ck.Add(5 * time.Minute)
	if err := svc.Ping(ctx, dev, tr.ID, Fix{Lat: 7.3, Lng: 3.9, Battery: 10}); err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	msgs = rec.Messages()
	if last := msgs[len(msgs)-1].Body; !strings.Contains(last, "back in touch") {
		t.Errorf("want back-in-touch, got %q", last)
	}
	got, _ := st.GetTrip(ctx, tr.ID)
	if got.Stage != StageNormal {
		t.Errorf("stage after ping = %d", got.Stage)
	}

	// End: trip deleted, contacts told, outcome kept without personal data.
	fa := true
	if err := svc.End(ctx, dev, tr.ID, EndRequest{Reason: "arrived", FalseAlarm: &fa}); err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	if _, err := st.GetTrip(ctx, tr.ID); err != ErrNotFound {
		t.Error("trip should be deleted after end")
	}
	if len(st.Outcomes) != 1 || st.Outcomes[0].Counters.FullAlerts != 1 || st.Outcomes[0].FalseAlarm == nil {
		t.Errorf("outcome not recorded: %+v", st.Outcomes)
	}
	b, _ := json.Marshal(st.Outcomes[0])
	for _, leak := range []string{"Ibadan", "0803", "Mum", "GUO"} {
		if strings.Contains(string(b), leak) {
			t.Errorf("outcome leaks %q", leak)
		}
	}
	msgs = rec.Messages()
	if last := msgs[len(msgs)-1].Body; !strings.Contains(last, "arrived") {
		t.Errorf("want arrival note, got %q", last)
	}
}

func TestLateTripDoesNotRepeatNotes(t *testing.T) {
	svc, _, rec, ck := newTestService(t, at(9, 0))
	ctx := context.Background()
	dev, _, _ := svc.Register(ctx, "Ade", "08030000001")
	tr, _ := svc.StartTrip(ctx, dev, StartRequest{Destination: "Ibadan", ETA: at(11, 0),
		Contacts: []Contact{{"Mum", "08030000002"}}, Fix: &Fix{Lat: 6.6, Lng: 3.4, Battery: 80}})
	svc.Wait()
	// Phone keeps reporting every 5 minutes until 13:00.
	for ck.Now().Before(at(13, 0)) {
		ck.Add(5 * time.Minute)
		if err := svc.Ping(ctx, dev, tr.ID, Fix{Lat: 6.7, Lng: 3.5, Battery: 70}); err != nil {
			t.Fatal(err)
		}
		svc.Tick(ctx)
		svc.Wait()
	}
	var traveller, contact int
	for _, m := range rec.Messages()[1:] {
		if m.To == dev.Phone {
			traveller++
		} else {
			contact++
			if !strings.Contains(m.Body, "still reporting") {
				t.Errorf("late note should say phone still reporting: %q", m.Body)
			}
		}
	}
	if traveller != 1 || contact != 1 {
		t.Errorf("late trip: %d traveller checks, %d contact notes; want 1 and 1", traveller, contact)
	}

	// I'm OK moves the arrival time on and clears the stage.
	if err := svc.OK(ctx, dev, tr.ID, 90*time.Minute); err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	ck.Add(time.Minute)
	svc.Tick(ctx)
	svc.Wait()
	msgs := rec.Messages()
	if last := msgs[len(msgs)-1].Body; !strings.Contains(last, "says they're OK") {
		t.Errorf("after I'm OK contacts should hear it, got %q", last)
	}
}

func TestOtherDeviceCannotTouchTrip(t *testing.T) {
	svc, _, _, _ := newTestService(t, at(9, 0))
	ctx := context.Background()
	a, _, _ := svc.Register(ctx, "Ade", "08030000001")
	b, _, _ := svc.Register(ctx, "Bola", "08030000009")
	tr, err := svc.StartTrip(ctx, a, StartRequest{Destination: "Ibadan", ETA: at(11, 0), Contacts: []Contact{{"Mum", "08030000002"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Ping(ctx, b, tr.ID, Fix{Lat: 6.6, Lng: 3.4}); err != ErrNotFound {
		t.Errorf("other device ping: %v", err)
	}
	if err := svc.End(ctx, b, tr.ID, EndRequest{}); err != ErrNotFound {
		t.Errorf("other device end: %v", err)
	}
	svc.Wait()
}

func TestHTTPFlow(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc, _, rec, _ := newTestService(t, time.Now())
	r := gin.New()
	h := &HTTP{Svc: svc, InviteCode: "jan-test"}
	h.Routes(r.Group("/v1"))

	do := func(method, path, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	if w := do("POST", "/v1/devices", "", `{"name":"Ade","phone":"08030000001","invite_code":"wrong"}`); w.Code != http.StatusForbidden {
		t.Fatalf("bad invite: %d", w.Code)
	}
	w := do("POST", "/v1/devices", "", `{"name":"Ade","phone":"08030000001","invite_code":"jan-test"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("register: %d %s", w.Code, w.Body)
	}
	var reg struct{ Token string }
	_ = json.Unmarshal(w.Body.Bytes(), &reg)

	if w := do("POST", "/v1/trips", "", `{}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", w.Code)
	}
	eta := time.Now().Add(3 * time.Hour).UTC().Format(time.RFC3339)
	w = do("POST", "/v1/trips", reg.Token, `{"destination":"Ibadan","eta":"`+eta+`","contacts":[{"name":"Mum","phone":"08030000002"}],"details":{"plate":"KJA123XY"}}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	var tv tripView
	_ = json.Unmarshal(w.Body.Bytes(), &tv)

	if w := do("POST", "/v1/trips", reg.Token, `{"destination":"Ibadan","eta":"`+eta+`","contacts":[{"name":"Mum","phone":"08030000002"}]}`); w.Code != http.StatusConflict {
		t.Fatalf("second trip: %d", w.Code)
	}
	if w := do("POST", "/v1/trips/"+tv.ID+"/ping", reg.Token, `{"lat":6.6,"lng":3.4,"accuracy_m":20,"battery_pct":55}`); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"if_silent":[{`) {
		t.Fatalf("ping: %d %s", w.Code, w.Body)
	}
	if w := do("GET", "/v1/trips/active", reg.Token, ``); w.Code != http.StatusOK {
		t.Fatalf("active: %d", w.Code)
	}
	if w := do("POST", "/v1/trips/"+tv.ID+"/end", reg.Token, `{"reason":"arrived"}`); w.Code != http.StatusNoContent {
		t.Fatalf("end: %d", w.Code)
	}
	if w := do("GET", "/v1/trips/active", reg.Token, ``); w.Code != http.StatusNotFound {
		t.Fatalf("active after end: %d", w.Code)
	}
	if w := do("DELETE", "/v1/devices/me", reg.Token, ``); w.Code != http.StatusNoContent {
		t.Fatalf("delete me: %d", w.Code)
	}
	if w := do("GET", "/v1/trips/active", reg.Token, ``); w.Code != http.StatusUnauthorized {
		t.Fatalf("token after delete: %d", w.Code)
	}
	svc.Wait()
	_ = rec
}

func TestPlan(t *testing.T) {
	cfg := DefaultLadder()
	lagos, _ := time.LoadLocation("Africa/Lagos")
	noon := time.Date(2027, 1, 3, 12, 0, 0, 0, lagos)
	tr := &Trip{StartedAt: noon, LastSeenAt: noon, ETA: noon.Add(3 * time.Hour)}
	steps, high := Plan(tr, noon, &Corridors{}, DefaultDarkHours(), cfg)
	if high || len(steps) != 3 || steps[0].Step != "check_you" || !steps[2].At.Equal(noon.Add(60*time.Minute)) {
		t.Fatalf("daytime plan wrong: high=%v %+v", high, steps)
	}
	tr.Stage = StageChecked
	steps, _ = Plan(tr, noon, &Corridors{}, DefaultDarkHours(), cfg)
	if len(steps) != 2 || steps[0].Step != "note_contacts" {
		t.Fatalf("steps already taken should be dropped: %+v", steps)
	}
	night := time.Date(2027, 1, 3, 21, 0, 0, 0, lagos)
	risky := &Trip{StartedAt: night, LastSeenAt: night, ETA: night.Add(3 * time.Hour), RiskyRoute: true}
	steps, high = Plan(risky, night, &Corridors{}, DefaultDarkHours(), cfg)
	if !high || len(steps) != 1 || steps[0].Step != "full_alert" || !steps[0].At.Equal(night.Add(10*time.Minute)) {
		t.Fatalf("risky night plan wrong: high=%v %+v", high, steps)
	}
}

// A phone with no new GPS (inside a bus) still checks in with its last fix.
// That check-in must count as the phone being alive.
func TestStaleFixStillCountsAsAlive(t *testing.T) {
	svc, st, rec, ck := newTestService(t, at(9, 0))
	ctx := context.Background()
	dev, _, _ := svc.Register(ctx, "Ade", "08030000001")
	first := at(9, 0)
	tr, _ := svc.StartTrip(ctx, dev, StartRequest{Destination: "Ibadan", ETA: at(13, 0),
		Contacts: []Contact{{"Mum", "08030000002"}}, Fix: &Fix{At: first, Lat: 6.6, Lng: 3.4, Battery: 80}})
	svc.Wait()
	for i := 0; i < 20; i++ { // 100 minutes of check-ins, all with the 9:00 fix
		ck.Add(5 * time.Minute)
		if err := svc.Ping(ctx, dev, tr.ID, Fix{At: first, Lat: 6.6, Lng: 3.4, Battery: 79}); err != nil {
			t.Fatal(err)
		}
		svc.Tick(ctx)
		svc.Wait()
	}
	got, _ := st.GetTrip(ctx, tr.ID)
	if got.Stage != StageNormal || len(rec.Messages()) != 1 {
		t.Fatalf("stale-fix check-ins should keep the trip calm: stage %d, %d texts", got.Stage, len(rec.Messages()))
	}
	if len(got.Fixes) != 1 {
		t.Fatalf("repeated fix should not fill the trail: %d fixes", len(got.Fixes))
	}
}
