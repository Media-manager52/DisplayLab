// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/Media-manager52/DisplayLab/internal/model"
	"github.com/Media-manager52/DisplayLab/internal/tlsutil"
)

// LANMode selects how the LAN listener is secured.
type LANMode string

// LAN modes.
const (
	// LANLocalCA serves HTTPS with a certificate from DisplayLab's own,
	// name-constrained local CA. The phone installs the CA once.
	LANLocalCA LANMode = "https-local-ca"
	// LANCertFiles serves HTTPS with a certificate the user provides, for
	// example one issued for their own domain.
	LANCertFiles LANMode = "https-cert"
	// LANInsecureHTTP is the explicit, insecure compatibility mode: plain
	// HTTP on the LAN. Tokens and data can be read by anyone on the network.
	LANInsecureHTTP LANMode = "http-insecure"
)

// Defaults and limits.
const (
	DefaultLANPort        = 8711
	DefaultLANIdleTimeout = 30 * time.Minute
	minLANIdleTimeout     = 5 * time.Minute
	maxLANIdleTimeout     = 24 * time.Hour
)

// LANSettings configure the LAN listener.
type LANSettings struct {
	Mode    LANMode `json:"mode"`
	Address string  `json:"address"`
	Port    int     `json:"port"`
	// For LANCertFiles: paths on this computer, and optionally the name
	// phones use (it must be valid for the certificate; required when the
	// certificate has only wildcard names).
	CertFile string `json:"certFile,omitempty"`
	KeyFile  string `json:"keyFile,omitempty"`
	Hostname string `json:"hostname,omitempty"`
	// Must be true to enable LANInsecureHTTP.
	AcknowledgeInsecure bool           `json:"acknowledgeInsecure"`
	IdleTimeout         model.Duration `json:"idleTimeout"`
}

// LANRequest is the body of PUT /api/v1/lan.
type LANRequest struct {
	Enabled bool `json:"enabled"`
	LANSettings
}

// LANStatus describes the LAN listener.
type LANStatus struct {
	Enabled          bool           `json:"enabled"`
	Mode             LANMode        `json:"mode,omitempty"`
	Address          string         `json:"address,omitempty"`
	Port             int            `json:"port,omitempty"`
	URL              string         `json:"url,omitempty"`
	Insecure         bool           `json:"insecure"`
	Hostnames        []string       `json:"hostnames,omitempty"`
	CAFingerprint    string         `json:"caFingerprint,omitempty"`
	CADownloadURL    string         `json:"caDownloadUrl,omitempty"`
	EnabledAt        *time.Time     `json:"enabledAt,omitempty"`
	IdleTimeout      model.Duration `json:"idleTimeout,omitempty"`
	LastActivity     *time.Time     `json:"lastActivity,omitempty"`
	ConnectedClients int            `json:"connectedClients"`
	DisabledReason   string         `json:"disabledReason,omitempty"`
	Candidates       []string       `json:"candidates,omitempty"`
}

type validationError struct{ msg string }

func (e *validationError) Error() string { return e.msg }

func invalid(format string, args ...any) error {
	return &validationError{msg: fmt.Sprintf(format, args...)}
}

type lanManager struct {
	s *Server

	// op serialises enable and disable, so overlapping requests can never
	// leave a listener running that the manager does not know about.
	op sync.Mutex

	mu             sync.Mutex
	gen            uint64 // changes whenever the listener is replaced or stopped
	srv            *http.Server
	settings       LANSettings
	st             LANStatus
	ca             *tlsutil.CA
	lastActivity   time.Time
	stopWatch      chan struct{}
	disabledReason string
}

func newLANManager(s *Server) *lanManager { return &lanManager{s: s} }

// candidateAddresses lists private unicast addresses of up interfaces.
func candidateAddresses() []string {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var v4, v6 []string
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || !usableLANIP(ipn.IP) {
				continue
			}
			if ipn.IP.To4() != nil {
				v4 = append(v4, ipn.IP.String())
			} else {
				v6 = append(v6, ipn.IP.String())
			}
		}
	}
	return append(v4, v6...)
}

// usableLANIP accepts private, non-loopback, non-link-local addresses.
func usableLANIP(ip net.IP) bool {
	return ip != nil && ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !ip.IsUnspecified()
}

