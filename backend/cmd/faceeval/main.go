// Command faceeval measures face attendance accuracy end to end against a
// running face service, using the same decision code the API uses. Run it on
// a pilot outlet's photos to calibrate face_accept / face_margin per tenant.
//
//	people/<person>/enrol*.jpg   3–5 enrolment shots per person
//	people/<person>/probe*.jpg   kiosk-condition shots of the same person
//	attacks/<seq>_<n>.jpg        frames of a spoof attempt (e.g. a tilted photo), in order
//
//	go run ./cmd/faceeval -people ./people -attacks ./attacks -url http://localhost:8090 -key $FACE_SERVICE_KEY
package main

import (
	"context"
	"encoding/base64"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/face"
)

func b64(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func main() {
	people := flag.String("people", "people", "folder of people/<id>/{enrol,probe}*.jpg")
	attacks := flag.String("attacks", "", "folder of attack frame sequences <seq>_<n>.jpg")
	url := flag.String("url", "http://localhost:8090", "face service URL")
	key := flag.String("key", os.Getenv("FACE_SERVICE_KEY"), "face service key")
	flag.Parse()
	c := face.NewClient(*url, *key)
	ctx := context.Background()

	dirs, _ := filepath.Glob(filepath.Join(*people, "*"))
	sort.Strings(dirs)
	var enrolled []face.Candidate
	probes := map[string][][]float32{}
	enrolFail := 0
	for _, d := range dirs {
		id := filepath.Base(d)
		shots, _ := filepath.Glob(filepath.Join(d, "enrol*.jpg"))
		var imgs []string
		for _, s := range shots {
			imgs = append(imgs, b64(s))
		}
		_, frames, err := c.Analyze(ctx, "enroll", imgs)
		if err != nil {
			panic(err)
		}
		res := face.CheckEnrolment(frames, enrolled, face.DefaultEnrol)
		if !res.OK {
			enrolFail++
			fmt.Printf("  enrol %-4s FAILED: %s %s\n", id, res.Reason, res.DuplicateOf)
			continue
		}
		enrolled = append(enrolled, face.Candidate{EmployeeID: id, Templates: res.Templates})
		ps, _ := filepath.Glob(filepath.Join(d, "probe*.jpg"))
		for _, p := range ps {
			_, fr, err := c.Analyze(ctx, "punch", []string{b64(p)})
			if err != nil {
				panic(err)
			}
			probes[id] = append(probes[id], face.ProbeEmbeddings(fr, 0.20)...)
		}
	}
	fmt.Printf("Enrolled %d/%d people\n", len(enrolled), len(dirs))

	// 1:N identification. Genuine: each probe against everyone.
	// Impostor: each probe against everyone except its own person (an unenrolled visitor).
	var correct, wrong, retry, unknown, imAccepted, imTotal int
	for id, ps := range probes {
		var others []face.Candidate
		for _, cd := range enrolled {
			if cd.EmployeeID != id {
				others = append(others, cd)
			}
		}
		for _, p := range ps {
			d := face.Identify([][]float32{p}, enrolled, face.DefaultMatch)
			switch {
			case d.Result == "matched" && d.EmployeeID == id:
				correct++
			case d.Result == "matched":
				wrong++
			case d.Result == "retry":
				retry++
			default:
				unknown++
			}
			imTotal++
			if face.Identify([][]float32{p}, others, face.DefaultMatch).Result == "matched" {
				imAccepted++
			}
			fmt.Printf("  probe %-4s -> %-8s %-4s best=%.3f second=%.3f\n", id, d.Result, d.EmployeeID, d.Best, d.Second)
		}
	}
	n := correct + wrong + retry + unknown
	fmt.Printf("\nGenuine probes: %d  correct=%d  wrong person=%d  retry=%d  unknown=%d\n", n, correct, wrong, retry, unknown)
	fmt.Printf("Unenrolled visitor probes accepted as someone: %d/%d\n", imAccepted, imTotal)

	if *attacks == "" {
		return
	}
	files, _ := filepath.Glob(filepath.Join(*attacks, "*.jpg"))
	sort.Strings(files)
	seqs := map[string][]string{}
	var order []string
	for _, f := range files {
		k := strings.SplitN(filepath.Base(f), "_", 2)[0]
		if _, ok := seqs[k]; !ok {
			order = append(order, k)
		}
		seqs[k] = append(seqs[k], b64(f))
	}
	blocked := 0
	for _, k := range order {
		_, frames, err := c.Analyze(ctx, "punch", seqs[k])
		if err != nil {
			panic(err)
		}
		worst := "passed"
		for _, ch := range face.Challenges {
			if r := face.CheckLiveness(frames, ch, face.DefaultLiveness); !r.Passed {
				worst = r.Reason
			} else {
				worst = "PASSED:" + ch
				break
			}
		}
		if !strings.HasPrefix(worst, "PASSED") {
			blocked++
		}
		var yaws []string
		for _, f := range frames {
			if f.Quality != nil {
				yaws = append(yaws, fmt.Sprintf("%.2f", f.Quality.Yaw))
			}
		}
		fmt.Printf("  attack %s yaw=[%s] -> %s\n", k, strings.Join(yaws, " "), worst)
	}
	fmt.Printf("Photo attacks blocked by liveness (for every challenge): %d/%d\n", blocked, len(order))
}
