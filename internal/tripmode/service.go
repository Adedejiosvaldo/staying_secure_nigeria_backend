package tripmode

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/adedejiosvaldo/safetrace/backend/internal/sms"
)

// Service runs Trip Mode: the requests from the app and the silence watchdog.
type Service struct {
	Store      Store
	SMS        sms.Sender
	Corridors  *Corridors
	Dark       DarkHours
	Ladder     LadderConfig
	Msg        Messages
	Now        func() time.Time
	Log        *log.Logger
	RetryDelay time.Duration

	wg sync.WaitGroup
}

// NewService fills in defaults for anything left empty.
func NewService(store Store, sender sms.Sender, corridors *Corridors) *Service {
	dark := DefaultDarkHours()
	return &Service{
		Store:     store,
		SMS:       sender,
		Corridors: corridors,
		Dark:      dark,
		Ladder:    DefaultLadder(),
		Msg:       Messages{Loc: dark.Loc},
		Now:       time.Now,
		Log:       log.Default(),
	}
}

var (
	ErrForbidden  = errors.New("not your trip")
	ErrBadRequest = errors.New("bad request")
)

type badRequest struct{ msg string }

func (e badRequest) Error() string { return e.msg }
func (e badRequest) Unwrap() error { return ErrBadRequest }

func invalid(format string, a ...any) error { return badRequest{fmt.Sprintf(format, a...)} }

