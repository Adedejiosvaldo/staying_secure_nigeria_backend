package tripmode

import (
	"context"
	"errors"
	"time"
)

var (
	ErrNotFound     = errors.New("not found")
	ErrActiveTrip   = errors.New("device already has an active trip")
	ErrStageChanged = errors.New("trip stage changed")
)

// Store is everything Trip Mode keeps. Postgres in production, memory in tests.
type Store interface {
	CreateDevice(ctx context.Context, d *Device) error
	DeviceByTokenHash(ctx context.Context, hash string) (*Device, error)
	DeleteDevice(ctx context.Context, deviceID string) error

	CreateTrip(ctx context.Context, t *Trip) error
	GetTrip(ctx context.Context, id string) (*Trip, error)
	ActiveTrip(ctx context.Context, deviceID string) (*Trip, error)
	ListTrips(ctx context.Context) ([]*Trip, error)

	// AddFix appends a fix (keeping the last MaxFixes) and sets last_seen_at.
	// A stage reached through silence drops back to StageNormal; a stage
	// reached through lateness stays. It returns the stage before.
	AddFix(ctx context.Context, tripID string, f Fix) (prevStage int, prevReason Reason, err error)

	// ResetStage sets the stage to StageNormal and last_seen_at to at, and
	// moves the arrival time when newETA is not nil. Returns the stage before.
	ResetStage(ctx context.Context, tripID string, at time.Time, newETA *time.Time) (prevStage int, err error)

	// AdvanceStage moves a trip from stage `from` to `to` only if it is still
	// at `from`, so two watchdog ticks can never send the same alert twice.
	AdvanceStage(ctx context.Context, tripID string, from, to int, reason Reason, at time.Time, c Counters) error

	// EndTrip deletes the trip and records an anonymous outcome.
	EndTrip(ctx context.Context, tripID string, o Outcome) error
}
