// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/Media-manager52/DisplayLab/internal/auth"
	"github.com/Media-manager52/DisplayLab/internal/events"
)

// Close codes sent to clients.
const (
	closeResync = 4000 // fell behind; reload state and reconnect
)

const (
	wsWriteTimeout = 10 * time.Second
	// wsPingInterval paces WebSocket pings (the server notices dead clients)
	// and "keepalive" messages (clients notice a dead connection, which
	// browsers do not report for pings).
	wsPingInterval = 15 * time.Second
	// wsCloseGrace bounds the wait for a client to answer a close frame.
	wsCloseGrace = time.Second
)

// adminOnlyEvents are not sent to paired devices: they describe the LAN
// listener and other devices, which only the desktop manages.
var adminOnlyEvents = map[string]bool{
	"lan.updated":    true,
	"device.paired":  true,
	"device.revoked": true,
}

type wsConn struct {
	conn      *websocket.Conn
	kind      listenerKind
	principal string
	cancel    context.CancelFunc // stops the connection's handler at once

	mu     sync.Mutex
	killed bool
	code   websocket.StatusCode
	reason string
}

// kill ends the connection without waiting: its handler stops sending at
// once and then closes the socket with code and reason.
func (c *wsConn) kill(code websocket.StatusCode, reason string) {
	c.mu.Lock()
	if !c.killed {
		c.killed, c.code, c.reason = true, code, reason
	}
	c.mu.Unlock()
	c.cancel()
}

func (c *wsConn) closeStatus() (websocket.StatusCode, string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.code, c.reason, c.killed
}

// wsMessage is a message from server to client.
type wsMessage struct {
	Type   string        `json:"type"` // "hello", "event" or "keepalive"
	Epoch  string        `json:"epoch,omitempty"`
	Seq    uint64        `json:"seq"`
	Resync bool          `json:"resync"`
	Event  *events.Event `json:"event,omitempty"`
}

func (s *Server) register(c *wsConn) {
	s.wsMu.Lock()
	s.wsConns[c] = struct{}{}
	s.wsMu.Unlock()
}

func (s *Server) unregister(c *wsConn) {
	s.wsMu.Lock()
	delete(s.wsConns, c)
	s.wsMu.Unlock()
}

// closeWS ends every connection matching pred. It does not block: each
// connection stops sending immediately and closes in its own goroutine.
func (s *Server) closeWS(pred func(*wsConn) bool, code websocket.StatusCode, reason string) {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	for c := range s.wsConns {
		if pred(c) {
			c.kill(code, reason)
		}
	}
}

// lanConnections reports open WebSocket connections on the LAN listener.
func (s *Server) lanConnections() int {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	n := 0
	for c := range s.wsConns {
		if c.kind == kindLAN {
			n++
		}
	}
	return n
}

// handleWS streams events. Clients pass the epoch and last sequence number
// they saw (query parameters "epoch" and "since") to receive missed events.
// Sequence numbers can skip events the principal may not see. The event
// stream is read-only; commands go through the REST API.
func (s *Server) handleWS(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	since, _ := strconv.ParseUint(r.URL.Query().Get("since"), 10, 64)
	epoch := r.URL.Query().Get("epoch")
	// Accept checks that Origin matches Host (cross-site WebSocket hijacking).
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(4096)
	li := listenerOf(r)
	ctx, cancel := context.WithCancel(conn.CloseRead(r.Context()))
	defer cancel()
	c := &wsConn{conn: conn, kind: li.kind, principal: p.ID, cancel: cancel}
	s.register(c)
	defer s.unregister(c)
	// The caller was authenticated before the upgrade. A revocation, a
	// sign-out or phone access being switched off in between would have
	// missed this connection, so check again now that it is registered: any
	// later one will find it.
	if _, err := s.principal(r); err != nil {
		_ = conn.Close(websocket.StatusPolicyViolation, "not authorised")
		return
	}
	if li.kind == kindLAN && !s.lan.current(li.gen) {
		_ = conn.Close(websocket.StatusGoingAway, "LAN access disabled")
		return
	}

	sub, replay, resync, seq := s.deps.Bus.Subscribe(epoch, since)
	defer sub.Close()

	write := func(m wsMessage) error {
		wctx, cancel := context.WithTimeout(ctx, wsWriteTimeout)
		defer cancel()
		return wsjson.Write(wctx, conn, m)
	}
	visible := func(ev events.Event) bool { return p.Role == auth.RoleAdmin || !adminOnlyEvents[ev.Type] }
	finish := func() {
		code, reason, killed := c.closeStatus()
		if !killed {
			return
		}
		s.unregister(c)
		// Send the close frame so the client learns why, but do not wait
		// long for an unresponsive peer to answer it.
		done := make(chan struct{})
		go func() {
			_ = conn.Close(code, reason)
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(wsCloseGrace):
			_ = conn.CloseNow()
		}
	}
	if err := write(wsMessage{Type: "hello", Epoch: s.deps.Bus.Epoch(), Seq: seq, Resync: resync}); err != nil {
		finish()
		return
	}
	for i := range replay {
		if !visible(replay[i]) {
			continue
		}
		if err := write(wsMessage{Type: "event", Event: &replay[i]}); err != nil {
			finish()
			return
		}
	}
	ping := time.NewTicker(wsPingInterval)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			finish()
			return
		case ev, ok := <-sub.C():
			if !ok {
				_ = conn.Close(closeResync, "resync required")
				return
			}
			if !visible(ev) || ctx.Err() != nil {
				continue
			}
			if err := write(wsMessage{Type: "event", Event: &ev}); err != nil {
				finish()
				return
			}
		case <-ping.C:
			pctx, pcancel := context.WithTimeout(ctx, wsWriteTimeout)
			err := conn.Ping(pctx)
			pcancel()
			if err != nil {
				finish()
				return
			}
			if err := write(wsMessage{Type: "keepalive", Seq: s.deps.Bus.Seq()}); err != nil {
				finish()
				return
			}
			if li.kind == kindLAN {
				s.lan.touch()
			}
		}
	}
}