func (m *lanManager) validate(set LANSettings) (LANSettings, net.IP, error) {
	ip := net.ParseIP(set.Address)
	if ip == nil || !usableLANIP(ip) {
		return set, nil, invalid("address must be a private LAN address of this computer")
	}
	if !slices.Contains(candidateAddresses(), ip.String()) {
		return set, nil, invalid("address %s is not assigned to an active network interface", ip)
	}
	if set.Port == 0 {
		set.Port = DefaultLANPort
	}
	if set.Port < 1024 || set.Port > 65535 || set.Port == m.s.cfg.Loopback.Port {
		return set, nil, invalid("port must be within 1024-65535 and differ from the desktop port")
	}
	if set.IdleTimeout == 0 {
		set.IdleTimeout = model.Duration(DefaultLANIdleTimeout)
	}
	if set.IdleTimeout.D() < minLANIdleTimeout || set.IdleTimeout.D() > maxLANIdleTimeout {
		return set, nil, invalid("idle timeout must be within %v and %v", minLANIdleTimeout, maxLANIdleTimeout)
	}
	if set.Hostname != "" && set.Mode != LANCertFiles {
		return set, nil, invalid("a hostname can only be set with your own certificate")
	}
	switch set.Mode {
	case LANLocalCA:
	case LANCertFiles:
		if set.CertFile == "" || set.KeyFile == "" {
			return set, nil, invalid("certificate and key files are required")
		}
	case LANInsecureHTTP:
		if !set.AcknowledgeInsecure {
			return set, nil, invalid("plain HTTP on the LAN is insecure and must be acknowledged explicitly")
		}
	default:
		return set, nil, invalid("unknown mode %q", set.Mode)
	}
	return set, ip, nil
}

// enable (re)starts the LAN listener with new settings.
func (m *lanManager) enable(ctx context.Context, set LANSettings) error {
	m.op.Lock()
	defer m.op.Unlock()
	set, ip, err := m.validate(set)
	if err != nil {
		return err
	}
	var tlsCfg *tls.Config
	var leaf *x509.Certificate
	var ca *tlsutil.CA
	switch set.Mode {
	case LANLocalCA:
		if ca, err = tlsutil.LoadOrCreateCA(m.s.cfg.DataDir); err != nil {
			return err
		}
		cert, err := ca.IssueServerCert([]net.IP{ip}, nil)
		if err != nil {
			return err
		}
		tlsCfg = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}}
	case LANCertFiles:
		var cert tls.Certificate
		if cert, leaf, err = tlsutil.LoadKeyPair(set.CertFile, set.KeyFile); err != nil {
			return invalid("certificate: %v", err)
		}
		tlsCfg = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}}
	}

	port := strconv.Itoa(set.Port)
	addr := net.JoinHostPort(ip.String(), port)
	host := addr
	var hostnames []string
	if leaf != nil {
		name, err := phoneHostname(leaf, set.Hostname, ip)
		if err != nil {
			return err
		}
		set.Hostname = name
		host = net.JoinHostPort(name, port)
		hostnames = tlsutil.Names(leaf)
	}
	insecure := set.Mode == LANInsecureHTTP

	// Stop any previous listener before binding again.
	m.disableLocked(ctx, "reconfigured")

	m.mu.Lock()
	m.gen++
	gen := m.gen
	m.mu.Unlock()
	h := m.s.handler(listenerInfo{kind: kindLAN, insecure: insecure, gen: gen}, lanHostAllowed(ip, set.Port, leaf))

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := m.s.newHTTPServer(h)
	scheme := "http"
	if tlsCfg != nil {
		srv.TLSConfig = tlsCfg
		ln = tls.NewListener(ln, tlsCfg)
		scheme = "https"
	}
	url := scheme + "://" + host
	now := time.Now()
	m.mu.Lock()
	m.srv = srv
	m.settings = set
	m.ca = ca
	m.lastActivity = now
	m.disabledReason = ""
	m.st = LANStatus{
		Enabled:     true,
		Mode:        set.Mode,
		Address:     ip.String(),
		Port:        set.Port,
		URL:         url,
		Insecure:    insecure,
		Hostnames:   hostnames,
		EnabledAt:   &now,
		IdleTimeout: set.IdleTimeout,
	}
	if ca != nil {
		m.st.CAFingerprint = ca.Fingerprint()
		m.st.CADownloadURL = url + "/ca.crt"
	}
	stop := make(chan struct{})
	m.stopWatch = stop
	m.mu.Unlock()

	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			m.s.log.Error("LAN listener stopped", "err", err)
			m.disableIf(srv, "listener_error")
		}
	}()
	go m.watchIdle(srv, stop, set.IdleTimeout.D())
	if insecure {
		m.s.log.Warn("LAN access enabled over plain HTTP (insecure compatibility mode)", "url", url)
	} else {
		m.s.log.Info("LAN access enabled", "url", url, "mode", set.Mode)
	}
	m.s.deps.Bus.Publish("lan.updated", m.status())
	return nil
}

