// Package compliance holds India statutory payroll rules: the Code on Wages
// 50% wage rule, EPF/EPS/EDLI, ESI, state Professional Tax, Labour Welfare
// Fund and TDS on salary (Income-tax Act 2025, s.392).
//
// All money is int64 paise. All rule sets are effective-dated so a payroll
// month that straddles a notification (e.g. the EPF ceiling change on
// 17 Sep 2026) is computed per segment, as EPFO requires.
package compliance

import (
	"sort"
	"time"
)

// Rupees converts whole rupees to paise.
func Rupees(r int64) int64 { return r * 100 }

func date(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

// PFRules — Code on Social Security 2020, Chapter III / EPF Scheme 2026.
type PFRules struct {
	EffectiveFrom   time.Time
	WageCeiling     int64 // paise / month
	EmployeeRateBps int64 // 1200 = 12%
	EmployerRateBps int64 // 1200 total, of which EPS goes to pension
	EPSRateBps      int64 // 833
	EPSCeiling      int64
	EDLIRateBps     int64 // 50
	EDLICeiling     int64
	AdminRateBps    int64 // 50
}

// PFRuleHistory is ordered oldest -> newest.
//   - ₹15,000 ceiling: since 1 Sep 2014.
//   - ₹25,000 ceiling: Notification S.O. 5109(E), effective 17 Sep 2026.
var PFRuleHistory = []PFRules{
	{
		EffectiveFrom: date(2014, time.September, 1), WageCeiling: Rupees(15000),
		EmployeeRateBps: 1200, EmployerRateBps: 1200, EPSRateBps: 833, EPSCeiling: Rupees(15000),
		EDLIRateBps: 50, EDLICeiling: Rupees(15000), AdminRateBps: 50,
	},
	{
		EffectiveFrom: date(2026, time.September, 17), WageCeiling: Rupees(25000),
		EmployeeRateBps: 1200, EmployerRateBps: 1200, EPSRateBps: 833, EPSCeiling: Rupees(25000),
		EDLIRateBps: 50, EDLICeiling: Rupees(25000), AdminRateBps: 50,
	},
}

// ESIRules — ESIC rates in force since 1 Jul 2019.
type ESIRules struct {
	EffectiveFrom       time.Time
	WageCeiling         int64 // eligibility ceiling (gross monthly)
	PwDWageCeiling      int64
	EmployeeRateBps     int64 // 75
	EmployerRateBps     int64 // 325
	EmployeeExemptDaily int64 // average daily wage at/below which employee share is nil
}

var ESIRuleHistory = []ESIRules{
	{
		EffectiveFrom: date(2019, time.July, 1), WageCeiling: Rupees(21000), PwDWageCeiling: Rupees(25000),
		EmployeeRateBps: 75, EmployerRateBps: 325, EmployeeExemptDaily: Rupees(176),
	},
}

// Segment is a slice of a pay period during which one rule set applies.
type Segment[T any] struct {
	From, To time.Time // inclusive dates
	Days     int
	Rules    T
}

// segments splits [from,to] by the effective dates in history.
func segments[T any](history []T, eff func(T) time.Time, from, to time.Time) []Segment[T] {
	sort.SliceStable(history, func(i, j int) bool { return eff(history[i]).Before(eff(history[j])) })
	var out []Segment[T]
	for i, r := range history {
		start := eff(r)
		var end time.Time
		if i+1 < len(history) {
			end = eff(history[i+1]).AddDate(0, 0, -1)
		} else {
			end = date(9999, 1, 1)
		}
		s, e := maxT(start, from), minT(end, to)
		if !e.Before(s) {
			out = append(out, Segment[T]{From: s, To: e, Days: int(e.Sub(s).Hours()/24) + 1, Rules: r})
		}
	}
	return out
}

func PFSegments(from, to time.Time) []Segment[PFRules] {
	return segments(append([]PFRules(nil), PFRuleHistory...), func(r PFRules) time.Time { return r.EffectiveFrom }, from, to)
}

func ESIAt(d time.Time) ESIRules {
	cur := ESIRuleHistory[0]
	for _, r := range ESIRuleHistory {
		if !r.EffectiveFrom.After(d) {
			cur = r
		}
	}
	return cur
}

func maxT(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
func minT(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// pct applies basis points with round-half-up to the nearest rupee (EPF practice).
func pctRoundRupee(base, bps int64) int64 {
	p := base * bps / 10000 // paise, truncated
	return roundRupee(p)
}

func roundRupee(paise int64) int64 { return ((paise + 50) / 100) * 100 }

// ceilRupee rounds up to the next whole rupee (ESI practice).
func ceilRupee(paise int64) int64 {
	if paise%100 == 0 {
		return paise
	}
	return (paise/100 + 1) * 100
}
