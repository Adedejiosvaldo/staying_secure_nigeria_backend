package tripmode

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var schemaSQL string

// PGStore keeps Trip Mode data in Postgres.
type PGStore struct{ pool *pgxpool.Pool }

// NewPGStore connects and creates the Trip Mode tables if they are missing.
func NewPGStore(ctx context.Context, databaseURL string) (*PGStore, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping: %w", err)
	}
	if _, err := pool.Exec(ctx, schemaSQL); err != nil {
		pool.Close()
		return nil, fmt.Errorf("schema: %w", err)
	}
	return &PGStore{pool: pool}, nil
}

func (s *PGStore) Close() { s.pool.Close() }

func (s *PGStore) CreateDevice(ctx context.Context, d *Device) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO tm_devices (id, token_hash, name, phone, created_at) VALUES ($1,$2,$3,$4,$5)`,
		d.ID, d.TokenHash, d.Name, d.Phone, d.CreatedAt)
	return err
}

func (s *PGStore) DeviceByTokenHash(ctx context.Context, hash string) (*Device, error) {
	var d Device
	err := s.pool.QueryRow(ctx,
		`SELECT id, token_hash, name, phone, created_at FROM tm_devices WHERE token_hash=$1`, hash).
		Scan(&d.ID, &d.TokenHash, &d.Name, &d.Phone, &d.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &d, err
}

func (s *PGStore) DeleteDevice(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM tm_devices WHERE id=$1`, id)
	return err
}

const tripCols = `t.id, t.device_id, d.name, d.phone, t.destination, t.eta, t.started_at,
	t.contacts, t.details, t.risky_route, t.fixes, t.last_seen_at, t.stage, t.stage_at, t.stage_reason, t.counters`

func scanTrip(row pgx.Row) (*Trip, error) {
	var t Trip
	var contacts, details, fixes, counters []byte
	err := row.Scan(&t.ID, &t.DeviceID, &t.Traveller, &t.Phone, &t.Destination, &t.ETA, &t.StartedAt,
		&contacts, &details, &t.RiskyRoute, &fixes, &t.LastSeenAt, &t.Stage, &t.StageAt, &t.StageReason, &counters)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	for _, p := range []struct {
		b []byte
		v any
	}{{contacts, &t.Contacts}, {details, &t.Details}, {fixes, &t.Fixes}, {counters, &t.Counters}} {
		if len(p.b) > 0 {
			if err := json.Unmarshal(p.b, p.v); err != nil {
				return nil, err
			}
		}
	}
	return &t, nil
}

func (s *PGStore) CreateTrip(ctx context.Context, t *Trip) error {
	contacts, _ := json.Marshal(t.Contacts)
	details, _ := json.Marshal(t.Details)
	fixes, _ := json.Marshal(t.Fixes)
	counters, _ := json.Marshal(t.Counters)
	_, err := s.pool.Exec(ctx, `INSERT INTO tm_trips
		(id, device_id, destination, eta, started_at, contacts, details, risky_route, fixes, last_seen_at, stage, stage_at, stage_reason, counters)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		t.ID, t.DeviceID, t.Destination, t.ETA, t.StartedAt, contacts, details, t.RiskyRoute, fixes,
		t.LastSeenAt, t.Stage, t.StageAt, string(t.StageReason), counters)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return ErrActiveTrip
	}
	return err
}

func (s *PGStore) GetTrip(ctx context.Context, id string) (*Trip, error) {
	return scanTrip(s.pool.QueryRow(ctx,
		`SELECT `+tripCols+` FROM tm_trips t JOIN tm_devices d ON d.id=t.device_id WHERE t.id=$1`, id))
}

func (s *PGStore) ActiveTrip(ctx context.Context, deviceID string) (*Trip, error) {
	return scanTrip(s.pool.QueryRow(ctx,
		`SELECT `+tripCols+` FROM tm_trips t JOIN tm_devices d ON d.id=t.device_id WHERE t.device_id=$1`, deviceID))
}

func (s *PGStore) ListTrips(ctx context.Context) ([]*Trip, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+tripCols+` FROM tm_trips t JOIN tm_devices d ON d.id=t.device_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Trip
	for rows.Next() {
		t, err := scanTrip(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *PGStore) AddFix(ctx context.Context, id string, f Fix) (int, Reason, error) {
	var prev int
	var reason string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var raw []byte
		var lastSeen time.Time
		if err := tx.QueryRow(ctx, `SELECT fixes, stage, stage_reason, last_seen_at FROM tm_trips WHERE id=$1 FOR UPDATE`, id).
			Scan(&raw, &prev, &reason, &lastSeen); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		var fixes []Fix
		_ = json.Unmarshal(raw, &fixes)
		fixes = append(fixes, f)
		if len(fixes) > MaxFixes {
			fixes = fixes[len(fixes)-MaxFixes:]
		}
		if f.At.After(lastSeen) {
			lastSeen = f.At
		}
		b, _ := json.Marshal(fixes)
		if Reason(reason) == ReasonLate {
			_, err := tx.Exec(ctx, `UPDATE tm_trips SET fixes=$2, last_seen_at=$3 WHERE id=$1`, id, b, lastSeen)
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE tm_trips SET fixes=$2, last_seen_at=$3, stage=0, stage_at=$4, stage_reason='' WHERE id=$1`,
			id, b, lastSeen, f.At)
		return err
	})
	return prev, Reason(reason), err
}

func (s *PGStore) ResetStage(ctx context.Context, id string, at time.Time, newETA *time.Time) (int, error) {
	var prev int
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT stage FROM tm_trips WHERE id=$1 FOR UPDATE`, id).Scan(&prev); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE tm_trips SET stage=0, stage_at=$2, stage_reason='',
			last_seen_at=GREATEST(last_seen_at,$2), eta=COALESCE($3, eta) WHERE id=$1`, id, at, newETA)
		return err
	})
	return prev, err
}

func (s *PGStore) AdvanceStage(ctx context.Context, id string, from, to int, reason Reason, at time.Time, c Counters) error {
	counters, _ := json.Marshal(c)
	tag, err := s.pool.Exec(ctx, `UPDATE tm_trips SET stage=$3, stage_at=$4, counters=$5, stage_reason=$6 WHERE id=$1 AND stage=$2`,
		id, from, to, at, counters, string(reason))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrStageChanged
	}
	return nil
}

func (s *PGStore) EndTrip(ctx context.Context, id string, o Outcome) error {
	counters, _ := json.Marshal(o.Counters)
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM tm_trips WHERE id=$1`, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		_, err = tx.Exec(ctx, `INSERT INTO tm_trip_outcomes (id, started_at, ended_at, end_reason, counters, false_alarm, alerts_made_sense)
			VALUES ($1,$2,$3,$4,$5,$6,$7)`, o.ID, o.StartedAt, o.EndedAt, o.EndReason, counters, o.FalseAlarm, o.AlertsMadeSense)
		return err
	})
}
