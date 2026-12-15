// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"math/big"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/Media-manager52/DisplayLab/internal/model"
)

func testLeaf(t *testing.T, dns []string, ips []net.IP) *x509.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     dns,
		IPAddresses:  ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return leaf
}

func TestWildcardCertificateHosts(t *testing.T) {
	ip := net.ParseIP("192.168.1.20")
	leaf := testLeaf(t, []string{"*.home.example"}, nil)

	if _, err := phoneHostname(leaf, "", ip); err == nil {
		t.Fatal("a wildcard-only certificate needs an explicit hostname")
	}
	if name, err := phoneHostname(leaf, "DisplayLab.home.example.", ip); err != nil || name != "displaylab.home.example" {
		t.Fatalf("explicit hostname: %q %v", name, err)
	}
	ipLeaf := testLeaf(t, []string{"*.home.example"}, []net.IP{ip, net.ParseIP("192.168.77.7")})
	if _, err := phoneHostname(ipLeaf, "192.168.77.7", ip); err == nil {
		t.Fatal("a hostname that is another address was accepted")
	}
	for _, bad := range []string{"a.b.home.example", "evil.example", "*.home.example"} {
		if _, err := phoneHostname(leaf, bad, ip); err == nil {
			t.Errorf("hostname %q accepted", bad)
		}
	}

	allowed := lanHostAllowed(ip, 8711, leaf)
	for host, want := range map[string]bool{
		"displaylab.home.example:8711":  true,
		"DisplayLab.HOME.example:8711":  true,
		"tv.home.example:8711":          true,
		"192.168.1.20:8711":             true,
		"displaylab.home.example:8712":  false,
		"displaylab.home.example.:8711": false,
		"a.b.home.example:8711":         false,
		"evil.example:8711":             false,
		"192.168.1.21:8711":             false,
		"[::1]:8711":                    false,
		"displaylab.home.example":       false,
	} {
		if got := allowed(host); got != want {
			t.Errorf("Host %q allowed = %v, want %v", host, got, want)
		}
	}

	// With the local CA only the address is valid.
	if lanHostAllowed(ip, 8711, nil)("displaylab.home.example:8711") {
		t.Error("name accepted without a certificate for it")
	}

	named := testLeaf(t, []string{"*.home.example", "tv.home.example"}, nil)
	if name, err := phoneHostname(named, "", ip); err != nil || name != "tv.home.example" {
		t.Fatalf("first concrete name: %q %v", name, err)
	}
	byIP := testLeaf(t, nil, []net.IP{ip})
	if name, err := phoneHostname(byIP, "", ip); err != nil || name != ip.String() {
		t.Fatalf("IP certificate: %q %v", name, err)
	}
}

// Overlapping enable requests must never leave a listener running that a
// later disable does not stop.
func TestConcurrentLANEnableLeavesNoOrphan(t *testing.T) {
	cands := candidateAddresses()
	if len(cands) == 0 {
		t.Skip("no private LAN address on this machine")
	}
	env := startLoopback(t)
	ports := make([]int, 6)
	for i := range ports {
		ln, err := net.Listen("tcp", net.JoinHostPort(cands[0], "0"))
		if err != nil {
			t.Fatal(err)
		}
		ports[i] = ln.Addr().(*net.TCPAddr).Port
		ln.Close()
	}
	var wg sync.WaitGroup
	for _, port := range ports {
		wg.Go(func() {
			_ = env.srv.lan.enable(context.Background(), LANSettings{
				Mode: LANInsecureHTTP, AcknowledgeInsecure: true, Address: cands[0], Port: port,
				IdleTimeout: model.Duration(DefaultLANIdleTimeout),
			})
		})
	}
	wg.Wait()
	env.srv.lan.disable(context.Background(), "disabled_by_user")
	for _, port := range ports {
		conn, err := net.DialTimeout("tcp", net.JoinHostPort(cands[0], fmt.Sprint(port)), time.Second)
		if err == nil {
			conn.Close()
			t.Errorf("port %d still accepts connections after disable", port)
		}
	}
}

// Revoking a device ends all its WebSockets at once, even when the phone
// does not answer the close handshake, and they receive nothing after it.
func TestRevocationIsImmediateForUnresponsivePeers(t *testing.T) {
	env := startLoopback(t)
	admin := newClient(t, env.base, nil)
	admin.login(env.auth.AdminToken())
	lan := lanServer(t, env)
	dev := pairDevice(t, env, lan, nil)
	var conns []*websocket.Conn
	for range 3 {
		// Never read from these: they model a phone that stopped responding.
		conns = append(conns, dialWS(t, lan, dev, ""))
	}
	defer func() {
		for _, c := range conns {
			c.CloseNow()
		}
	}()
	_, list := admin.do("GET", "/api/v1/devices", nil, nil)
	id := list["devices"].([]any)[0].(map[string]any)["id"].(string)

	start := time.Now()
	if st, _ := admin.do("DELETE", "/api/v1/devices/"+id, nil, nil); st != 200 {
		t.Fatalf("revoke: %d", st)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("revocation took %v", d)
	}
	deadline := time.Now().Add(2 * time.Second)
	for env.srv.lanConnections() > 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%d LAN WebSockets still registered after revocation", env.srv.lanConnections())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st, _ := dev.do("GET", "/api/v1/status", nil, nil); st != 401 {
		t.Fatalf("revoked device still authenticated: %d", st)
	}
}

// Only authenticated use keeps phone access alive: unauthenticated or
// misdirected requests must not reset the idle timer.
func TestIdleTimerIgnoresUnauthenticatedTraffic(t *testing.T) {
	env := startLoopback(t)
	lan := lanServer(t, env)
	dev := pairDevice(t, env, lan, nil)
	last := func() time.Time {
		env.srv.lan.mu.Lock()
		defer env.srv.lan.mu.Unlock()
		return env.srv.lan.lastActivity
	}
	before := last()
	time.Sleep(5 * time.Millisecond)
	stranger := newClient(t, lan, nil)
	if st, _ := stranger.do("GET", "/api/v1/status", nil, nil); st != 401 {
		t.Fatalf("unauthenticated status: %d", st)
	}
	if st, _ := dev.do("GET", "/api/v1/status", nil, map[string]string{"Host": "attacker.example:80"}); st != 421 {
		t.Fatalf("forged Host: %d", st)
	}
	if !last().Equal(before) {
		t.Fatal("unauthenticated traffic kept phone access alive")
	}
	if st, _ := dev.do("GET", "/api/v1/status", nil, nil); st != 200 {
		t.Fatalf("device status: %d", st)
	}
	if !last().After(before) {
		t.Fatal("authenticated use did not count as activity")
	}
}

// A WebSocket from a LAN listener that has been switched off is refused,
// even if it was accepted while phone access was being turned off.
func TestStaleLANListenerConnectionsAreRefused(t *testing.T) {
	env := startLoopback(t)
	lan := lanServer(t, env)
	dev := pairDevice(t, env, lan, nil)
	// The test listener belongs to generation 0; switching phone access off
	// moves the manager past it.
	env.srv.lan.disable(context.Background(), "disabled_by_user")
	ws := dialWS(t, lan, dev, "")
	defer ws.CloseNow()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for {
		if _, _, err := ws.Read(ctx); err != nil {
			if websocket.CloseStatus(err) != websocket.StatusGoingAway {
				t.Fatalf("expected a going-away close, got %v", err)
			}
			return
		}
	}
}
