// SPDX-License-Identifier: AGPL-3.0-only

package device

import (
	"math"
	"testing"
)

func FuzzNewGreyPattern(f *testing.F) {
	f.Add(0.5, 10, 10.0)
	f.Add(0.0, 8, 100.0)
	f.Add(1.0, 12, 1.0)
	f.Add(math.NaN(), 10, 10.0)
	f.Add(1.0000001, 10, 10.0)
	f.Fuzz(func(t *testing.T, level float64, bits int, window float64) {
		p, err := NewGreyPattern(1, level, bits, window)
		if err != nil {
			return
		}
		maxCode := 1<<bits - 1
		for _, c := range p.Code {
			if c < 0 || c > maxCode {
				t.Fatalf("code %d outside [0, %d]", c, maxCode)
			}
		}
		s := p.Signal()
		for _, v := range s {
			if !(v >= 0 && v <= 1) || math.Abs(v-level) > 0.5/float64(maxCode)+1e-15 {
				t.Fatalf("level %v at %d bits quantised to %v", level, bits, v)
			}
		}
	})
}
