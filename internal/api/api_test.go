// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/Media-manager52/DisplayLab/internal/auth"
	"github.com/Media-manager52/DisplayLab/internal/events"
	"github.com/Media-manager52/DisplayLab/internal/measurement"
	"github.com/Media-manager52/DisplayLab/internal/storage"
	"github.com/Media-manager52/DisplayLab/internal/tlsutil"
)

type testEnv struct {
	t      *testing.T
	srv    *Server
	store  *storage.Store
	engine *measurement.Engine
	auth   *auth.Manager
	base   string // loopback base URL
}

func newEnv(t *testing.T, loopbackPort int) *testEnv {
	t.Helper()
	dir := t.TempDir()
	store, err := storage.Open(context.Background(), filepath.Join(dir, "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	bus := events.NewBus(0)
	sims := measurement.NewSimulatorProvider()
	engine := measurement.New(store, bus, sims, log, "test")
	am := auth.NewManager(store)
	web := fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>DisplayLab</title>")}, "assets/app.js": {Data: []byte("x")}}
	srv := New(Config{Version: "test", DataDir: dir, Loopback: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: loopbackPort}},
		Deps{Store: store, Engine: engine, Sims: sims, Bus: bus, Auth: am, Web: web, Log: log})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = engine.Shutdown(ctx)
		srv.Shutdown(ctx)
	})
	return &testEnv{t: t, srv: srv, store: store, engine: engine, auth: am}
}

// startLoopback starts the loopback handler on a real TCP port.
func startLoopback(t *testing.T) *testEnv {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	env := newEnv(t, ln.Addr().(*net.TCPAddr).Port)
	hs := httptest.NewUnstartedServer(env.srv.LoopbackHandler())
	hs.Listener = ln
	hs.Start()
	t.Cleanup(hs.Close)
	env.base = "http://" + ln.Addr().String()
	return env
}

type client struct {
	t      testing.TB
	http   *http.Client
	base   string
	origin string
	csrf   string
}

func newClient(t testing.TB, base string, transport http.RoundTripper) *client {
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, Transport: transport, Timeout: 30 * time.Second}
	return &client{t: t, http: c, base: base, origin: base}
}

