package tripmode

import (
	"fmt"
	"strings"
	"time"
)

// Messages builds every text the server sends. Keep each under ~300
// characters (two SMS segments) so delivery stays cheap and reliable.
type Messages struct {
	Loc *time.Location
}

func (m Messages) clock(t time.Time) string {
	return t.In(m.Loc).Format("3:04 PM")
}

func mapLink(f *Fix) string {
	return fmt.Sprintf("https://maps.google.com/?q=%.5f,%.5f", f.Lat, f.Lng)
}

func batteryKnown(f *Fix) bool { return f != nil && f.Battery >= 0 }

// TripStarted goes to each contact when the trip begins, so an alert later is
// never the first they hear of SafeTrace.
func (m Messages) TripStarted(t *Trip) string {
	return fmt.Sprintf("SafeTrace (trial): %s added you as a trusted contact for a trip to %s, due about %s. You'll only hear from us again if their phone goes quiet or they arrive late.",
		t.Traveller, t.Destination, m.clock(t.ETA))
}

// CheckTraveller asks the traveller to open the app.
func (m Messages) CheckTraveller(t *Trip, d Decision) string {
	if d.Reason == ReasonLate {
		return fmt.Sprintf("SafeTrace: you were due in %s at %s. Open SafeTrace and end your trip, or tap I'm OK. If we don't hear from you, your contacts get a gentle note in about 15 minutes.",
			t.Destination, m.clock(t.ETA))
	}
	return fmt.Sprintf("SafeTrace: we haven't heard from your phone for %d minutes. Open SafeTrace and tap I'm OK. If we don't hear from you, your contacts get a gentle note in about 15 minutes.",
		minutes(d.Silence))
}

// SoftNote tells contacts the phone is quiet but there is no cause to act yet.
func (m Messages) SoftNote(t *Trip, d Decision, cfg LadderConfig) string {
	f := t.LastFix()
	where := ""
	if f != nil {
		where = fmt.Sprintf(" Last seen %s near %s", m.clock(f.At), mapLink(f))
	}
	if d.Reason == ReasonLate && d.Silence < cfg.CheckAfter {
		return fmt.Sprintf("SafeTrace: %s was due in %s at %s and hasn't ended the trip yet. Their phone is still reporting, so they're probably just delayed. No need to act; a call is fine if you want.%s",
			t.Traveller, t.Destination, m.clock(t.ETA), where)
	}
	cause := "Signal often drops on long roads, so this may be nothing."
	if batteryKnown(f) && f.Battery <= cfg.LowBatteryPct {
		cause = fmt.Sprintf("Battery was %d%%, so the phone has probably died.", f.Battery)
	}
	return fmt.Sprintf("SafeTrace: %s's phone has been quiet for %d minutes on the way to %s. %s No need to act yet. We'll text again if it stays quiet.%s",
		t.Traveller, minutes(d.Silence), t.Destination, cause, where)
}

// FullAlert is the incident pack, split into short messages sent in order.
func (m Messages) FullAlert(t *Trip, d Decision) []string {
	f := t.LastFix()
	var b strings.Builder
	why := fmt.Sprintf("no signal from %s's phone for %d minutes", t.Traveller, minutes(d.Silence))
	if d.HighRisk {
		road := "a road they marked as risky"
		if d.Corridor != "" {
			road = "the " + d.Corridor
		}
		why += " on " + road + " after dark"
	}
	fmt.Fprintf(&b, "SafeTrace ALERT: %s, travelling to %s.", why, t.Destination)
	if f != nil {
		fmt.Fprintf(&b, " Last seen %s near %s", m.clock(f.At), mapLink(f))
		if batteryKnown(f) {
			fmt.Fprintf(&b, ", battery %d%%", f.Battery)
		}
		b.WriteString(".")
	} else {
		fmt.Fprintf(&b, " No location since the trip started at %s.", m.clock(t.StartedAt))
	}
	msgs := []string{b.String()}

	if trail := m.trail(t); trail != "" {
		msgs = append(msgs, "Earlier positions: "+trail)
	}

	var v []string
	if t.Details.Company != "" {
		v = append(v, t.Details.Company)
	}
	if t.Details.Plate != "" {
		v = append(v, "plate "+t.Details.Plate)
	}
	if t.Details.DriverPhone != "" {
		v = append(v, "driver "+t.Details.DriverPhone)
	}
	if t.Details.Park != "" {
		v = append(v, "boarded at "+t.Details.Park)
	}
	veh := "Vehicle details: none recorded."
	if len(v) > 0 {
		veh = "Vehicle: " + strings.Join(v, ", ") + "."
	}
	veh += fmt.Sprintf(" %s's phone: %s", t.Traveller, t.Phone)
	if t.Details.IMEI != "" {
		veh += ", IMEI " + t.Details.IMEI
	}
	msgs = append(msgs, veh+".")

	msgs = append(msgs, fmt.Sprintf("First hour: 1) Call %s, then text. 2) Call 112 and give the plate and last location. 3) Call the transport company with the plate. 4) If anyone demands money, record every call, note the number and time, and ask for your family code word before anything else.",
		t.Traveller))
	return msgs
}

func (m Messages) trail(t *Trip) string {
	if len(t.Fixes) < 2 {
		return ""
	}
	var parts []string
	// Skip the newest (already in the first message); oldest first.
	for i := 0; i < len(t.Fixes)-1 && len(parts) < 3; i++ {
		f := t.Fixes[len(t.Fixes)-2-i]
		parts = append([]string{fmt.Sprintf("%s %.4f,%.4f", m.clock(f.At), f.Lat, f.Lng)}, parts...)
	}
	return strings.Join(parts, "; ")
}

// BackInTouch tells contacts the phone is reporting again.
func (m Messages) BackInTouch(t *Trip, at time.Time) string {
	return fmt.Sprintf("SafeTrace: %s's phone is back in touch as of %s. Nothing more to do for now.", t.Traveller, m.clock(at))
}

// TravellerOK tells contacts the traveller tapped I'm OK.
func (m Messages) TravellerOK(t *Trip, at time.Time) string {
	return fmt.Sprintf("SafeTrace: %s says they're OK (%s). Nothing more to do for now.", t.Traveller, m.clock(at))
}

// Ended tells contacts who were alerted that the trip is over.
func (m Messages) Ended(t *Trip, reason string) string {
	if reason == "arrived" {
		return fmt.Sprintf("SafeTrace: %s has arrived and ended the trip. Thank you for being their contact.", t.Traveller)
	}
	return fmt.Sprintf("SafeTrace: %s has ended the trip.", t.Traveller)
}

func minutes(d time.Duration) int { return int(d.Round(time.Minute) / time.Minute) }
