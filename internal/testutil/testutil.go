// SPDX-License-Identifier: AGPL-3.0-only

// Package testutil holds helpers shared by DisplayLab tests.
package testutil

import (
	"math"
	"testing"
)

// Close fails the test unless got and want agree within
// max(atol, rtol·max(|got|, |want|)). The absolute tolerance covers values
// near zero, where a relative tolerance alone is meaningless.
func Close(t testing.TB, name string, got, want, rtol, atol float64) {
	t.Helper()
	if !Within(got, want, rtol, atol) {
		t.Errorf("%s: got %.17g, want %.17g (|Δ| = %.3g, rtol %g, atol %g)",
			name, got, want, math.Abs(got-want), rtol, atol)
	}
}

// Within reports whether got and want agree within the combined tolerance.
func Within(got, want, rtol, atol float64) bool {
	if math.IsNaN(got) || math.IsNaN(want) {
		return false
	}
	diff := math.Abs(got - want)
	limit := math.Max(atol, rtol*math.Max(math.Abs(got), math.Abs(want)))
	return diff <= limit
}
