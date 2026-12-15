// SPDX-License-Identifier: AGPL-3.0-only

package measurement

import (
	"testing"

	"github.com/Media-manager52/DisplayLab/internal/model"
)

func TestGrayscalePlanOrder(t *testing.T) {
	for _, points := range []int{10, 20} {
		steps, err := GrayscalePlan(points)
		if err != nil {
			t.Fatal(err)
		}
		if len(steps) != points+2 {
			t.Fatalf("%d points: %d steps", points, len(steps))
		}
		for i, s := range steps {
			if s.Index != i {
				t.Fatalf("step %d has index %d", i, s.Index)
			}
		}
		if steps[0].Level != 0 || steps[1].Level != 1 || steps[0].Role != model.RoleStep || steps[1].Role != model.RoleStep {
			t.Fatalf("black and white must come first: %+v", steps[:2])
		}
		seen := map[float64]bool{0: true, 1: true}
		for i := 2; i < len(steps)-1; i++ {
			s := steps[i]
			if s.Role != model.RoleStep || s.Level <= steps[i-1].Level && i > 2 || seen[s.Level] {
				t.Fatalf("step %d out of order or repeated: %+v", i, s)
			}
			seen[s.Level] = true
		}
		if len(seen) != points+1 {
			t.Fatalf("%d points: %d distinct levels", points, len(seen))
		}
		if last := steps[len(steps)-1]; last.Role != model.RoleDriftCheck || last.Level != 1 {
			t.Fatalf("last step must be the white drift check: %+v", last)
		}
	}
	if _, err := GrayscalePlan(7); err == nil {
		t.Fatal("7 points accepted")
	}
}

func TestStepName(t *testing.T) {
	for _, c := range []struct {
		step model.PlanStep
		want string
	}{
		{model.PlanStep{Role: model.RoleStep, Level: 0.55}, "The 55 % step"},
		{model.PlanStep{Role: model.RoleStep, Level: 1.0 / 3}, "The 33.3 % step"},
		{model.PlanStep{Role: model.RoleStep, Level: 0}, "The 0 % step"},
		{model.PlanStep{Role: model.RoleDriftCheck, Level: 1}, "The drift check"},
	} {
		if got := stepName(c.step); got != c.want {
			t.Errorf("stepName(%+v) = %q, want %q", c.step, got, c.want)
		}
	}
}
