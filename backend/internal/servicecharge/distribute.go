// Package servicecharge splits an outlet's monthly service-charge pool
// (collected at the Digitory POS) across staff by grade points × days present.
package servicecharge

import "sort"

type Member struct {
	EmployeeID  string
	Grade       string
	DaysPresent float64 // P = 1, HD = 0.5
}

type Allocation struct {
	EmployeeID  string  `json:"employee_id"`
	DaysPresent float64 `json:"days_present"`
	Points      float64 `json:"points"`
	Amount      int64   `json:"amount"` // paise
}

type Pool struct {
	Gross        int64 // paise
	RetentionBps int64 // house share (breakage, admin), basis points
	Method       string
	GradePoints  map[string]float64
	DefaultPoint float64 // for grades without a configured weight
}

// Distributable is the amount left for staff after house retention.
func (p Pool) Distributable() int64 { return p.Gross - p.Gross*p.RetentionBps/10000 }

// Distribute allocates the pool. Amounts sum exactly to Distributable();
// rounding residue (whole rupees) goes to the largest-remainder members.
func Distribute(p Pool, members []Member) []Allocation {
	total := p.Distributable()
	var allocs []Allocation
	var sumPts float64
	for _, m := range members {
		if m.DaysPresent <= 0 {
			continue
		}
		w := 1.0
		if p.Method == "points" {
			if v, ok := p.GradePoints[m.Grade]; ok {
				w = v
			} else if p.DefaultPoint > 0 {
				w = p.DefaultPoint
			}
		}
		pts := w * m.DaysPresent
		sumPts += pts
		allocs = append(allocs, Allocation{EmployeeID: m.EmployeeID, DaysPresent: m.DaysPresent, Points: pts})
	}
	if sumPts == 0 || total <= 0 {
		return allocs
	}
	type rem struct {
		i int
		r float64
	}
	var rems []rem
	var given int64
	for i := range allocs {
		exact := float64(total) * allocs[i].Points / sumPts / 100 // rupees
		whole := int64(exact)
		allocs[i].Amount = whole * 100
		given += allocs[i].Amount
		rems = append(rems, rem{i, exact - float64(whole)})
	}
	sort.SliceStable(rems, func(a, b int) bool { return rems[a].r > rems[b].r })
	left := total - given
	for k := 0; left >= 100 && len(rems) > 0; k = (k + 1) % len(rems) {
		allocs[rems[k].i].Amount += 100
		left -= 100
	}
	if left > 0 && len(allocs) > 0 { // sub-rupee paise
		allocs[rems[0].i].Amount += left
	}
	return allocs
}
