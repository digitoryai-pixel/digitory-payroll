package face

import (
	"math"
	"math/rand"
	"testing"
)

func unit(v []float32) []float32 {
	var s float64
	for _, x := range v {
		s += float64(x) * float64(x)
	}
	n := float32(math.Sqrt(s))
	for i := range v {
		v[i] /= n
	}
	return v
}

func randVec(r *rand.Rand) []float32 {
	v := make([]float32, Dim)
	for i := range v {
		v[i] = float32(r.NormFloat64())
	}
	return unit(v)
}

// near returns a vector with roughly the given cosine to base.
func near(r *rand.Rand, base []float32, cos float64) []float32 {
	noise := randVec(r)
	// remove component along base
	d := Cosine(noise, base)
	for i := range noise {
		noise[i] -= float32(d) * base[i]
	}
	noise = unit(noise)
	s := math.Sqrt(1 - cos*cos)
	v := make([]float32, Dim)
	for i := range v {
		v[i] = float32(cos)*base[i] + float32(s)*noise[i]
	}
	return unit(v)
}

func frame(e []float32, yaw float64) Frame {
	return Frame{OK: true, Faces: 1, Quality: &Quality{Yaw: yaw}, Embedding: e}
}

func TestEncodeDecode(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	v := randVec(r)
	got, err := Decode(Encode(v))
	if err != nil || Cosine(got, v) < 0.9999 {
		t.Fatal("roundtrip")
	}
	if _, err := Decode([]byte{1, 2}); err == nil {
		t.Fatal("bad length accepted")
	}
}

func TestIdentify(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	ravi, meena, arjun := randVec(r), randVec(r), randVec(r)
	cands := []Candidate{
		{"ravi", [][]float32{near(r, ravi, 0.9), near(r, ravi, 0.85)}},
		{"meena", [][]float32{near(r, meena, 0.9)}},
		{"arjun", [][]float32{near(r, arjun, 0.9)}},
	}
	d := Identify([][]float32{near(r, ravi, 0.8)}, cands, DefaultMatch)
	if d.Result != "matched" || d.EmployeeID != "ravi" {
		t.Fatalf("expected ravi, got %+v", d)
	}
	stranger := Identify([][]float32{randVec(r)}, cands, DefaultMatch)
	if stranger.Result != "unknown" || stranger.EmployeeID != "" {
		t.Fatalf("stranger matched: %+v", stranger)
	}
	// Look-alikes: two employees both score high -> margin rule forces retry.
	twin := near(r, ravi, 0.75)
	cands = append(cands, Candidate{"twin", [][]float32{twin}})
	amb := Identify([][]float32{near(r, ravi, 0.95)}, cands, MatchPolicy{Accept: 0.55, Retry: 0.40, Margin: 0.2})
	if amb.Result != "retry" {
		t.Fatalf("ambiguous should retry: %+v", amb)
	}
}

func TestLivenessChallenge(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	me := randVec(r)
	f := func(yaw float64) Frame { return frame(near(r, me, 0.8), yaw) }

	ok := CheckLiveness([]Frame{f(0.02), f(0.1), f(0.38), f(0.2)}, "left", DefaultLiveness)
	if !ok.Passed {
		t.Fatalf("left turn should pass: %+v", ok)
	}
	wrong := CheckLiveness([]Frame{f(0.02), f(-0.4), f(0.0)}, "left", DefaultLiveness)
	if wrong.Passed || wrong.Reason != "turned_wrong_way" {
		t.Fatalf("wrong way: %+v", wrong)
	}
	// A photo tilted in front of the camera: yaw ratio barely changes.
	photo := CheckLiveness([]Frame{f(0.03), f(0.06), f(0.08), f(0.05)}, "right", DefaultLiveness)
	if photo.Passed || photo.Reason != "challenge_not_completed" {
		t.Fatalf("static face passed: %+v", photo)
	}
	seq := CheckLiveness([]Frame{f(0), f(0.35), f(0.05), f(-0.33)}, "left_right", DefaultLiveness)
	if !seq.Passed {
		t.Fatalf("sequence: %+v", seq)
	}
	outOfOrder := CheckLiveness([]Frame{f(0), f(-0.35), f(0.4)}, "left_right", DefaultLiveness)
	if outOfOrder.Passed {
		t.Fatal("out-of-order sequence passed")
	}
	swap := CheckLiveness([]Frame{f(0), f(0.1), frame(randVec(r), 0.4)}, "left", DefaultLiveness)
	if swap.Passed || swap.Reason != "face_changed" {
		t.Fatalf("person swap: %+v", swap)
	}
	multi := f(0)
	multi.Issues = []string{"multiple_faces"}
	if CheckLiveness([]Frame{multi, f(0.4), f(0)}, "left", DefaultLiveness).Passed {
		t.Fatal("multiple faces passed")
	}
	if CheckLiveness([]Frame{f(0.4), f(0.5), f(0.6)}, "left", DefaultLiveness).Reason != "not_frontal_at_start" {
		t.Fatal("must start frontal")
	}
}

func TestEnrolment(t *testing.T) {
	r := rand.New(rand.NewSource(4))
	me, other := randVec(r), randVec(r)
	shots := []Frame{frame(near(r, me, 0.9), 0), frame(near(r, me, 0.9), 0.05), frame(near(r, me, 0.9), -0.05), {OK: false, Error: "blurry"}}
	res := CheckEnrolment(shots, []Candidate{{"other", [][]float32{other}}}, DefaultEnrol)
	if !res.OK || len(res.Templates) != 3 {
		t.Fatalf("enrol: %+v", res)
	}
	dup := CheckEnrolment(shots, []Candidate{{"DG009", [][]float32{near(r, me, 0.9)}}}, DefaultEnrol)
	if dup.OK || dup.Reason != "face_already_enrolled" || dup.DuplicateOf != "DG009" {
		t.Fatalf("duplicate: %+v", dup)
	}
	mixed := CheckEnrolment([]Frame{frame(me, 0), frame(near(r, me, 0.9), 0), frame(other, 0)}, nil, DefaultEnrol)
	if mixed.OK || mixed.Reason != "photos_do_not_match_each_other" {
		t.Fatalf("mixed: %+v", mixed)
	}
	if CheckEnrolment(shots[:2], nil, DefaultEnrol).Reason != "not_enough_good_photos" {
		t.Fatal("min photos")
	}
}

func TestChallengeRandom(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		seen[NewChallenge()] = true
	}
	if len(seen) != len(Challenges) {
		t.Fatalf("challenges not all used: %v", seen)
	}
}

// A tilted print drifts the yaw ratio by up to ~0.24 through perspective; the
// turn is measured relative to the starting pose, so that drift isn't enough.
func TestTiltedPhotoDriftNotATurn(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	me := randVec(r)
	f := func(yaw float64) Frame { return frame(near(r, me, 0.85), yaw) }
	drift := CheckLiveness([]Frame{f(0.12), f(0.24), f(0.36), f(0.30)}, "left", DefaultLiveness)
	if drift.Passed {
		t.Fatalf("0.24 drift from a 0.12 start passed: %+v", drift)
	}
	real := CheckLiveness([]Frame{f(0.12), f(0.30), f(0.47)}, "left", DefaultLiveness)
	if !real.Passed {
		t.Fatalf("real turn from 0.12 start failed: %+v", real)
	}
}
