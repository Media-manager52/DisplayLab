// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/Media-manager52/DisplayLab/internal/model"
	"github.com/Media-manager52/DisplayLab/internal/testutil"
)

// phoneEnv runs the LAN handler over an in-memory network inside a synctest
// bubble, so minutes of virtual time pass instantly and deterministically.
type phoneEnv struct {
	*testEnv
	ln    *testutil.MemListener
	hs    *http.Server
	phone *client
}

const phoneHost = "lan.test"

func newPhoneEnv(t *testing.T) *phoneEnv {
	env := newEnv(t, 18710)
	ln := testutil.NewMemListener()
	h := env.srv.handler(listenerInfo{kind: kindLAN, insecure: true}, func(h string) bool { return h == phoneHost })
	hs := &http.Server{Handler: h}
	go hs.Serve(ln)
	t.Cleanup(func() { hs.Close(); ln.Close() })
	tr := &http.Transport{DialContext: ln.DialContext}
	t.Cleanup(tr.CloseIdleConnections)
	pe := &phoneEnv{testEnv: env, ln: ln, hs: hs}
	pe.phone = pairDevice(t, env, "http://"+phoneHost, tr)
	return pe
}

func (p *phoneEnv) dial(query string) *websocket.Conn {
	p.t.Helper()
	conn, _, err := websocket.Dial(context.Background(), "ws://"+phoneHost+"/api/v1/ws"+query,
		&websocket.DialOptions{HTTPClient: p.phone.http, HTTPHeader: http.Header{"Origin": {"http://" + phoneHost}}})
	if err != nil {
		p.t.Fatalf("dial: %v", err)
	}
	return conn
}

func (p *phoneEnv) measurementCount(id string) int {
	ms, err := p.store.Measurements(context.Background(), id)
	if err != nil {
		p.t.Fatal(err)
	}
	return len(ms)
}

func (p *phoneEnv) state(id string) model.Session {
	s, err := p.store.GetSession(context.Background(), id)
	if err != nil {
		p.t.Fatal(err)
	}
	return s
}

func (p *phoneEnv) waitState(id string, want model.SessionState) {
	p.t.Helper()
	for i := 0; i < 3600; i++ {
		if p.state(id).State == want {
			if _, active := p.engine.Active(); !active || want == model.StateRunning {
				return
			}
		}
		time.Sleep(time.Second)
	}
	p.t.Fatalf("session never reached %s (is %s)", want, p.state(id).State)
}

func (p *phoneEnv) checkComplete(id string) {
	p.t.Helper()
	s := p.state(id)
	ms, _ := p.store.Measurements(context.Background(), id)
	if len(ms) != len(s.Plan.Steps) {
		p.t.Fatalf("%d measurements for %d steps", len(ms), len(s.Plan.Steps))
	}
	seen := map[int]bool{}
	for _, m := range ms {
		if seen[m.StepIndex] || !m.Simulated {
			p.t.Fatalf("step %d duplicated or not marked simulated", m.StepIndex)
		}
		seen[m.StepIndex] = true
	}
}

func (p *phoneEnv) startSweep(points int) string {
	p.t.Helper()
	st, s := p.phone.do("POST", "/api/v1/sessions", map[string]any{
		"points": points, "start": true, "simulator": map[string]any{"profile": "realistic", "seed": 11},
	}, nil)
	if st != 201 || s["state"] != "running" {
		p.t.Fatalf("phone could not start a sweep: %d %v", st, s)
	}
	return s["id"].(string)
}

