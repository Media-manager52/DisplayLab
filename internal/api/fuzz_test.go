// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Media-manager52/DisplayLab/internal/measurement"
)

// FuzzDecodeJSON feeds arbitrary bodies to the request decoder used by
// every endpoint. It must never panic, and must accept only a single valid
// JSON value without unknown fields, within the size limit.
func FuzzDecodeJSON(f *testing.F) {
	for _, seed := range []string{
		`{"name":"x","points":20,"windowPercent":10,"bitDepth":10,"simulator":{"profile":"fast","seed":1},"start":true}`,
		`{"enabled":true,"mode":"https-local-ca","address":"192.168.1.2","port":8711,"acknowledgeInsecure":false,"idleTimeout":"30m0s"}`,
		`{"code":"abc","name":"iPhone"}`,
		`{"token":"x"}{"token":"y"}`,
		`{"unknown":1}`,
		`[]`, `null`, `"x"`, `{"points":1e400}`, `{"idleTimeout":"-5h"}`, ``,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		check := func(dst any) {
			r := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			ok := decodeJSON(w, r, dst)
			if ok {
				if len(body) > maxBody {
					t.Fatalf("accepted a %d-byte body", len(body))
				}
				trimmed := bytes.TrimSpace(body)
				if !json.Valid(trimmed) || trimmed[0] != '{' {
					t.Fatalf("accepted %q, which is not a single JSON object", body)
				}
				return
			}
			if w.Code != http.StatusBadRequest && w.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("rejection with status %d", w.Code)
			}
			var e struct {
				Error struct{ Code, Message string } `json:"error"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil || e.Error.Code == "" {
				t.Fatalf("rejection without an error body: %q", w.Body.String())
			}
		}
		var create struct {
			measurement.GrayscaleRequest
			Start bool `json:"start"`
		}
		check(&create)
		var lan LANRequest
		check(&lan)
		var pair struct{ Code, Name string }
		check(&pair)
	})
}

func TestDecodeJSONLimits(t *testing.T) {
	big := append([]byte(`{"name":"`), bytes.Repeat([]byte("a"), maxBody)...)
	big = append(big, `"}`...)
	for _, c := range []struct {
		name, ct string
		body     []byte
		want     int
	}{
		{"too large", "application/json", big, http.StatusRequestEntityTooLarge},
		{"wrong content type", "text/plain", []byte(`{}`), http.StatusUnsupportedMediaType},
		{"trailing data", "application/json", []byte(`{} {}`), http.StatusBadRequest},
		{"unknown field", "application/json", []byte(`{"name":"x","admin":true}`), http.StatusBadRequest},
		{"null", "application/json", []byte(`null`), http.StatusBadRequest},
		{"array", "application/json", []byte(` [{}]`), http.StatusBadRequest},
		{"empty", "application/json", []byte(``), http.StatusBadRequest},
	} {
		r := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(c.body))
		r.Header.Set("Content-Type", c.ct)
		w := httptest.NewRecorder()
		var dst struct{ Name string }
		if decodeJSON(w, r, &dst) || w.Code != c.want {
			t.Errorf("%s: status %d, want %d", c.name, w.Code, c.want)
		}
	}
}
