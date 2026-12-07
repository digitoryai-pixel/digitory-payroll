package attendance

import (
	"testing"
	"time"
)

var ist = time.FixedZone("IST", 5*3600+1800)

func at(day, h, m int) Punch { return Punch{At: time.Date(2026, 12, day, h, m, 0, 0, ist)} }

var splitShift = Shift{
	Segments:     []Segment{{"11:00", "15:00"}, {"18:30", "23:30"}},
	GraceMinutes: 10, HalfDayMinutes: 240, FullDayMinutes: 480, OTThresholdMinutes: 30,
}

var nightShift = Shift{
	Segments:     []Segment{{"18:00", "02:00"}},
	GraceMinutes: 10, HalfDayMinutes: 240, FullDayMinutes: 450, OTThresholdMinutes: 30,
}

func TestSplitShiftFullDay(t *testing.T) {
	wd := time.Date(2026, 12, 5, 0, 0, 0, 0, ist)
	d := Compute(splitShift, wd, ist, []Punch{at(5, 10, 55), at(5, 15, 5), at(5, 18, 25), at(5, 23, 40)}, false, false)
	if d.Status != "P" || d.WorkedMinutes != 565 || d.LateMinutes != 0 {
		t.Fatalf("got %+v", d)
	}
	if d.OTMinutes != 0 { // 565 - 540 = 25 <= 30 threshold
		t.Fatalf("ot: %d", d.OTMinutes)
	}
}

func TestNightShiftCrossesMidnight(t *testing.T) {
	wd := time.Date(2026, 12, 5, 0, 0, 0, 0, ist)
	ws, _ := nightShift.Windows(wd, ist)
	if ws[0].End.Day() != 6 || ws[0].End.Hour() != 2 {
		t.Fatalf("window end %v", ws[0].End)
	}
	d := Compute(nightShift, wd, ist, []Punch{at(5, 18, 30), at(6, 3, 30)}, false, false)
	if d.Status != "P" || d.LateMinutes != 30 || d.OTMinutes != 60 {
		t.Fatalf("got %+v", d)
	}
}

func TestMissingOutAndDoubleTap(t *testing.T) {
	wd := time.Date(2026, 12, 5, 0, 0, 0, 0, ist)
	d := Compute(splitShift, wd, ist, []Punch{at(5, 11, 0), at(5, 11, 1)}, false, false)
	if d.Status != "A" || !has(d.Flags, "missing_out_punch") {
		t.Fatalf("got %+v", d)
	}
}

func TestWeekOffAndHoliday(t *testing.T) {
	wd := time.Date(2026, 12, 5, 0, 0, 0, 0, ist)
	if Compute(splitShift, wd, ist, nil, true, false).Status != "WO" {
		t.Fatal("week off")
	}
	d := Compute(splitShift, wd, ist, []Punch{at(5, 11, 0), at(5, 15, 0)}, false, true)
	if d.Status != "HD" || d.OTMinutes != 240 || !has(d.Flags, "worked_on_off_day") {
		t.Fatalf("holiday work %+v", d)
	}
}

func TestGeofence(t *testing.T) {
	fence := &Geofence{Lat: 12.9716, Lng: 77.5946, RadiusM: 150}
	in, inLng := 12.9717, 77.5947
	out, outLng := 12.9816, 77.5946
	if f := ValidatePunch("geo_selfie", &in, &inLng, fence, nil, 0.8); len(f) != 0 {
		t.Fatalf("inside flagged %v", f)
	}
	if f := ValidatePunch("geo_selfie", &out, &outLng, fence, nil, 0.8); !has(f, "outside_geofence") {
		t.Fatalf("outside not flagged %v", f)
	}
	low := float32(0.5)
	if f := ValidatePunch("face", nil, nil, nil, &low, 0.8); !has(f, "low_face_match") {
		t.Fatal("face score")
	}
}

func has(s []string, x string) bool {
	for _, v := range s {
		if v == x {
			return true
		}
	}
	return false
}