// HashToken is how device tokens are stored and looked up.
func HashToken(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// Register creates a device and returns its one-time-visible token.
func (s *Service) Register(ctx context.Context, name, phone string) (*Device, string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 40 {
		return nil, "", invalid("name is required (40 characters at most)")
	}
	p, err := NormalizePhone(phone)
	if err != nil {
		return nil, "", invalid("%s", err.Error())
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	d := &Device{ID: uuid.NewString(), TokenHash: HashToken(token), Name: name, Phone: p, CreatedAt: s.Now().UTC()}
	if err := s.Store.CreateDevice(ctx, d); err != nil {
		return nil, "", err
	}
	return d, token, nil
}

// StartRequest is what the app sends to begin a trip.
type StartRequest struct {
	Destination string    `json:"destination"`
	ETA         time.Time `json:"eta"`
	Contacts    []Contact `json:"contacts"`
	Details     Details   `json:"details"`
	RiskyRoute  bool      `json:"risky_route"`
	Fix         *Fix      `json:"fix,omitempty"`
}

// StartTrip validates the plan, stores it and tells each contact.
func (s *Service) StartTrip(ctx context.Context, dev *Device, req StartRequest) (*Trip, error) {
	now := s.Now().UTC()
	dest := strings.TrimSpace(req.Destination)
	if dest == "" || len(dest) > 80 {
		return nil, invalid("destination is required (80 characters at most)")
	}
	if req.ETA.Before(now.Add(5*time.Minute)) || req.ETA.After(now.Add(36*time.Hour)) {
		return nil, invalid("arrival time should be between 5 minutes and 36 hours from now")
	}
	if len(req.Contacts) < 1 || len(req.Contacts) > 3 {
		return nil, invalid("add 1 to 3 trusted contacts")
	}
	seen := map[string]bool{}
	contacts := make([]Contact, 0, len(req.Contacts))
	for _, c := range req.Contacts {
		n := strings.TrimSpace(c.Name)
		p, err := NormalizePhone(c.Phone)
		if n == "" || err != nil {
			return nil, invalid("each contact needs a name and a valid phone number")
		}
		if p == dev.Phone {
			return nil, invalid("a trusted contact can't be your own number")
		}
		if seen[p] {
			continue
		}
		seen[p] = true
		contacts = append(contacts, Contact{Name: n, Phone: p})
	}
	det := req.Details
	det.Plate = clip(strings.ToUpper(strings.TrimSpace(det.Plate)), 15)
	det.Company = clip(strings.TrimSpace(det.Company), 40)
	det.Park = clip(strings.TrimSpace(det.Park), 40)
	det.IMEI = clip(strings.TrimSpace(det.IMEI), 17)
	if det.DriverPhone != "" {
		p, err := NormalizePhone(det.DriverPhone)
		if err != nil {
			return nil, invalid("driver's number: %s", err.Error())
		}
		det.DriverPhone = p
	}

	t := &Trip{
		ID: uuid.NewString(), DeviceID: dev.ID, Traveller: dev.Name, Phone: dev.Phone,
		Destination: dest, ETA: req.ETA.UTC(), StartedAt: now, Contacts: contacts, Details: det,
		RiskyRoute: req.RiskyRoute, LastSeenAt: now, Stage: StageNormal, StageAt: now,
	}
	if req.Fix != nil {
		f := sanitizeFix(*req.Fix, now)
		t.Fixes = []Fix{f}
	}
	if err := s.Store.CreateTrip(ctx, t); err != nil {
		return nil, err
	}
	s.notify(contactPhones(t), s.Msg.TripStarted(t))
	return t, nil
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func sanitizeFix(f Fix, now time.Time) Fix {
	if f.At.IsZero() || f.At.After(now.Add(2*time.Minute)) {
		f.At = now
	}
	f.At = f.At.UTC()
	if f.Battery < 0 || f.Battery > 100 {
		f.Battery = -1
	}
	return f
}

func validFix(f Fix) bool {
	return f.Lat >= -90 && f.Lat <= 90 && f.Lng >= -180 && f.Lng <= 180 && !(f.Lat == 0 && f.Lng == 0)
}

func (s *Service) ownTrip(ctx context.Context, dev *Device, tripID string) (*Trip, error) {
	t, err := s.Store.GetTrip(ctx, tripID)
	if err != nil {
		return nil, err
	}
	if t.DeviceID != dev.ID {
		// Same answer as a missing trip, so trip IDs can't be probed.
		return nil, ErrNotFound
	}
	return t, nil
}

// Ping records a location report. If contacts had been told the phone was
// quiet, they hear it is back.
func (s *Service) Ping(ctx context.Context, dev *Device, tripID string, f Fix) error {
	if !validFix(f) {
		return invalid("location is missing or invalid")
	}
	t, err := s.ownTrip(ctx, dev, tripID)
	if err != nil {
		return err
	}
	now := s.Now().UTC()
	f = sanitizeFix(f, now)
	// The phone is alive when the server hears from it, even if its GPS has
	// nothing new (inside a bus, under a bridge). The fix keeps its own time.
	prev, reason, err := s.Store.AddFix(ctx, t.ID, f, now)
	if err != nil {
		return err
	}
	if prev >= StageSoftNote && reason != ReasonLate {
		s.notify(contactPhones(t), s.Msg.BackInTouch(t, now))
	}
	return nil
}

// OK is the traveller tapping "I'm OK". If they are past their arrival time,
// it moves the arrival time on by extend (default one hour).
func (s *Service) OK(ctx context.Context, dev *Device, tripID string, extend time.Duration) error {
	t, err := s.ownTrip(ctx, dev, tripID)
	if err != nil {
		return err
	}
	now := s.Now().UTC()
	var newETA *time.Time
	if extend <= 0 {
		extend = time.Hour
	}
	if extend > 12*time.Hour {
		extend = 12 * time.Hour
	}
	if now.Add(s.Ladder.LateCheck).After(t.ETA) {
		e := now.Add(extend)
		newETA = &e
	}
	prev, err := s.Store.ResetStage(ctx, t.ID, now, newETA)
	if err != nil {
		return err
	}
	if prev >= StageSoftNote {
		s.notify(contactPhones(t), s.Msg.TravellerOK(t, now))
	}
	return nil
}

// EndRequest is what the app sends when the trip is over.
type EndRequest struct {
	Reason          string `json:"reason"` // arrived | cancelled
	FalseAlarm      *bool  `json:"false_alarm,omitempty"`
	AlertsMadeSense *bool  `json:"alerts_made_sense,omitempty"`
}

// End closes a trip, deletes it, and tells contacts if they had been alerted.
func (s *Service) End(ctx context.Context, dev *Device, tripID string, req EndRequest) error {
	t, err := s.ownTrip(ctx, dev, tripID)
	if err != nil {
		return err
	}
	reason := req.Reason
	if reason != "arrived" && reason != "cancelled" {
		reason = "arrived"
	}
	return s.end(ctx, t, reason, req.FalseAlarm, req.AlertsMadeSense)
}

func (s *Service) end(ctx context.Context, t *Trip, reason string, falseAlarm, madeSense *bool) error {
	o := Outcome{
		ID: uuid.NewString(), StartedAt: t.StartedAt, EndedAt: s.Now().UTC(), EndReason: reason,
		Counters: t.Counters, FalseAlarm: falseAlarm, AlertsMadeSense: madeSense,
	}
	if err := s.Store.EndTrip(ctx, t.ID, o); err != nil {
		return err
	}
	if reason != "auto_closed" && (t.Counters.SoftNotes > 0 || t.Counters.FullAlerts > 0) {
		s.notify(contactPhones(t), s.Msg.Ended(t, reason))
	}
	return nil
}

// DeleteDevice removes the device and any running trip.
func (s *Service) DeleteDevice(ctx context.Context, dev *Device) error {
	if t, err := s.Store.ActiveTrip(ctx, dev.ID); err == nil {
		_ = s.end(ctx, t, "deleted", nil, nil)
	}
	return s.Store.DeleteDevice(ctx, dev.ID)
}

// Tick checks every running trip once. The watchdog calls it every minute.
func (s *Service) Tick(ctx context.Context) {
	trips, err := s.Store.ListTrips(ctx)
	if err != nil {
		s.Log.Printf("tripmode: list trips: %v", err)
		return
	}
	now := s.Now().UTC()
	for _, t := range trips {
		s.step(ctx, t, now)
	}
}

func (s *Service) step(ctx context.Context, t *Trip, now time.Time) {
	d := Decide(t, now, s.Corridors, s.Dark, s.Ladder)
	if d.Close {
		if err := s.end(ctx, t, "auto_closed", nil, nil); err != nil && !errors.Is(err, ErrNotFound) {
			s.Log.Printf("tripmode: auto-close %s: %v", t.ID, err)
		}
		return
	}
	if d.Stage <= t.Stage {
		return
	}
	c := t.Counters
	if d.HighRisk {
		c.HighRiskSeen = true
	}
	if d.Stage > c.MaxStage {
		c.MaxStage = d.Stage
	}
	var to []string
	var bodies []string
	switch d.Stage {
	case StageChecked:
		c.TravellerPings++
		to, bodies = []string{t.Phone}, []string{s.Msg.CheckTraveller(t, d)}
	case StageSoftNote:
		c.SoftNotes++
		to, bodies = contactPhones(t), []string{s.Msg.SoftNote(t, d, s.Ladder)}
	case StageFullAlert:
		c.FullAlerts++
		to, bodies = contactPhones(t), s.Msg.FullAlert(t, d)
	}
	if err := s.Store.AdvanceStage(ctx, t.ID, t.Stage, d.Stage, d.Reason, now, c); err != nil {
		if !errors.Is(err, ErrStageChanged) && !errors.Is(err, ErrNotFound) {
			s.Log.Printf("tripmode: advance %s: %v", t.ID, err)
		}
		return
	}
	s.Log.Printf("tripmode: trip %s stage %d -> %d (%s, silent %s, high risk %v)",
		t.ID, t.Stage, d.Stage, d.Reason, d.Silence.Round(time.Minute), d.HighRisk)
	s.notify(to, bodies...)
}

func contactPhones(t *Trip) []string {
	out := make([]string, 0, len(t.Contacts))
	for _, c := range t.Contacts {
		out = append(out, c.Phone)
	}
	return out
}

// notify sends bodies, in order, to each phone. It runs in the background so
// a slow SMS provider never holds up the app or the watchdog.
func (s *Service) notify(phones []string, bodies ...string) {
	for _, p := range phones {
		s.wg.Add(1)
		go func(p string) {
			defer s.wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			for _, b := range bodies {
				s.send(ctx, p, b)
			}
		}(p)
	}
}

// Wait blocks until every message queued so far has been tried. For tests
// and shutdown.
func (s *Service) Wait() { s.wg.Wait() }

func (s *Service) send(ctx context.Context, to, body string) {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if err = s.SMS.Send(ctx, to, body); err == nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Duration(attempt+1) * s.retryDelay()):
		}
	}
	s.Log.Printf("tripmode: sms to %s failed after 3 tries: %v", sms.MaskPhone(to), err)
}

func (s *Service) retryDelay() time.Duration {
	if s.RetryDelay > 0 {
		return s.RetryDelay
	}
	return 2 * time.Second
}

// RunWatchdog checks trips every interval until ctx is cancelled.
func (s *Service) RunWatchdog(ctx context.Context, every time.Duration) {
	tk := time.NewTicker(every)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			s.Tick(ctx)
		}
	}
}