// Acceptance (0.1): a simulated 20-point sweep is controlled from a paired
// phone and can be paused and resumed without lost or duplicated steps.
func TestAcceptancePhoneControlsSweepWithPauseResume(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPhoneEnv(t)
		id := p.startSweep(20)
		for p.measurementCount(id) < 8 {
			time.Sleep(time.Second)
		}
		// A phone that opens the session mid-step sees the current step.
		if _, d := p.phone.do("GET", "/api/v1/sessions/"+id, nil, nil); d["live"] == nil || d["live"].(map[string]any)["step"] == nil {
			t.Fatalf("running session detail lacks the live step: %v", d["live"])
		}
		if st, body := p.phone.do("POST", "/api/v1/sessions/"+id+"/pause", nil, nil); st != 200 || body["state"] != "paused" {
			t.Fatalf("pause from phone: %d %v", st, body)
		}
		n := p.measurementCount(id)
		time.Sleep(2 * time.Minute)
		if p.measurementCount(id) != n {
			t.Fatal("measurements were added while paused")
		}
		if st, body := p.phone.do("POST", "/api/v1/sessions/"+id+"/resume", nil, nil); st != 200 || body["state"] != "running" {
			t.Fatalf("resume from phone: %d %v", st, body)
		}
		p.waitState(id, model.StateCompleted)
		p.checkComplete(id)
		st, detail := p.phone.do("GET", "/api/v1/sessions/"+id, nil, nil)
		report := detail["report"].(map[string]any)
		if st != 200 || report["reference"] == nil || report["simulated"] != true {
			t.Fatalf("report: %d %v", st, report)
		}
		if detail["live"] != nil {
			t.Fatalf("finished session still has live data: %v", detail["live"])
		}
	})
}

// Acceptance (0.1): losing the phone's connection for 60 seconds does not
// stop a running sweep, and on reconnecting the phone receives exactly the
// events it missed.
func TestAcceptancePhoneOffline60Seconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPhoneEnv(t)
		conn := p.dial("")
		var hello wsMessage
		if err := wsjson.Read(context.Background(), conn, &hello); err != nil || hello.Type != "hello" {
			t.Fatalf("hello: %v %+v", err, hello)
		}
		id := p.startSweep(20)

		var lastSeq uint64
		saved := 0
		for saved < 4 {
			m := readEvent(t, conn)
			lastSeq = m.Event.Seq
			if m.Event.Type == "measurement.saved" {
				saved++
			}
		}
		before := p.measurementCount(id)

		// The phone drops off the network: the connection dies without a
		// close handshake and the phone sends nothing for 60 seconds.
		conn.CloseNow()
		time.Sleep(60 * time.Second)

		during := p.measurementCount(id)
		if st := p.state(id); st.State != model.StateRunning && st.State != model.StateCompleted {
			t.Fatalf("sweep stopped while the phone was offline: %s (%s)", st.State, st.StateReason)
		}
		if during <= before {
			t.Fatalf("no progress while the phone was offline (%d → %d)", before, during)
		}

		conn = p.dial(fmt.Sprintf("?epoch=%s&since=%d", hello.Epoch, lastSeq))
		defer conn.CloseNow()
		var again wsMessage
		if err := wsjson.Read(context.Background(), conn, &again); err != nil || again.Resync || again.Epoch != hello.Epoch {
			t.Fatalf("reconnect hello: %v %+v", err, again)
		}
		next := lastSeq + 1
		missedSaves := 0
		for next <= again.Seq {
			m := readEvent(t, conn)
			if m.Event.Seq != next {
				t.Fatalf("replay gap: got seq %d, want %d", m.Event.Seq, next)
			}
			if m.Event.Type == "measurement.saved" {
				missedSaves++
			}
			next++
		}
		if missedSaves < during-before {
			t.Fatalf("replay delivered %d of %d missed measurements", missedSaves, during-before)
		}
		p.waitState(id, model.StateCompleted)
		p.checkComplete(id)
	})
}

// A reconnect from a different server epoch (or too far behind) is told to
// resynchronise instead of receiving a partial replay.
func TestReconnectAfterRestartRequestsResync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPhoneEnv(t)
		conn := p.dial("?epoch=stale&since=99")
		defer conn.CloseNow()
		var hello wsMessage
		if err := wsjson.Read(context.Background(), conn, &hello); err != nil || !hello.Resync {
			t.Fatalf("hello %+v %v", hello, err)
		}
	})
}

// readEvent returns the next event message, skipping keepalives.
func readEvent(t *testing.T, conn *websocket.Conn) wsMessage {
	t.Helper()
	for {
		var m wsMessage
		if err := wsjson.Read(context.Background(), conn, &m); err != nil {
			t.Fatal(err)
		}
		switch m.Type {
		case "keepalive":
			continue
		case "event":
			return m
		default:
			t.Fatalf("unexpected message %+v", m)
		}
	}
}
