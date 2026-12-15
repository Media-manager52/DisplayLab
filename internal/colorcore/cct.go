// SPDX-License-Identifier: AGPL-3.0-only

package colorcore

import (
	"math"
	"sort"
	"sync"
)

// Ohno (2013) correlated colour temperature, implemented to match
// colour-science 0.4.7 (colour.temperature.uv_to_CCT_Ohno2013) with its
// defaults: CIE 1931 2° CMFs at 360-780 nm / 1 nm, a Planckian table from
// 1000 K to 100000 K and a spacing multiplier of 1.001.
const (
	ohnoStartK  = 1000.0
	ohnoEndK    = 100000.0
	ohnoSpacing = 1.001

	planckC1 = 3.741771e-16 // W·m², CIE value used by colour-science
	planckC2 = 1.4388e-2    // m·K, ITS-90 value used in colorimetry
)

type planckEntry struct{ t, u, v float64 }

var (
	planckTableOnce sync.Once
	planckTable     []planckEntry
)

// planckUV1960 returns the CIE 1960 uv chromaticity of a Planckian radiator
// at temperature t (kelvin) for the CIE 1931 2° observer.
func planckUV1960(t float64) UV {
	var x, y, z float64
	for i, cmf := range cie1931CMF {
		l := float64(cie1931StartNM+i) * 1e-9
		p := ((planckC1 * math.Pow(l, -5)) / math.Pi) / math.Expm1(planckC2/(l*t)) * 1e-9
		x += p * cmf[0]
		y += p * cmf[1]
		z += p * cmf[2]
	}
	u := 2.0 / 3.0 * x
	w := 0.5 * (-x + 3*y + z)
	s := u + y + w
	return UV{u / s, y / s}
}

func buildPlanckTable() {
	ts := []float64{ohnoStartK, ohnoStartK + 1}
	next := ohnoStartK + 1
	spacing := ohnoSpacing
	for {
		next *= spacing
		if next >= ohnoEndK {
			break
		}
		ts = append(ts, next)
		// Slightly decrease the step size for higher CCT (as colour-science).
		d := (next - ohnoStartK) / (ohnoEndK - ohnoStartK)
		d = math.Min(math.Max(d, 0), 1)
		spacing = ohnoSpacing*(1-d) + (1+(ohnoSpacing-1)/10)*d
	}
	ts = append(ts, ohnoEndK-1, ohnoEndK)
	table := make([]planckEntry, len(ts))
	for i, t := range ts {
		uv := planckUV1960(t)
		table[i] = planckEntry{t: t, u: uv.U, v: uv.V}
	}
	planckTable = table
}

// CCTResult holds a correlated colour temperature and the signed distance
// from the Planckian locus in the CIE 1960 diagram.
type CCTResult struct {
	CCT float64 // kelvin
	Duv float64 // positive above the locus (green), negative below (magenta)
	// InRange is false when the nearest table entry lies on the 1000 K or
	// 100000 K bound, where the result is unreliable.
	InRange bool
}

// CCTOhno2013 computes CCT and Duv from CIE 1960 uv coordinates.
func CCTOhno2013(uv UV) CCTResult {
	planckTableOnce.Do(buildPlanckTable)
	table := planckTable

	dist := func(e planckEntry) float64 { return math.Hypot(e.u-uv.U, e.v-uv.V) }
	index := 0
	best := dist(table[0])
	for i := 1; i < len(table); i++ {
		if d := dist(table[i]); d < best {
			best, index = d, i
		}
	}
	inRange := true
	if index == 0 {
		index, inRange = 1, false
	} else if index == len(table)-1 {
		index, inRange = len(table)-2, false
	}

	p, c, n := table[index-1], table[index], table[index+1]
	dip, di, din := dist(p), dist(c), dist(n)

	// Triangular solution.
	l := math.Hypot(n.u-p.u, n.v-p.v)
	x := (dip*dip - din*din + l*l) / (2 * l)
	tT := p.t + (n.t-p.t)*(x/l)
	vtx := p.v + (n.v-p.v)*(x/l)
	sign := signum(uv.V - vtx)
	duvT := math.Pow(dip*dip-x*x, 0.5) * sign

	if math.Abs(duvT) < 0.002 {
		return CCTResult{CCT: tT, Duv: duvT, InRange: inRange}
	}

	// Parabolic solution.
	xx := (n.t - c.t) * (p.t - n.t) * (c.t - p.t)
	a := (p.t*(din-di) + c.t*(dip-din) + n.t*(di-dip)) / xx
	b := -(p.t*p.t*(din-di) + c.t*c.t*(dip-din) + n.t*n.t*(di-dip)) / xx
	cc := -(dip*(n.t-c.t)*c.t*n.t + di*(p.t-n.t)*p.t*n.t + din*(c.t-p.t)*p.t*c.t) / xx
	tP := -b / (2 * a)
	duvP := (a*tP*tP + b*tP + cc) * sign
	return CCTResult{CCT: tP, Duv: duvP, InRange: inRange}
}

func signum(v float64) float64 {
	switch {
	case v > 0:
		return 1
	case v < 0:
		return -1
	default:
		return 0
	}
}

// planckTableLen exposes the table size to tests.
func planckTableLen() int {
	planckTableOnce.Do(buildPlanckTable)
	return len(planckTable)
}

// planckTableSorted reports whether table temperatures increase strictly.
func planckTableSorted() bool {
	planckTableOnce.Do(buildPlanckTable)
	return sort.SliceIsSorted(planckTable, func(i, j int) bool { return planckTable[i].t < planckTable[j].t })
}
