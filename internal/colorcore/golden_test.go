// SPDX-License-Identifier: AGPL-3.0-only

package colorcore

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/Media-manager52/DisplayLab/internal/testutil"
)

type goldenColorcore struct {
	Generator    string `json:"generator"`
	Chromaticity []struct {
		XYZ    [3]float64 `json:"XYZ"`
		XY     [2]float64 `json:"xy"`
		UV1976 [2]float64 `json:"uv_1976"`
		UV1960 [2]float64 `json:"uv_1960"`
	} `json:"chromaticity"`
	XYYToXYZ []struct {
		XYY [3]float64 `json:"xyY"`
		XYZ [3]float64 `json:"XYZ"`
	} `json:"xyY_to_XYZ"`
	Lab []struct {
		XYZ      [3]float64 `json:"XYZ"`
		WhiteXYZ [3]float64 `json:"white_XYZ"`
		Lab      [3]float64 `json:"Lab"`
	} `json:"lab"`
	DeltaE []struct {
		Lab1   [3]float64 `json:"Lab1"`
		Lab2   [3]float64 `json:"Lab2"`
		DE76   float64    `json:"dE76"`
		DE2000 float64    `json:"dE2000"`
	} `json:"delta_e"`
	CCT []struct {
		UV1960 [2]float64 `json:"uv_1960"`
		CCT    float64    `json:"CCT"`
		Duv    float64    `json:"Duv"`
	} `json:"cct_ohno2013"`
	BT1886Raw []map[string]float64 `json:"bt1886"`
	PQ        []struct {
		N        float64 `json:"N"`
		L        float64 `json:"L"`
		C        float64 `json:"C"`
		NInverse float64 `json:"N_inverse"`
	} `json:"pq"`
	ICtCp []struct {
		RGB1   [3]float64 `json:"RGB1"`
		RGB2   [3]float64 `json:"RGB2"`
		ICtCp1 [3]float64 `json:"ICtCp1"`
		ICtCp2 [3]float64 `json:"ICtCp2"`
		DEITP  float64    `json:"dEITP"`
	} `json:"ictcp"`
	NPM []struct {
		Name       string     `json:"name"`
		Primaries  [6]float64 `json:"primaries"`
		WhiteXY    [2]float64 `json:"white_xy"`
		NPM        [9]float64 `json:"NPM"`
		NPMInverse [9]float64 `json:"NPM_inverse"`
	} `json:"npm"`
}

func loadGolden(t *testing.T) goldenColorcore {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "golden", "colorcore.json"))
	if err != nil {
		t.Fatalf("read golden data: %v", err)
	}
	var g goldenColorcore
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatalf("decode golden data: %v", err)
	}
	return g
}

// Tolerances, documented in docs/testing.md.
const (
	rtol      = 1e-6
	atolChrom = 1e-12 // chromaticity coordinates and matrix entries
	atolLab   = 1e-9  // L*a*b* components and colour differences
	atolCCT   = 0.1   // kelvin, identical calculation method
	atolDuv   = 1e-9
	atolLum   = 1e-9 // cd/m² near black
	atolPQ    = 1e-12
	atolITP   = 1e-6 // ΔE ITP is scaled by 720
)

func TestGoldenChromaticity(t *testing.T) {
	g := loadGolden(t)
	if len(g.Chromaticity) == 0 {
		t.Fatal("no cases")
	}
	for i, c := range g.Chromaticity {
		xy, ok := XYZToXY(XYZ{c.XYZ[0], c.XYZ[1], c.XYZ[2]})
		if !ok {
			t.Fatalf("case %d: chromaticity undefined", i)
		}
		testutil.Close(t, "x", xy.X, c.XY[0], rtol, atolChrom)
		testutil.Close(t, "y", xy.Y, c.XY[1], rtol, atolChrom)
		up := XYToUVPrime(xy)
		testutil.Close(t, "u′", up.U, c.UV1976[0], rtol, atolChrom)
		testutil.Close(t, "v′", up.V, c.UV1976[1], rtol, atolChrom)
		u := XYToUV1960(xy)
		testutil.Close(t, "u", u.U, c.UV1960[0], rtol, atolChrom)
		testutil.Close(t, "v", u.V, c.UV1960[1], rtol, atolChrom)
	}
	for _, c := range g.XYYToXYZ {
		got, ok := XYYToXYZ(XY{c.XYY[0], c.XYY[1]}, c.XYY[2])
		if !ok {
			t.Fatal("xyY conversion failed")
		}
		testutil.Close(t, "X", got.X, c.XYZ[0], rtol, atolLum)
		testutil.Close(t, "Y", got.Y, c.XYZ[1], rtol, atolLum)
		testutil.Close(t, "Z", got.Z, c.XYZ[2], rtol, atolLum)
	}
}

func TestGoldenLabAndDeltaE(t *testing.T) {
	g := loadGolden(t)
	for _, c := range g.Lab {
		got := XYZToLab(XYZ{c.XYZ[0], c.XYZ[1], c.XYZ[2]}, XYZ{c.WhiteXYZ[0], c.WhiteXYZ[1], c.WhiteXYZ[2]})
		testutil.Close(t, "L*", got.L, c.Lab[0], rtol, atolLab)
		testutil.Close(t, "a*", got.A, c.Lab[1], rtol, atolLab)
		testutil.Close(t, "b*", got.B, c.Lab[2], rtol, atolLab)
	}
	for _, c := range g.DeltaE {
		a := Lab{c.Lab1[0], c.Lab1[1], c.Lab1[2]}
		b := Lab{c.Lab2[0], c.Lab2[1], c.Lab2[2]}
		testutil.Close(t, "ΔE76", DeltaE76(a, b), c.DE76, rtol, atolLab)
		testutil.Close(t, "ΔE2000", DeltaE2000(a, b), c.DE2000, rtol, atolLab)
	}
}

