package tripmode

import (
	"context"
	"sync"
	"time"
)

// MemStore keeps everything in memory. For tests and local dry runs.
type MemStore struct {
	mu       sync.Mutex
	devices  map[string]*Device
	trips    map[string]*Trip
	Outcomes []Outcome
}

func NewMemStore() *MemStore {
	return &MemStore{devices: map[string]*Device{}, trips: map[string]*Trip{}}
}

func cloneTrip(t *Trip) *Trip {
	c := *t
	c.Contacts = append([]Contact(nil), t.Contacts...)
	c.Fixes = append([]Fix(nil), t.Fixes...)
	return &c
}

func (s *MemStore) CreateDevice(_ context.Context, d *Device) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := *d
	s.devices[d.ID] = &c
	return nil
}

func (s *MemStore) DeviceByTokenHash(_ context.Context, hash string) (*Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.devices {
		if d.TokenHash == hash {
			c := *d
			return &c, nil
		}
	}
	return nil, ErrNotFound
}

func (s *MemStore) DeleteDevice(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.devices, id)
	for k, t := range s.trips {
		if t.DeviceID == id {
			delete(s.trips, k)
		}
	}
	return nil
}

func (s *MemStore) CreateTrip(_ context.Context, t *Trip) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.trips {
		if e.DeviceID == t.DeviceID {
			return ErrActiveTrip
		}
	}
	s.trips[t.ID] = cloneTrip(t)
	return nil
}

func (s *MemStore) GetTrip(_ context.Context, id string) (*Trip, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.trips[id]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneTrip(t), nil
}

func (s *MemStore) ActiveTrip(_ context.Context, deviceID string) (*Trip, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.trips {
		if t.DeviceID == deviceID {
			return cloneTrip(t), nil
		}
	}
	return nil, ErrNotFound
}

func (s *MemStore) ListTrips(_ context.Context) ([]*Trip, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Trip, 0, len(s.trips))
	for _, t := range s.trips {
		out = append(out, cloneTrip(t))
	}
	return out, nil
}

func (s *MemStore) AddFix(_ context.Context, id string, f Fix) (int, Reason, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.trips[id]
	if !ok {
		return 0, ReasonNone, ErrNotFound
	}
	t.Fixes = append(t.Fixes, f)
	if len(t.Fixes) > MaxFixes {
		t.Fixes = t.Fixes[len(t.Fixes)-MaxFixes:]
	}
	if f.At.After(t.LastSeenAt) {
		t.LastSeenAt = f.At
	}
	prev, reason := t.Stage, t.StageReason
	if reason != ReasonLate {
		t.Stage, t.StageAt, t.StageReason = StageNormal, f.At, ReasonNone
	}
	return prev, reason, nil
}

func (s *MemStore) ResetStage(_ context.Context, id string, at time.Time, newETA *time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.trips[id]
	if !ok {
		return 0, ErrNotFound
	}
	prev := t.Stage
	t.Stage, t.StageAt, t.StageReason = StageNormal, at, ReasonNone
	if newETA != nil {
		t.ETA = *newETA
	}
	if at.After(t.LastSeenAt) {
		t.LastSeenAt = at
	}
	return prev, nil
}

func (s *MemStore) AdvanceStage(_ context.Context, id string, from, to int, reason Reason, at time.Time, c Counters) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.trips[id]
	if !ok {
		return ErrNotFound
	}
	if t.Stage != from {
		return ErrStageChanged
	}
	t.Stage, t.StageAt, t.StageReason, t.Counters = to, at, reason, c
	return nil
}

func (s *MemStore) EndTrip(_ context.Context, id string, o Outcome) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.trips[id]; !ok {
		return ErrNotFound
	}
	delete(s.trips, id)
	s.Outcomes = append(s.Outcomes, o)
	return nil
}
