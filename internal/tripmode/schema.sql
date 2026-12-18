-- SafeTrace Version 1 (Trip Mode). Safe to run on every start.
CREATE TABLE IF NOT EXISTS tm_devices (
    id          UUID PRIMARY KEY,
    token_hash  TEXT NOT NULL UNIQUE,
    name        TEXT NOT NULL,
    phone       TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- One row per running trip. Deleted when the trip ends.
CREATE TABLE IF NOT EXISTS tm_trips (
    id           UUID PRIMARY KEY,
    device_id    UUID NOT NULL UNIQUE REFERENCES tm_devices(id) ON DELETE CASCADE,
    destination  TEXT NOT NULL,
    eta          TIMESTAMPTZ NOT NULL,
    started_at   TIMESTAMPTZ NOT NULL,
    contacts     JSONB NOT NULL,
    details      JSONB NOT NULL DEFAULT '{}'::jsonb,
    risky_route  BOOLEAN NOT NULL DEFAULT FALSE,
    fixes        JSONB NOT NULL DEFAULT '[]'::jsonb,
    last_seen_at TIMESTAMPTZ NOT NULL,
    stage        INT NOT NULL DEFAULT 0,
    stage_at     TIMESTAMPTZ NOT NULL,
    stage_reason TEXT NOT NULL DEFAULT '',
    counters     JSONB NOT NULL DEFAULT '{}'::jsonb
);

-- What survives a trip: no names, numbers or places. Used to judge the
-- January test against the stop rules.
CREATE TABLE IF NOT EXISTS tm_trip_outcomes (
    id                UUID PRIMARY KEY,
    started_at        TIMESTAMPTZ NOT NULL,
    ended_at          TIMESTAMPTZ NOT NULL,
    end_reason        TEXT NOT NULL,
    counters          JSONB NOT NULL DEFAULT '{}'::jsonb,
    false_alarm       BOOLEAN,
    alerts_made_sense BOOLEAN
);
