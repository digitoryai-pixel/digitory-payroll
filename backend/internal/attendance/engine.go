// Package attendance turns raw punches (face device, biometric, geo-selfie,
// POS login, manual) into a daily attendance record against the rostered
// shift. Handles split shifts (lunch + dinner) and shifts that cross midnight.
package attendance

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Segment struct {
	Start string `json:"start"` // "HH:MM"
	End   string `json:"end"`   // "HH:MM"; earlier than Start means next day
}

type Shift struct {
	Segments           []Segment `json:"segments"`
	GraceMinutes       int       `json:"grace_minutes"`
	HalfDayMinutes     int       `json:"half_day_minutes"`
	FullDayMinutes     int       `json:"full_day_minutes"`
	OTThresholdMinutes int       `json:"ot_threshold_minutes"`
}

type Punch struct {
	At    time.Time
	Flags []string
}

type Day struct {
	Status        string     `json:"status"` // P, HD, A, WO, H
	FirstIn       *time.Time `json:"first_in,omitempty"`
	LastOut       *time.Time `json:"last_out,omitempty"`
	WorkedMinutes int        `json:"worked_minutes"`
	LateMinutes   int        `json:"late_minutes"`
	OTMinutes     int        `json:"ot_minutes"`
	Flags         []string   `json:"flags"`
}

// Window is the absolute time range for the shift on a given work date.
type Window struct{ Start, End time.Time }

func parseHM(s string) (int, int, error) {
	p := strings.Split(s, ":")
	if len(p) != 2 {
		return 0, 0, fmt.Errorf("bad time %q", s)
	}
	h, err1 := strconv.Atoi(p[0])
	m, err2 := strconv.Atoi(p[1])
	if err1 != nil || err2 != nil {
		return 0, 0, fmt.Errorf("bad time %q", s)
	}
	return h, m, nil
}

// Windows resolves the shift segments to absolute times for workDate in loc.
// A segment whose end is not after its start ends the next day; a segment
// that starts before the previous one ended also rolls to the next day.
func (s Shift) Windows(workDate time.Time, loc *time.Location) ([]Window, error) {
	base := time.Date(workDate.Year(), workDate.Month(), workDate.Day(), 0, 0, 0, 0, loc)
	var out []Window
	var prevEnd time.Time
	for _, seg := range s.Segments {
		sh, sm, err := parseHM(seg.Start)
		if err != nil {
			return nil, err
		}
		eh, em, err := parseHM(seg.End)
		if err != nil {
			return nil, err
		}
		st := base.Add(time.Duration(sh)*time.Hour + time.Duration(sm)*time.Minute)
		if !prevEnd.IsZero() && st.Before(prevEnd) {
			st = st.AddDate(0, 0, 1)
		}
		en := time.Date(st.Year(), st.Month(), st.Day(), eh, em, 0, 0, loc)
		if !en.After(st) {
			en = en.AddDate(0, 0, 1)
		}
		out = append(out, Window{st, en})
		prevEnd = en
	}
	return out, nil
}

func (s Shift) ScheduledMinutes(workDate time.Time, loc *time.Location) int {
	ws, _ := s.Windows(workDate, loc)
	total := 0
	for _, w := range ws {
		total += int(w.End.Sub(w.Start).Minutes())
	}
	return total
}

// CaptureRange is the range of punch times attributed to this work date:
// 4h before the first segment to 6h after the last.
func (s Shift) CaptureRange(workDate time.Time, loc *time.Location) (time.Time, time.Time, error) {
	ws, err := s.Windows(workDate, loc)
	if err != nil || len(ws) == 0 {
		return time.Time{}, time.Time{}, fmt.Errorf("shift has no segments")
	}
	return ws[0].Start.Add(-4 * time.Hour), ws[len(ws)-1].End.Add(6 * time.Hour), nil
}

const dedupeWindow = 2 * time.Minute

