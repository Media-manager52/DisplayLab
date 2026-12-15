// SPDX-License-Identifier: AGPL-3.0-only

package duration

import (
	"encoding/json"
	"testing"
)

func FuzzDurationJSON(f *testing.F) {
	for _, s := range []string{`"30m0s"`, `"1.5s"`, `"-2h"`, `""`, `5`, `"9999999999h"`, `null`, `"1h2m3.000000004s"`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		var d Duration
		if err := json.Unmarshal(b, &d); err != nil {
			return
		}
		out, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		var back Duration
		if err := json.Unmarshal(out, &back); err != nil || back != d {
			t.Fatalf("%s -> %s -> %v (%v)", b, out, back, err)
		}
	})
}