// phoneHostname chooses the name phones use with a user certificate: the
// requested name, else its first non-wildcard DNS name, else the address
// itself if the certificate covers it.
func phoneHostname(leaf *x509.Certificate, requested string, ip net.IP) (string, error) {
	if requested != "" {
		requested = strings.ToLower(strings.TrimSuffix(requested, "."))
		if parsed := net.ParseIP(requested); parsed != nil && !parsed.Equal(ip) {
			return "", invalid("%s is not the address phone access listens on (%s)", requested, ip)
		}
		if strings.Contains(requested, "*") || leaf.VerifyHostname(requested) != nil {
			return "", invalid("the certificate is not valid for %q", requested)
		}
		return requested, nil
	}
	for _, n := range leaf.DNSNames {
		if !strings.Contains(n, "*") && leaf.VerifyHostname(n) == nil {
			return strings.ToLower(n), nil
		}
	}
	if leaf.VerifyHostname(ip.String()) == nil {
		return ip.String(), nil
	}
	return "", invalid("the certificate has no usable name for phones; enter the name to use (for example displaylab.%s)", wildcardBase(leaf))
}

func wildcardBase(leaf *x509.Certificate) string {
	for _, n := range leaf.DNSNames {
		if base, ok := strings.CutPrefix(n, "*."); ok {
			return base
		}
	}
	return "example.com"
}

// lanHostAllowed accepts the listener's address and, with a user
// certificate, every name the certificate is valid for (wildcards
// included), always with the listener's port.
func lanHostAllowed(ip net.IP, port int, leaf *x509.Certificate) func(string) bool {
	want := strconv.Itoa(port)
	return func(hostport string) bool {
		host, p, err := net.SplitHostPort(hostport)
		if err != nil || p != want {
			return false
		}
		if parsed := net.ParseIP(host); parsed != nil {
			return parsed.Equal(ip)
		}
		if leaf == nil || strings.HasSuffix(host, ".") {
			return false
		}
		return leaf.VerifyHostname(strings.ToLower(host)) == nil
	}
}

// disable stops the LAN listener and closes LAN WebSocket connections.
func (m *lanManager) disable(ctx context.Context, reason string) {
	m.op.Lock()
	defer m.op.Unlock()
	m.disableLocked(ctx, reason)
}

// disableIf disables the listener only if srv is still the current one.
func (m *lanManager) disableIf(srv *http.Server, reason string) {
	m.op.Lock()
	defer m.op.Unlock()
	m.mu.Lock()
	current := m.srv == srv
	m.mu.Unlock()
	if current {
		m.disableLocked(context.Background(), reason)
	}
}

func (m *lanManager) disableLocked(ctx context.Context, reason string) {
	m.mu.Lock()
	m.gen++ // before closing connections: see Server.handleWS
	srv := m.srv
	stop := m.stopWatch
	m.srv, m.stopWatch, m.ca = nil, nil, nil
	if srv != nil {
		m.st = LANStatus{}
		m.disabledReason = reason
	}
	m.mu.Unlock()
	if srv == nil {
		return
	}
	close(stop)
	m.s.closeWS(func(c *wsConn) bool { return c.kind == kindLAN }, websocket.StatusGoingAway, "LAN access disabled")
	sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		_ = srv.Close()
	}
	m.s.log.Info("LAN access disabled", "reason", reason)
	m.s.deps.Bus.Publish("lan.updated", m.status())
}

// current reports whether a LAN listener generation is still the live one.
func (m *lanManager) current(gen uint64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return gen == m.gen
}

func (m *lanManager) touch() {
	m.mu.Lock()
	m.lastActivity = time.Now()
	m.mu.Unlock()
}

func (m *lanManager) watchIdle(srv *http.Server, stop <-chan struct{}, timeout time.Duration) {
	t := time.NewTicker(min(time.Minute, timeout/4))
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			m.mu.Lock()
			idle := time.Since(m.lastActivity) >= timeout
			m.mu.Unlock()
			if idle {
				m.disableIf(srv, "idle_timeout")
				return
			}
		}
	}
}

func (m *lanManager) status() LANStatus {
	m.mu.Lock()
	st := m.st
	if st.Enabled {
		la := m.lastActivity
		st.LastActivity = &la
	} else {
		st.DisabledReason = m.disabledReason
	}
	m.mu.Unlock()
	st.ConnectedClients = m.s.lanConnections()
	return st
}

func (m *lanManager) statusWithCandidates() LANStatus {
	st := m.status()
	st.Candidates = candidateAddresses()
	return st
}

func (m *lanManager) caPEM() []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ca == nil {
		return nil
	}
	return m.ca.CertPEM
}
