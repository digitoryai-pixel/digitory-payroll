package servicecharge

import "testing"

func TestDistributeByPoints(t *testing.T) {
	p := Pool{Gross: 10000000, RetentionBps: 1000, Method: "points", // ₹1,00,000 gross, 10% retained
		GradePoints: map[string]float64{"captain": 1.5, "steward": 1.0, "kitchen": 1.0}}
	allocs := Distribute(p, []Member{
		{"cap", "captain", 30}, {"stw", "steward", 30}, {"kit", "kitchen", 15}, {"abs", "steward", 0},
	})
	if len(allocs) != 3 {
		t.Fatalf("absent member included: %d", len(allocs))
	}
	var sum int64
	for _, a := range allocs {
		sum += a.Amount
	}
	if sum != 9000000 {
		t.Fatalf("sum %d", sum)
	}
	// points 45 / 30 / 15 of 90 -> 45,000 / 30,000 / 15,000
	if allocs[0].Amount != 4500000 || allocs[2].Amount != 1500000 {
		t.Fatalf("%+v", allocs)
	}
}

func TestDistributeRoundingResidue(t *testing.T) {
	p := Pool{Gross: 100000, Method: "equal_per_day"} // ₹1,000 across 3 equal people
	allocs := Distribute(p, []Member{{"a", "", 1}, {"b", "", 1}, {"c", "", 1}})
	var sum int64
	for _, a := range allocs {
		sum += a.Amount
	}
	if sum != 100000 {
		t.Fatalf("residue lost: %d", sum)
	}
}