func TestGoldenCCTOhno2013(t *testing.T) {
	g := loadGolden(t)
	if len(g.CCT) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range g.CCT {
		got := CCTOhno2013(UV{c.UV1960[0], c.UV1960[1]})
		if !got.InRange {
			t.Fatalf("uv %v reported out of range", c.UV1960)
		}
		testutil.Close(t, "CCT", got.CCT, c.CCT, 0, atolCCT)
		testutil.Close(t, "Duv", got.Duv, c.Duv, rtol, atolDuv)
	}
}

func TestGoldenTransferFunctions(t *testing.T) {
	g := loadGolden(t)
	if len(g.BT1886Raw) == 0 {
		t.Fatal("no BT.1886 cases")
	}
	for _, c := range g.BT1886Raw {
		e := BT1886{LB: c["L_B"], LW: c["L_W"]}
		testutil.Close(t, "BT.1886 L", e.Luminance(c["V"]), c["L"], rtol, atolLum)
		testutil.Close(t, "BT.1886 V", e.Signal(c["L"]), c["V_inverse"], rtol, atolLum)
	}
	for _, c := range g.PQ {
		testutil.Close(t, "PQ EOTF", PQEOTF(c.N), c.L, rtol, atolLum)
		testutil.Close(t, "PQ inverse", PQInverseEOTF(c.C), c.NInverse, rtol, atolPQ)
	}
}

func TestGoldenICtCp(t *testing.T) {
	g := loadGolden(t)
	for _, c := range g.ICtCp {
		a := BT2020ToICtCp(Vec3(c.RGB1))
		b := BT2020ToICtCp(Vec3(c.RGB2))
		for k, pair := range [][2]float64{{a.I, c.ICtCp1[0]}, {a.Ct, c.ICtCp1[1]}, {a.Cp, c.ICtCp1[2]}, {b.I, c.ICtCp2[0]}, {b.Ct, c.ICtCp2[1]}, {b.Cp, c.ICtCp2[2]}} {
			testutil.Close(t, "ICtCp["+string(rune('0'+k))+"]", pair[0], pair[1], rtol, atolPQ)
		}
		testutil.Close(t, "ΔE ITP", DeltaEITP(a, b), c.DEITP, rtol, atolITP)
	}
}

func TestGoldenNormalizedPrimaryMatrix(t *testing.T) {
	g := loadGolden(t)
	for _, c := range g.NPM {
		p := Primaries{XY{c.Primaries[0], c.Primaries[1]}, XY{c.Primaries[2], c.Primaries[3]}, XY{c.Primaries[4], c.Primaries[5]}}
		m, err := NormalizedPrimaryMatrix(p, XY{c.WhiteXY[0], c.WhiteXY[1]})
		if err != nil {
			t.Fatal(err)
		}
		inv, err := m.Inverse()
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 9; i++ {
			testutil.Close(t, c.Name+" NPM", m[i/3][i%3], c.NPM[i], rtol, atolChrom)
			testutil.Close(t, c.Name+" NPM⁻¹", inv[i/3][i%3], c.NPMInverse[i], rtol, atolChrom)
		}
	}
}

func TestUndefinedChromaticity(t *testing.T) {
	for _, c := range []XYZ{{}, {0, 0, 0}, {-1, 0, 0}, {math.NaN(), 1, 1}, {math.Inf(1), 1, 1}} {
		if _, ok := XYZToXY(c); ok {
			t.Errorf("XYZToXY(%v) reported defined chromaticity", c)
		}
	}
	if _, ok := XYYToXYZ(XY{0.3, 0}, 10); ok {
		t.Error("XYYToXYZ with y=0 reported success")
	}
}

func TestPlanckTable(t *testing.T) {
	if n := planckTableLen(); n < 1000 {
		t.Fatalf("planckian table unexpectedly small: %d", n)
	}
	if !planckTableSorted() {
		t.Fatal("planckian table temperatures are not increasing")
	}
	// D65 sits close to 6504 K with a small positive Duv.
	r := CCTOhno2013(XYToUV1960(D65))
	if math.Abs(r.CCT-6504) > 2 || r.Duv <= 0 || r.Duv > 0.01 {
		t.Fatalf("unexpected D65 CCT: %+v", r)
	}
}

func TestOutOfRangeCCT(t *testing.T) {
	// A deep red chromaticity is nearest the 1000 K bound.
	r := CCTOhno2013(XYToUV1960(XY{0.70, 0.29}))
	if r.InRange {
		t.Fatalf("expected out-of-range flag, got %+v", r)
	}
}

func TestMatrixConditionNumber(t *testing.T) {
	c, err := BT709ToXYZ.ConditionNumber()
	if err != nil || c < 1 || c > 100 {
		t.Fatalf("unexpected condition number %v (%v)", c, err)
	}
	if _, err := (Mat3{}).ConditionNumber(); err == nil {
		t.Fatal("singular matrix should report an error")
	}
}
