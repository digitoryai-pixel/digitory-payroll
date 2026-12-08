// Package face holds the decision logic for in-house face attendance:
// template encoding, 1:N identification with a margin rule, enrolment checks
// and the active liveness challenge (random head-turn sequence).
//
// Pure functions — the embeddings come from the face service (OpenCV YuNet +
// SFace) and templates are stored per tenant under row-level security.
package face

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"math"
	"math/big"
	"sort"
)

const Dim = 128

// ---------------------------------------------------------------------------
// Templates
// ---------------------------------------------------------------------------

func Encode(e []float32) []byte {
	b := make([]byte, 4*len(e))
	for i, v := range e {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(v))
	}
	return b
}

func Decode(b []byte) ([]float32, error) {
	if len(b) != 4*Dim {
		return nil, errors.New("face: bad template length")
	}
	e := make([]float32, Dim)
	for i := range e {
		e[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return e, nil
}

// Cosine similarity of two L2-normalised embeddings.
func Cosine(a, b []float32) float64 {
	var s float64
	for i := range a {
		s += float64(a[i]) * float64(b[i])
	}
	return s
}

// ---------------------------------------------------------------------------
// Frames returned by the face service
// ---------------------------------------------------------------------------

type Quality struct {
	FacePx     int     `json:"face_px"`
	DetScore   float64 `json:"det_score"`
	Blur       float64 `json:"blur"`
	Brightness float64 `json:"brightness"`
	Yaw        float64 `json:"yaw"` // >0: subject turned to their left (unmirrored image)
	Roll       float64 `json:"roll"`
}

type Frame struct {
	OK        bool      `json:"ok"`
	Faces     int       `json:"faces"`
	Error     string    `json:"error"`
	Issues    []string  `json:"issues"`
	Quality   *Quality  `json:"quality"`
	Embedding []float32 `json:"embedding"`
}

func (f Frame) has(issue string) bool {
	for _, i := range f.Issues {
		if i == issue {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Liveness: random head-turn challenge
//
// Yaw is the nose's offset from the eye midpoint along the eye line, divided
// by the eye distance. On a flat photo the nose and eyes lie in one plane, so
// tilting the photo moves the ratio only through perspective: in our tests a
// tilted print shifted it by at most 0.24 (mean 0.05). A real head turn of
// ~30 degrees shifts it by 0.3+. So the turn must change yaw by >= 0.30
// RELATIVE to the person's own starting pose.
//
// The random challenge (left, right or a two-step sequence) with a single-use
// 90 s nonce defeats pre-recorded clips 3 times in 4 at the first try, and
// every attempt is logged. A replayed video that happens to match is the
// residual risk; add a passive anti-spoof model or IR-camera kiosks where that
// matters.
// ---------------------------------------------------------------------------

var Challenges = []string{"left", "right", "left_right", "right_left"}

func NewChallenge() string {
	n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(Challenges))))
	return Challenges[n.Int64()]
}

type LivenessPolicy struct {
	FrontalMaxYaw  float64 // |yaw| for a frontal frame
	TurnMinYaw     float64 // yaw change from the starting pose that counts as a turn
	MinFrames      int
	SameFaceMinCos float64 // every frame must look like the frontal frame
}

var DefaultLiveness = LivenessPolicy{FrontalMaxYaw: 0.15, TurnMinYaw: 0.30, MinFrames: 3, SameFaceMinCos: 0.30}

type LivenessResult struct {
	Passed    bool      `json:"passed"`
	Reason    string    `json:"reason,omitempty"`
	Yaws      []float64 `json:"yaws"`
	Challenge string    `json:"challenge"`
}

// CheckLiveness verifies frames (in capture order) performed the challenge.
func CheckLiveness(frames []Frame, challenge string, p LivenessPolicy) LivenessResult {
	res := LivenessResult{Challenge: challenge}
	var good []Frame
	for _, f := range frames {
		if f.OK && f.Quality != nil && len(f.Embedding) == Dim {
			if f.has("multiple_faces") {
				res.Reason = "multiple_faces"
				return res
			}
			good = append(good, f)
			res.Yaws = append(res.Yaws, f.Quality.Yaw)
		}
	}
	if len(good) < p.MinFrames {
		res.Reason = "not_enough_frames"
		return res
	}
	// Must start facing the camera (first or second frame).
	start := -1
	for i := 0; i < len(good) && i < 2; i++ {
		if math.Abs(good[i].Quality.Yaw) <= p.FrontalMaxYaw {
			start = i
			break
		}
	}
	if start < 0 {
		res.Reason = "not_frontal_at_start"
		return res
	}
	for _, f := range good {
		if Cosine(f.Embedding, good[start].Embedding) < p.SameFaceMinCos {
			res.Reason = "face_changed"
			return res
		}
	}
	var want []int // +1 = left, -1 = right
	switch challenge {
	case "left":
		want = []int{1}
	case "right":
		want = []int{-1}
	case "left_right":
		want = []int{1, -1}
	case "right_left":
		want = []int{-1, 1}
	default:
		res.Reason = "unknown_challenge"
		return res
	}
	k := 0
	y0 := good[start].Quality.Yaw
	for _, f := range good[start+1:] {
		if k == len(want) {
			break
		}
		y := (f.Quality.Yaw - y0) * float64(want[k])
		if y >= p.TurnMinYaw {
			k++
		} else if -y >= p.TurnMinYaw {
			res.Reason = "turned_wrong_way"
			return res
		}
	}
	if k < len(want) {
		res.Reason = "challenge_not_completed"
		return res
	}
	res.Passed = true
	return res
}

// ---------------------------------------------------------------------------
// Identification (1:N within an outlet, falling back to the whole tenant)
// ---------------------------------------------------------------------------

type MatchPolicy struct {
	Accept float64 // best score needed to punch
	Retry  float64 // between Retry and Accept: ask to try again
	Margin float64 // best must beat the next person by this much
}

// Calibrated with cmd/faceeval on synthetic faces under kiosk-like distortion
// (dim light, blur, JPEG, rotation): look-alike impostors reached 0.56, genuine
// probes against 3 enrolled templates scored 0.70–0.96. Re-tune per tenant
// from face_attempts once a pilot outlet is live (tenant settings
// face_accept / face_retry / face_margin).
var DefaultMatch = MatchPolicy{Accept: 0.62, Retry: 0.45, Margin: 0.10}

type Candidate struct {
	EmployeeID string
	Templates  [][]float32
}

type Decision struct {
	Result      string  `json:"result"` // matched | retry | unknown
	EmployeeID  string  `json:"employee_id,omitempty"`
	Best        float64 `json:"best_score"`
	Second      float64 `json:"second_score"`
	SecondEmpID string  `json:"-"`
}

// ProbeEmbeddings returns the near-frontal embeddings to match on.
func ProbeEmbeddings(frames []Frame, maxYaw float64) [][]float32 {
	var out [][]float32
	for _, f := range frames {
		if f.OK && f.Quality != nil && len(f.Embedding) == Dim && math.Abs(f.Quality.Yaw) <= maxYaw {
			out = append(out, f.Embedding)
		}
	}
	return out
}

func Identify(probes [][]float32, cands []Candidate, p MatchPolicy) Decision {
	type sc struct {
		id string
		s  float64
	}
	var scores []sc
	for _, c := range cands {
		best := -1.0
		for _, t := range c.Templates {
			for _, pr := range probes {
				if s := Cosine(pr, t); s > best {
					best = s
				}
			}
		}
		if best > -1 {
			scores = append(scores, sc{c.EmployeeID, best})
		}
	}
	if len(scores) == 0 || len(probes) == 0 {
		return Decision{Result: "unknown"}
	}
	sort.Slice(scores, func(i, j int) bool { return scores[i].s > scores[j].s })
	d := Decision{Best: round3(scores[0].s), EmployeeID: scores[0].id}
	if len(scores) > 1 {
		d.Second, d.SecondEmpID = round3(scores[1].s), scores[1].id
	}
	switch {
	case scores[0].s >= p.Accept && scores[0].s-d.Second >= p.Margin:
		d.Result = "matched"
	case scores[0].s >= p.Retry:
		d.Result = "retry"
		d.EmployeeID = ""
	default:
		d.Result = "unknown"
		d.EmployeeID = ""
	}
	return d
}

func round3(f float64) float64 { return math.Round(f*1000) / 1000 }

// ---------------------------------------------------------------------------
// Enrolment
// ---------------------------------------------------------------------------

type EnrolPolicy struct {
	MinGood      int
	SelfMinCos   float64 // enrolment shots must agree with each other
	DuplicateCos float64 // another employee this similar = same person enrolled twice
}

var DefaultEnrol = EnrolPolicy{MinGood: 3, SelfMinCos: 0.55, DuplicateCos: 0.60}

type EnrolResult struct {
	OK          bool        `json:"ok"`
	Reason      string      `json:"reason,omitempty"`
	Good        int         `json:"good_frames"`
	Templates   [][]float32 `json:"-"`
	DuplicateOf string      `json:"duplicate_of,omitempty"`
}

// CheckEnrolment keeps the good frames, checks they are the same person and
// that this face isn't already enrolled under another employee (stops one
// person holding two employee records — a classic buddy-punching setup).
func CheckEnrolment(frames []Frame, others []Candidate, p EnrolPolicy) EnrolResult {
	var good [][]float32
	for _, f := range frames {
		if f.OK && len(f.Embedding) == Dim {
			good = append(good, f.Embedding)
		}
	}
	r := EnrolResult{Good: len(good)}
	if len(good) < p.MinGood {
		r.Reason = "not_enough_good_photos"
		return r
	}
	for i := range good {
		for j := i + 1; j < len(good); j++ {
			if Cosine(good[i], good[j]) < p.SelfMinCos {
				r.Reason = "photos_do_not_match_each_other"
				return r
			}
		}
	}
	d := Identify(good, others, MatchPolicy{Accept: p.DuplicateCos, Retry: p.DuplicateCos, Margin: 0})
	if d.Result == "matched" {
		r.Reason = "face_already_enrolled"
		r.DuplicateOf = d.EmployeeID
		return r
	}
	if len(good) > 5 {
		good = good[:5]
	}
	r.OK, r.Templates = true, good
	return r
}