// Compute evaluates one employee-day. punches must already be filtered to the
// capture range. weekOff / holiday come from the roster and holiday calendar.
func Compute(sh Shift, workDate time.Time, loc *time.Location, punches []Punch, weekOff, holiday bool) Day {
	sort.Slice(punches, func(i, j int) bool { return punches[i].At.Before(punches[j].At) })
	// Collapse double taps / duplicate device + app punches.
	var ps []Punch
	for _, p := range punches {
		if len(ps) > 0 && p.At.Sub(ps[len(ps)-1].At) < dedupeWindow {
			continue
		}
		ps = append(ps, p)
	}

	day := Day{Flags: []string{}}
	for _, p := range ps {
		day.Flags = append(day.Flags, p.Flags...)
	}
	if len(ps) == 0 {
		switch {
		case holiday:
			day.Status = "H"
		case weekOff:
			day.Status = "WO"
		default:
			day.Status = "A"
		}
		return day
	}

	first, last := ps[0].At, ps[len(ps)-1].At
	day.FirstIn = &first
	if len(ps) > 1 {
		day.LastOut = &last
	}
	if len(ps)%2 == 1 {
		day.Flags = append(day.Flags, "missing_out_punch")
	}
	for i := 0; i+1 < len(ps); i += 2 {
		day.WorkedMinutes += int(ps[i+1].At.Sub(ps[i].At).Minutes())
	}

	ws, _ := sh.Windows(workDate, loc)
	if len(ws) > 0 {
		late := int(math.Floor(first.Sub(ws[0].Start).Minutes())) - sh.GraceMinutes
		if late > 0 {
			day.LateMinutes = late + sh.GraceMinutes
			day.Flags = append(day.Flags, "late")
		}
	}
	scheduled := sh.ScheduledMinutes(workDate, loc)
	if extra := day.WorkedMinutes - scheduled; extra > sh.OTThresholdMinutes {
		day.OTMinutes = extra
	}
	if weekOff || holiday {
		// Working on a week-off / holiday: whole day is OT, status stays present.
		day.OTMinutes = day.WorkedMinutes
		day.Flags = append(day.Flags, "worked_on_off_day")
	}

	switch {
	case day.WorkedMinutes >= sh.FullDayMinutes:
		day.Status = "P"
	case day.WorkedMinutes >= sh.HalfDayMinutes:
		day.Status = "HD"
	default:
		day.Status = "A"
		day.Flags = append(day.Flags, "short_hours")
	}
	day.Flags = uniq(day.Flags)
	return day
}

func uniq(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Punch validation for geo-selfie / face punches.
// ---------------------------------------------------------------------------

type Geofence struct {
	Lat, Lng float64
	RadiusM  float64
}

// Haversine distance in metres.
func DistanceM(lat1, lng1, lat2, lng2 float64) float64 {
	const R = 6371000.0
	toRad := func(x float64) float64 { return x * math.Pi / 180 }
	dLat, dLng := toRad(lat2-lat1), toRad(lng2-lng1)
	a := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(toRad(lat1))*math.Cos(toRad(lat2))*math.Sin(dLng/2)*math.Sin(dLng/2)
	return 2 * R * math.Asin(math.Sqrt(a))
}

// ValidatePunch returns flags for a punch. Flagged punches are stored and
// counted, but surface in the manager's exception queue.
func ValidatePunch(source string, lat, lng *float64, fence *Geofence, faceScore *float32, minFaceScore float32) []string {
	var flags []string
	if source == "geo_selfie" {
		if lat == nil || lng == nil {
			flags = append(flags, "no_location")
		} else if fence != nil && DistanceM(*lat, *lng, fence.Lat, fence.Lng) > fence.RadiusM {
			flags = append(flags, "outside_geofence")
		}
	}
	if (source == "face" || source == "geo_selfie") && faceScore != nil && *faceScore < minFaceScore {
		flags = append(flags, "low_face_match")
	}
	return flags
}
