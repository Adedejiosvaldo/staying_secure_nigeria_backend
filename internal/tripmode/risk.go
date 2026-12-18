package tripmode

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"time"
)

//go:embed corridors.json
var defaultCorridorsJSON []byte

// Corridor is a road with a history of kidnapping, as a rough polyline.
type Corridor struct {
	Name   string       `json:"name"`
	Points [][2]float64 `json:"points"` // [lat, lng]
}

// Corridors is the set of known risky roads plus a buffer either side.
type Corridors struct {
	BufferKm float64    `json:"buffer_km"`
	List     []Corridor `json:"corridors"`
}

// LoadCorridors reads corridors from path, or the built-in starter list when
// path is empty.
func LoadCorridors(path string) (*Corridors, error) {
	data := defaultCorridorsJSON
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read corridors: %w", err)
		}
		data = b
	}
	var c Corridors
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("parse corridors: %w", err)
	}
	if c.BufferKm <= 0 {
		c.BufferKm = 15
	}
	return &c, nil
}

// Match returns the corridor the point lies on, if any.
func (c *Corridors) Match(lat, lng float64) (string, bool) {
	if c == nil {
		return "", false
	}
	for _, cor := range c.List {
		for i := 0; i+1 < len(cor.Points); i++ {
			if distToSegmentKm(lat, lng, cor.Points[i], cor.Points[i+1]) <= c.BufferKm {
				return cor.Name, true
			}
		}
		if len(cor.Points) == 1 && distToSegmentKm(lat, lng, cor.Points[0], cor.Points[0]) <= c.BufferKm {
			return cor.Name, true
		}
	}
	return "", false
}

// distToSegmentKm uses a flat projection around the point, which is accurate
// enough at the scale of a 15 km buffer.
func distToSegmentKm(lat, lng float64, a, b [2]float64) float64 {
	const kmPerDegLat = 111.32
	kmPerDegLng := kmPerDegLat * math.Cos(lat*math.Pi/180)
	px, py := 0.0, 0.0
	ax, ay := (a[1]-lng)*kmPerDegLng, (a[0]-lat)*kmPerDegLat
	bx, by := (b[1]-lng)*kmPerDegLng, (b[0]-lat)*kmPerDegLat
	dx, dy := bx-ax, by-ay
	l2 := dx*dx + dy*dy
	t := 0.0
	if l2 > 0 {
		t = ((px-ax)*dx + (py-ay)*dy) / l2
		t = math.Max(0, math.Min(1, t))
	}
	cx, cy := ax+t*dx, ay+t*dy
	return math.Hypot(cx-px, cy-py)
}

// DarkHours is the local-time window in which a silent phone on a risky road
// is treated as urgent.
type DarkHours struct {
	Loc       *time.Location
	StartHour int // e.g. 18
	StartMin  int // e.g. 30
	EndHour   int // e.g. 6
	EndMin    int
}

// DefaultDarkHours is 18:30 to 06:00 Lagos time.
func DefaultDarkHours() DarkHours {
	loc, err := time.LoadLocation("Africa/Lagos")
	if err != nil {
		loc = time.FixedZone("WAT", 3600)
	}
	return DarkHours{Loc: loc, StartHour: 18, StartMin: 30, EndHour: 6, EndMin: 0}
}

// IsDark reports whether t falls in the dark window.
func (d DarkHours) IsDark(t time.Time) bool {
	lt := t.In(d.Loc)
	m := lt.Hour()*60 + lt.Minute()
	start := d.StartHour*60 + d.StartMin
	end := d.EndHour*60 + d.EndMin
	if start > end { // window crosses midnight
		return m >= start || m < end
	}
	return m >= start && m < end
}
