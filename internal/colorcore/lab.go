// SPDX-License-Identifier: AGPL-3.0-only

package colorcore

import "math"

const (
	labEpsilon = 216.0 / 24389.0
	labKappa   = 24389.0 / 27.0
)

func labF(t float64) float64 {
	if t > labEpsilon {
		return math.Cbrt(t)
	}
	return (labKappa*t + 16) / 116
}

// XYZToLab converts c to CIE 1976 L*a*b* relative to the reference white.
// c and white must use the same scale; with white.Y = 1, c is normalised so
// that the reference white has luminance 1.
func XYZToLab(c, white XYZ) Lab {
	fx := labF(c.X / white.X)
	fy := labF(c.Y / white.Y)
	fz := labF(c.Z / white.Z)
	return Lab{L: 116*fy - 16, A: 500 * (fx - fy), B: 200 * (fy - fz)}
}

// DeltaE76 returns the CIE 1976 colour difference.
func DeltaE76(a, b Lab) float64 {
	dl, da, db := a.L-b.L, a.A-b.A, a.B-b.B
	return math.Sqrt(dl*dl + da*da + db*db)
}

const pow25To7 = 6103515625.0 // 25⁷

// DeltaE2000 returns the CIEDE2000 colour difference with kL = kC = kH = 1,
// following Sharma, Wu and Dalal (2005).
func DeltaE2000(lab1, lab2 Lab) float64 {
	c1 := math.Hypot(lab1.A, lab1.B)
	c2 := math.Hypot(lab2.A, lab2.B)
	cBar7 := math.Pow((c1+c2)/2, 7)
	g := 0.5 * (1 - math.Sqrt(cBar7/(cBar7+pow25To7)))

	a1p := (1 + g) * lab1.A
	a2p := (1 + g) * lab2.A
	c1p := math.Hypot(a1p, lab1.B)
	c2p := math.Hypot(a2p, lab2.B)
	h1p := hueDegrees(lab1.B, a1p)
	h2p := hueDegrees(lab2.B, a2p)

	dLp := lab2.L - lab1.L
	dCp := c2p - c1p
	cProd := c1p * c2p
	diff := h2p - h1p

	var dhp float64
	switch {
	case cProd == 0:
		dhp = 0
	case math.Abs(diff) <= 180:
		dhp = diff
	case diff > 180:
		dhp = diff - 360
	default:
		dhp = diff + 360
	}
	dHp := 2 * math.Sqrt(cProd) * math.Sin(degToRad(dhp/2))

	lBarP := (lab1.L + lab2.L) / 2
	cBarP := (c1p + c2p) / 2
	absDiff := math.Abs(h1p - h2p)
	sum := h1p + h2p

	var hBarP float64
	switch {
	case cProd == 0:
		hBarP = sum
	case absDiff <= 180:
		hBarP = sum / 2
	case sum < 360:
		hBarP = (sum + 360) / 2
	default:
		hBarP = (sum - 360) / 2
	}

	t := 1 - 0.17*math.Cos(degToRad(hBarP-30)) +
		0.24*math.Cos(degToRad(2*hBarP)) +
		0.32*math.Cos(degToRad(3*hBarP+6)) -
		0.20*math.Cos(degToRad(4*hBarP-63))
	dTheta := 30 * math.Exp(-((hBarP-275)/25)*((hBarP-275)/25))
	cBarP7 := math.Pow(cBarP, 7)
	rc := 2 * math.Sqrt(cBarP7/(cBarP7+pow25To7))
	lb2 := (lBarP - 50) * (lBarP - 50)
	sl := 1 + (0.015*lb2)/math.Sqrt(20+lb2)
	sc := 1 + 0.045*cBarP
	sh := 1 + 0.015*cBarP*t
	rt := -math.Sin(degToRad(2*dTheta)) * rc

	l := dLp / sl
	c := dCp / sc
	h := dHp / sh
	return math.Sqrt(l*l + c*c + h*h + rt*c*h)
}

// hueDegrees returns atan2(b, a) in degrees in [0, 360), with 0 for the
// achromatic case.
func hueDegrees(b, a float64) float64 {
	if a == 0 && b == 0 {
		return 0
	}
	h := math.Mod(math.Atan2(b, a)*180/math.Pi, 360)
	if h < 0 {
		h += 360
	}
	return h
}

func degToRad(d float64) float64 { return d * math.Pi / 180 }
