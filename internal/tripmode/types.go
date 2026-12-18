// Package tripmode is SafeTrace Version 1: a traveller sets up one trip
// (destination, arrival time, 2-3 trusted contacts, vehicle details), the phone
// reports in every few minutes, and the server watches for silence. If the
// phone goes quiet it climbs a risk-weighted alert ladder. When the trip ends,
// everything about it except anonymous counters is deleted.
package tripmode

import "time"

// Device is one installed app. It authenticates with a bearer token whose
// SHA-256 hash is the only thing stored.
type Device struct {
	ID        string
	TokenHash string
	Name      string // traveller's first name, used in messages to contacts
	Phone     string // traveller's phone, E.164
	CreatedAt time.Time
}

// Contact is a trusted contact for one trip. Contacts are stored per trip
// and deleted with it.
type Contact struct {
	Name  string `json:"name"`
	Phone string `json:"phone"`
}

// Details are what the traveller captured about the vehicle before boarding.
// The plate photo stays on the phone; only the typed plate number is sent.
type Details struct {
	Plate       string `json:"plate,omitempty"`
	DriverPhone string `json:"driver_phone,omitempty"`
	Company     string `json:"company,omitempty"`
	Park        string `json:"park,omitempty"`
	IMEI        string `json:"imei,omitempty"`
}

// Fix is one location report from the phone.
type Fix struct {
	At       time.Time `json:"at"`
	Lat      float64   `json:"lat"`
	Lng      float64   `json:"lng"`
	Accuracy float64   `json:"accuracy_m"`
	Battery  int       `json:"battery_pct"` // -1 when unknown
}

// MaxFixes is how many recent reports the server keeps for a trip. This is
// the short trail that goes into an incident pack; the full trail stays on
// the phone.
const MaxFixes = 6

// Ladder stages. A trip only moves up while silent, and drops back to
// StageNormal when the phone reports again or the traveller taps "I'm OK".
const (
	StageNormal    = 0
	StageChecked   = 1 // asked the traveller to open the app
	StageSoftNote  = 2 // told contacts the phone is quiet, no action yet
	StageFullAlert = 3 // sent the incident pack
)

// Trip is one active trip. It exists only while the trip is running.
type Trip struct {
	ID          string
	DeviceID    string
	Traveller   string
	Phone       string
	Destination string
	ETA         time.Time
	StartedAt   time.Time
	Contacts    []Contact
	Details     Details
	RiskyRoute  bool // traveller said this road feels risky
	Fixes       []Fix
	LastSeenAt  time.Time
	Stage       int
	StageAt     time.Time
	// StageReason is why the trip is at its stage. A stage reached by
	// lateness is not cleared by a location report, only by I'm OK or End.
	StageReason Reason
	Counters    Counters
}

// Counters survive the trip, without any location or names, so the January
// test can be judged against the stop rules.
type Counters struct {
	SoftNotes      int  `json:"soft_notes"`
	FullAlerts     int  `json:"full_alerts"`
	TravellerPings int  `json:"traveller_checks"`
	MaxStage       int  `json:"max_stage"`
	HighRiskSeen   bool `json:"high_risk_seen"`
}

// LastFix returns the newest fix, or nil.
func (t *Trip) LastFix() *Fix {
	if len(t.Fixes) == 0 {
		return nil
	}
	f := t.Fixes[len(t.Fixes)-1]
	return &f
}

// Outcome is what is kept after a trip ends. No names, numbers or places.
type Outcome struct {
	ID              string
	StartedAt       time.Time
	EndedAt         time.Time
	EndReason       string // arrived | cancelled | auto_closed | deleted
	Counters        Counters
	FalseAlarm      *bool // traveller's answer at the end, when alerts went out
	AlertsMadeSense *bool
}
