package tripmode

import "time"

// LadderConfig holds the alert timings. Defaults match the Version 1 plan.
type LadderConfig struct {
	HighRiskSilence time.Duration // silence on a risky road after dark before the full alert
	CheckAfter      time.Duration // silence before asking the traveller
	SoftAfter       time.Duration // silence before the soft note to contacts
	FullAfter       time.Duration // silence before the full alert anywhere
	LateCheck       time.Duration // time past arrival before asking the traveller
	LateSoft        time.Duration // time past arrival before a note to contacts
	LowBatteryPct   int           // at or below this, a quiet phone is "probably battery"
	AutoClose       time.Duration // close and delete a forgotten trip this long after arrival time
	AutoCloseAlert  time.Duration // same, for a trip whose full alert went out
}

func DefaultLadder() LadderConfig {
	return LadderConfig{
		HighRiskSilence: 10 * time.Minute,
		CheckAfter:      30 * time.Minute,
		SoftAfter:       45 * time.Minute,
		FullAfter:       60 * time.Minute,
		LateCheck:       45 * time.Minute,
		LateSoft:        60 * time.Minute,
		LowBatteryPct:   15,
		AutoClose:       12 * time.Hour,
		AutoCloseAlert:  72 * time.Hour,
	}
}

// Reason says why a trip moved up the ladder.
type Reason string

const (
	ReasonNone           Reason = ""
	ReasonSilentHighRisk Reason = "silent_high_risk"
	ReasonSilent         Reason = "silent"
	ReasonLate           Reason = "late"
	ReasonAutoClose      Reason = "auto_close"
)

// Decision is what the watchdog should do with a trip right now.
type Decision struct {
	Stage    int // target stage; act only when greater than the trip's stage
	Reason   Reason
	HighRisk bool
	Corridor string
	Silence  time.Duration
	Late     time.Duration
	Close    bool // trip should be closed and deleted
}

// Risk works out whether a silent phone right now is high risk: after dark,
// and either on a known corridor or on a road the traveller flagged.
func Risk(t *Trip, now time.Time, c *Corridors, dark DarkHours) (bool, string) {
	if !dark.IsDark(now) {
		return false, ""
	}
	if f := t.LastFix(); f != nil {
		if name, ok := c.Match(f.Lat, f.Lng); ok {
			return true, name
		}
	}
	if t.RiskyRoute {
		return true, ""
	}
	return false, ""
}

// Decide is the whole alert ladder as a pure function, so it can be tested
// without a database, a clock or a phone.
func Decide(t *Trip, now time.Time, c *Corridors, dark DarkHours, cfg LadderConfig) Decision {
	seen := t.LastSeenAt
	if seen.IsZero() {
		seen = t.StartedAt
	}
	d := Decision{Silence: now.Sub(seen)}
	if now.After(t.ETA) {
		d.Late = now.Sub(t.ETA)
	}
	d.HighRisk, d.Corridor = Risk(t, now, c, dark)

	limit := cfg.AutoClose
	if t.Stage >= StageFullAlert {
		limit = cfg.AutoCloseAlert
	}
	if d.Late >= limit {
		d.Close = true
		d.Reason = ReasonAutoClose
		return d
	}

	switch {
	case d.HighRisk && d.Silence >= cfg.HighRiskSilence:
		d.Stage, d.Reason = StageFullAlert, ReasonSilentHighRisk
	case d.Silence >= cfg.FullAfter:
		d.Stage, d.Reason = StageFullAlert, ReasonSilent
	case d.Silence >= cfg.SoftAfter:
		d.Stage, d.Reason = StageSoftNote, ReasonSilent
	case d.Silence >= cfg.CheckAfter:
		d.Stage, d.Reason = StageChecked, ReasonSilent
	}

	// Lateness alone never sends the full alert: a phone that is still
	// reporting is not missing, only slow.
	lateStage := StageNormal
	switch {
	case d.Late >= cfg.LateSoft:
		lateStage = StageSoftNote
	case d.Late >= cfg.LateCheck:
		lateStage = StageChecked
	}
	if lateStage > d.Stage {
		d.Stage, d.Reason = lateStage, ReasonLate
	}
	return d
}

// PlannedStep is one rung of the ladder that will fire if the phone stays
// quiet from now on. The app shows these so the traveller knows exactly what
// happens next and when.
type PlannedStep struct {
	At   time.Time `json:"at"`
	Step string    `json:"step"` // check_you | note_contacts | full_alert
}

var stepNames = map[int]string{StageChecked: "check_you", StageSoftNote: "note_contacts", StageFullAlert: "full_alert"}

// Plan lists the steps still ahead if the phone goes silent after its last
// check-in, judged by today's risk. Steps already taken are left out. Risk can
// change as night falls or the road changes, so the app should refresh it.
func Plan(t *Trip, now time.Time, c *Corridors, dark DarkHours, cfg LadderConfig) (steps []PlannedStep, highRisk bool) {
	seen := t.LastSeenAt
	if seen.IsZero() {
		seen = t.StartedAt
	}
	highRisk, _ = Risk(t, now, c, dark)
	if highRisk {
		if t.Stage < StageFullAlert {
			steps = append(steps, PlannedStep{At: seen.Add(cfg.HighRiskSilence), Step: stepNames[StageFullAlert]})
		}
		return steps, true
	}
	for _, s := range []struct {
		stage int
		after time.Duration
	}{{StageChecked, cfg.CheckAfter}, {StageSoftNote, cfg.SoftAfter}, {StageFullAlert, cfg.FullAfter}} {
		if t.Stage < s.stage {
			steps = append(steps, PlannedStep{At: seen.Add(s.after), Step: stepNames[s.stage]})
		}
	}
	return steps, false
}