func (c *client) do(method, path string, body any, hdr map[string]string) (int, map[string]any) {
	c.t.Helper()
	var rd io.Reader
	if body != nil {
		switch b := body.(type) {
		case string:
			rd = strings.NewReader(b)
		default:
			raw, _ := json.Marshal(b)
			rd = bytes.NewReader(raw)
		}
	}
	req, err := http.NewRequest(method, c.base+path, rd)
	if err != nil {
		c.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet {
		req.Header.Set("Origin", c.origin)
		if c.csrf != "" {
			req.Header.Set(CSRFHeader, c.csrf)
		}
	}
	for k, v := range hdr {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	raw, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out
}

func (c *client) login(token string) {
	c.t.Helper()
	if st, body := c.do("POST", "/api/v1/auth/login", map[string]string{"token": token}, nil); st != 200 {
		c.t.Fatalf("login: %d %v", st, body)
	}
	c.refreshCSRF()
}

func (c *client) refreshCSRF() {
	c.t.Helper()
	st, me := c.do("GET", "/api/v1/auth/me", nil, nil)
	if st != 200 {
		c.t.Fatalf("me: %d %v", st, me)
	}
	c.csrf = me["csrfToken"].(string)
}

func TestDNSRebindingAndSecurityHeaders(t *testing.T) {
	env := startLoopback(t)
	c := newClient(t, env.base, nil)
	if st, _ := c.do("GET", "/api/v1/health", nil, map[string]string{"Host": "attacker.example:80"}); st != http.StatusMisdirectedRequest {
		t.Fatalf("foreign Host accepted: %d", st)
	}
	req, _ := http.NewRequest("GET", env.base+"/", nil)
	req.Host = "rebind.attacker.example"
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusMisdirectedRequest {
		t.Fatalf("rebinding request served: %v %v", resp.StatusCode, err)
	}
	resp, err := http.Get(env.base + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	for _, h := range []string{"Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy"} {
		if resp.Header.Get(h) == "" {
			t.Errorf("missing %s", h)
		}
	}
	if resp.StatusCode != 200 {
		t.Fatalf("index: %d", resp.StatusCode)
	}
	// SPA fallback for client routes, JSON 404 for unknown API paths.
	if resp, _ := http.Get(env.base + "/pair"); resp.StatusCode != 200 {
		t.Fatalf("SPA fallback: %d", resp.StatusCode)
	}
	if st, _ := c.do("GET", "/api/v1/nope", nil, nil); st != 404 {
		t.Fatalf("unknown API path: %d", st)
	}
}

func TestLoginCSRFAndCrossOrigin(t *testing.T) {
	env := startLoopback(t)
	c := newClient(t, env.base, nil)
	if st, _ := c.do("GET", "/api/v1/sessions", nil, nil); st != 401 {
		t.Fatalf("unauthenticated list: %d", st)
	}
	if st, _ := c.do("POST", "/api/v1/auth/login", map[string]string{"token": "wrong"}, nil); st != 401 {
		t.Fatalf("bad token: %d", st)
	}
	c.login(env.auth.AdminToken())

	create := map[string]any{"points": 10, "simulator": map[string]any{"profile": "fast", "seed": 3}}
	csrf := c.csrf
	c.csrf = ""
	if st, _ := c.do("POST", "/api/v1/sessions", create, nil); st != 403 {
		t.Fatalf("missing CSRF accepted: %d", st)
	}
	c.csrf = "forged"
	if st, _ := c.do("POST", "/api/v1/sessions", create, nil); st != 403 {
		t.Fatalf("forged CSRF accepted: %d", st)
	}
	c.csrf = csrf
	if st, _ := c.do("POST", "/api/v1/sessions", create, map[string]string{"Sec-Fetch-Site": "cross-site"}); st != 403 {
		t.Fatalf("cross-site request accepted: %d", st)
	}
	if st, _ := c.do("POST", "/api/v1/sessions", create, map[string]string{"Origin": "http://attacker.example"}); st != 403 {
		t.Fatalf("foreign Origin accepted: %d", st)
	}
	st, sess := c.do("POST", "/api/v1/sessions", create, nil)
	if st != 201 || sess["simulated"] != true {
		t.Fatalf("create: %d %v", st, sess)
	}
}

func TestRequestValidation(t *testing.T) {
	env := startLoopback(t)
	c := newClient(t, env.base, nil)
	c.login(env.auth.AdminToken())
	cases := []struct {
		body any
		hdr  map[string]string
		want int
	}{
		{`{"points":10,"bogus":1}`, nil, 400},
		{`{"points":10}{"points":10}`, nil, 400},
		{`{"points":10}`, map[string]string{"Content-Type": "text/plain"}, 415},
		{`{"name":"` + strings.Repeat("x", 70000) + `"}`, nil, 413},
		{`{"points":7}`, nil, 400},
		{`{"points":10,"simulator":{"profile":"nope"}}`, nil, 400},
	}
	for i, tc := range cases {
		if st, body := c.do("POST", "/api/v1/sessions", tc.body, tc.hdr); st != tc.want {
			t.Errorf("case %d: %d %v, want %d", i, st, body, tc.want)
		}
	}
	if st, _ := c.do("POST", "/api/v1/sessions/doesnotexist/start", nil, nil); st != 404 {
		t.Errorf("unknown session: %d", st)
	}
}

func TestLoginRateLimit(t *testing.T) {
	env := startLoopback(t)
	c := newClient(t, env.base, nil)
	limited := false
	for i := 0; i < 20; i++ {
		if st, _ := c.do("POST", "/api/v1/auth/login", map[string]string{"token": "wrong"}, nil); st == 429 {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("login attempts are not rate limited")
	}
}

// lanServer serves the LAN handler (plain HTTP compatibility mode) on a
// real port for tests of device authentication.
func lanServer(t *testing.T, env *testEnv) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	host := ln.Addr().String()
	h := env.srv.handler(listenerInfo{kind: kindLAN, insecure: true}, func(h string) bool { return h == host })
	hs := httptest.NewUnstartedServer(h)
	hs.Listener = ln
	hs.Start()
	t.Cleanup(hs.Close)
	return "http://" + host
}

func pairDevice(t *testing.T, env *testEnv, lanBase string, transport http.RoundTripper) *client {
	t.Helper()
	code, _ := env.auth.CreatePairingCode()
	dev := newClient(t, lanBase, transport)
	if st, body := dev.do("POST", "/api/v1/pairing/complete", map[string]string{"code": code, "name": "Test iPhone"}, nil); st != 200 {
		t.Fatalf("pairing: %d %v", st, body)
	}
	if st, _ := dev.do("POST", "/api/v1/pairing/complete", map[string]string{"code": code, "name": "Again"}, nil); st != 401 {
		t.Fatalf("pairing code reused: %d", st)
	}
	dev.refreshCSRF()
	return dev
}

func TestDevicePermissionsAndRevocation(t *testing.T) {
	env := startLoopback(t)
	admin := newClient(t, env.base, nil)
	admin.login(env.auth.AdminToken())
	lan := lanServer(t, env)

	// Pairing is only possible over the LAN listener.
	code, _ := env.auth.CreatePairingCode()
	if st, _ := admin.do("POST", "/api/v1/pairing/complete", map[string]string{"code": code}, nil); st != 403 {
		t.Fatalf("pairing over loopback: %d", st)
	}
	dev := pairDevice(t, env, lan, nil)

	st, status := dev.do("GET", "/api/v1/status", nil, nil)
	if st != 200 || status["lan"] != nil {
		t.Fatalf("device status: %d %v", st, status)
	}
	st, me := dev.do("GET", "/api/v1/auth/me", nil, nil)
	if st != 200 || me["role"] != "device" || me["transport"] != "lan-http-insecure" || me["insecure"] != true {
		t.Fatalf("device me: %v", me)
	}
	for _, ep := range []struct{ method, path string }{
		{"GET", "/api/v1/lan"}, {"PUT", "/api/v1/lan"}, {"POST", "/api/v1/pairing"}, {"GET", "/api/v1/devices"},
	} {
		if st, _ := dev.do(ep.method, ep.path, map[string]any{}, nil); st != 403 {
			t.Errorf("device reached admin endpoint %s %s: %d", ep.method, ep.path, st)
		}
	}
	if st, _ := dev.do("POST", "/api/v1/auth/login", map[string]string{"token": env.auth.AdminToken()}, nil); st != 404 {
		t.Fatalf("admin login available on LAN: %d", st)
	}

	// Cookies are bound to their listener.
	adminCookie := admin.http.Jar.Cookies(mustURL(env.base))
	crossed := newClient(t, lan, nil)
	crossed.http.Jar.SetCookies(mustURL(lan), adminCookie)
	if st, _ := crossed.do("GET", "/api/v1/sessions", nil, nil); st != 401 {
		t.Fatalf("admin cookie accepted on LAN: %d", st)
	}
	devCookie := dev.http.Jar.Cookies(mustURL(lan))
	crossed2 := newClient(t, env.base, nil)
	crossed2.http.Jar.SetCookies(mustURL(env.base), devCookie)
	if st, _ := crossed2.do("GET", "/api/v1/sessions", nil, nil); st != 401 {
		t.Fatalf("device cookie accepted on loopback: %d", st)
	}

	// Devices never see events about the LAN listener or other devices,
	// not even in a replay of the whole history.
	_, adminStatus := admin.do("GET", "/api/v1/status", nil, nil)
	if adminStatus["seq"].(float64) < 1 {
		t.Fatalf("expected the pairing event in history, seq %v", adminStatus["seq"])
	}
	replayWS := dialWS(t, lan, dev, fmt.Sprintf("?epoch=%s&since=0", adminStatus["epoch"]))
	for {
		rctx, rcancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		var m wsMessage
		err := wsjson.Read(rctx, replayWS, &m)
		rcancel()
		if err != nil {
			break
		}
		if m.Type == "hello" && m.Resync {
			t.Fatal("full replay unexpectedly requested a resync")
		}
		if m.Event != nil && adminOnlyEvents[m.Event.Type] {
			t.Fatalf("device received admin-only event %q", m.Event.Type)
		}
	}
	replayWS.CloseNow()

	// A connected device is disconnected the moment it is revoked.
	ws := dialWS(t, lan, dev, "")
	_, list := admin.do("GET", "/api/v1/devices", nil, nil)
	devices := list["devices"].([]any)
	id := devices[0].(map[string]any)["id"].(string)
	if st, _ := admin.do("DELETE", "/api/v1/devices/"+id, nil, nil); st != 200 {
		t.Fatalf("revoke: %d", st)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		if _, _, err := ws.Read(ctx); err != nil {
			if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
				t.Fatalf("websocket closed with %v", err)
			}
			break
		}
	}
	if st, _ := dev.do("GET", "/api/v1/status", nil, nil); st != 401 {
		t.Fatalf("revoked device still authenticated: %d", st)
	}
}

func mustURL(s string) *url.URL {
	u, err := url.Parse(s)
	if err != nil {
		panic(err)
	}
	return u
}

func dialWS(t testing.TB, base string, c *client, query string) *websocket.Conn {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(base, "http") + "/api/v1/ws" + query
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPClient: c.http, HTTPHeader: http.Header{"Origin": {base}}})
	if err != nil {
		t.Fatalf("websocket dial: %v", err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	return conn
}

func TestWebSocketRejectsForeignOrigin(t *testing.T) {
	env := startLoopback(t)
	c := newClient(t, env.base, nil)
	c.login(env.auth.AdminToken())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(env.base, "http") + "/api/v1/ws"
	_, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPClient: c.http, HTTPHeader: http.Header{"Origin": {"http://attacker.example"}}})
	if err == nil {
		t.Fatal("cross-origin WebSocket accepted")
	}
	if resp != nil && resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin WebSocket status %d", resp.StatusCode)
	}
}

