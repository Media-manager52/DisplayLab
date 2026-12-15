// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func FuzzCleanName(f *testing.F) {
	for _, s := range []string{"iPhone", "  Jeanettes iPhone  ", "", "a\x00b", "evil\u202eenohpi", "zero\u200bwidth", strings.Repeat("x", 61), "\xff"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, in string) {
		out, err := cleanName(in)
		if err != nil {
			return
		}
		if out == "" || out != strings.TrimSpace(out) || utf8.RuneCountInString(out) > 60 || !utf8.ValidString(out) {
			t.Fatalf("cleanName(%q) = %q", in, out)
		}
		for _, r := range out {
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
				t.Fatalf("cleanName(%q) kept %U", in, r)
			}
		}
	})
}

func TestCleanNameRejectsDisguises(t *testing.T) {
	for _, s := range []string{"evil\u202eenohpi", "zero\u200bwidth", "tab\tname", "\xff"} {
		if _, err := cleanName(s); err == nil {
			t.Errorf("cleanName(%q) accepted", s)
		}
	}
	if got, err := cleanName("  "); err != nil || got != "Paired device" {
		t.Errorf("blank name: %q %v", got, err)
	}
}