func TestLANSettingsValidation(t *testing.T) {
	env := startLoopback(t)
	c := newClient(t, env.base, nil)
	c.login(env.auth.AdminToken())
	if st, _ := c.do("POST", "/api/v1/pairing", nil, nil); st != 409 {
		t.Fatalf("pairing without LAN: %d", st)
	}
	bad := []map[string]any{
		{"enabled": true, "mode": "http-insecure", "address": "192.168.1.2"},
		{"enabled": true, "mode": "https-local-ca", "address": "8.8.8.8"},
		{"enabled": true, "mode": "https-local-ca", "address": "127.0.0.1"},
		{"enabled": true, "mode": "carrier-pigeon", "address": "10.0.0.1"},
	}
	for _, b := range bad {
		if st, body := c.do("PUT", "/api/v1/lan", b, nil); st != 400 {
			t.Errorf("accepted %v: %d %v", b, st, body)
		}
	}
	cands := candidateAddresses()
	if len(cands) == 0 {
		t.Log("no private LAN address on this machine; skipping live LAN listener test")
		return
	}
	if st, body := c.do("PUT", "/api/v1/lan", map[string]any{"enabled": true, "mode": "https-local-ca", "address": cands[0], "port": 0}, nil); st != 200 {
		t.Fatalf("enable LAN: %d %v", st, body)
	}
	st := env.srv.LANStatus()
	if !st.Enabled || st.Insecure || st.CAFingerprint == "" || !strings.HasPrefix(st.URL, "https://") {
		t.Fatalf("status %+v", st)
	}
	caPEM, err := os.ReadFile(filepath.Join(env.srv.cfg.DataDir, tlsutil.CACertFile))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caPEM)
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}
	defer tr.CloseIdleConnections()
	hc := &http.Client{Transport: tr, Timeout: 10 * time.Second}
	resp, err := hc.Get(st.URL + "/ca.crt")
	if err != nil {
		t.Fatalf("TLS to LAN listener with the local CA: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !bytes.Equal(body, caPEM) {
		t.Fatalf("CA download: %d", resp.StatusCode)
	}
	// Pairing a device over HTTPS yields a Secure cookie.
	code, _ := env.auth.CreatePairingCode()
	req, _ := http.NewRequest("POST", st.URL+"/api/v1/pairing/complete", strings.NewReader(fmt.Sprintf(`{"code":%q,"name":"Phone"}`, code)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", st.URL)
	resp, err = hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || len(resp.Cookies()) != 1 || !resp.Cookies()[0].Secure || !resp.Cookies()[0].HttpOnly {
		t.Fatalf("pairing over TLS: %d %v", resp.StatusCode, resp.Cookies())
	}
	if code, _ := c.do("PUT", "/api/v1/lan", map[string]any{"enabled": false}, nil); code != 200 {
		t.Fatal("disable LAN")
	}
	if _, err := hc.Get(st.URL + "/api/v1/health"); err == nil {
		t.Fatal("LAN listener still reachable after disabling")
	}
}
