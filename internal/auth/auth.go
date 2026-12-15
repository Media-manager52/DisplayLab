// SPDX-License-Identifier: AGPL-3.0-only

// Package auth implements DisplayLab's access control:
//
//   - The desktop UI on this computer logs in with a one-time admin token
//     printed at startup (loopback connections only).
//   - Phones pair through a short-lived, single-use code shown as a QR code
//     and receive a device token that is stored only as a SHA-256 hash.
//   - Every state-changing request needs a CSRF token in addition to the
//     cookie, on top of the cross-origin checks done by the HTTP layer.
package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Media-manager52/DisplayLab/internal/model"
	"github.com/Media-manager52/DisplayLab/internal/storage"
)

// Role is what an authenticated principal may do.
type Role string

// Roles.
const (
	RoleAdmin  Role = "admin"  // the desktop UI on this computer
	RoleDevice Role = "device" // a paired phone or tablet
)

// Principal is an authenticated caller.
type Principal struct {
	Role      Role
	ID        string // session ID (admin) or device ID
	Name      string
	CSRFToken string
}

// Cookie names.
const (
	AdminCookie  = "dl_admin"
	DeviceCookie = "dl_device"
)

// Lifetimes.
const (
	AdminSessionTTL = 12 * time.Hour
	PairingCodeTTL  = 2 * time.Minute
	DeviceTokenTTL  = 400 * 24 * time.Hour // cookie lifetime; revocation is immediate
)

// Errors.
var (
	ErrUnauthenticated = errors.New("auth: not authenticated")
	ErrBadToken        = errors.New("auth: invalid token")
	ErrBadCode         = errors.New("auth: invalid or expired pairing code")
	ErrBadName         = errors.New("auth: invalid device name")
)

// DeviceStore persists paired devices.
type DeviceStore interface {
	CreateDevice(ctx context.Context, d model.Device, tokenHash [32]byte) error
	DeviceByTokenHash(ctx context.Context, hash [32]byte) (model.Device, error)
	TouchDevice(ctx context.Context, id string, at time.Time) error
}

type adminSession struct {
	csrf    string
	expires time.Time
}

type pairingCode struct {
	expires time.Time
}

// Manager holds authentication state. Admin sessions and pairing codes live
// in memory and end when the process exits; device tokens are persistent.
type Manager struct {
	store      DeviceStore
	adminToken string
	csrfKey    [32]byte
	now        func() time.Time

	mu        sync.Mutex
	sessions  map[[32]byte]adminSession
	codes     map[[32]byte]pairingCode
	lastTouch map[string]time.Time
}

// NewManager creates a manager with a fresh random admin token.
func NewManager(store DeviceStore) *Manager {
	m := &Manager{
		store:      store,
		adminToken: RandomToken(),
		now:        time.Now,
		sessions:   map[[32]byte]adminSession{},
		codes:      map[[32]byte]pairingCode{},
		lastTouch:  map[string]time.Time{},
	}
	_, _ = rand.Read(m.csrfKey[:])
	return m
}

// AdminToken returns the startup token for the desktop login link.
func (m *Manager) AdminToken() string { return m.adminToken }

// RandomToken returns 256 bits of randomness, base64url-encoded.
func RandomToken() string {
	var b [32]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// Hash returns the SHA-256 of a token. Tokens carry 256 bits of entropy, so
// a fast hash is appropriate.
func Hash(token string) [32]byte { return sha256.Sum256([]byte(token)) }

// LoginAdmin exchanges the startup token for an admin session token.
func (m *Manager) LoginAdmin(token string) (sessionToken string, err error) {
	if subtle.ConstantTimeCompare([]byte(token), []byte(m.adminToken)) != 1 {
		return "", ErrBadToken
	}
	sessionToken = RandomToken()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gcLocked()
	m.sessions[Hash(sessionToken)] = adminSession{csrf: RandomToken(), expires: m.now().Add(AdminSessionTTL)}
	return sessionToken, nil
}

// LogoutAdmin ends an admin session.
func (m *Manager) LogoutAdmin(sessionToken string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, Hash(sessionToken))
}

// Admin authenticates an admin session token. Sessions slide: each use
// extends the expiry.
func (m *Manager) Admin(sessionToken string) (Principal, error) {
	if sessionToken == "" {
		return Principal{}, ErrUnauthenticated
	}
	h := Hash(sessionToken)
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[h]
	if !ok || !m.now().Before(s.expires) {
		delete(m.sessions, h)
		return Principal{}, ErrUnauthenticated
	}
	s.expires = m.now().Add(AdminSessionTTL)
	m.sessions[h] = s
	return Principal{Role: RoleAdmin, ID: "admin-" + hex.EncodeToString(h[:8]), Name: "This computer", CSRFToken: s.csrf}, nil
}

// CreatePairingCode returns a single-use code valid for PairingCodeTTL.
func (m *Manager) CreatePairingCode() (code string, expires time.Time) {
	code = RandomToken()
	expires = m.now().Add(PairingCodeTTL)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gcLocked()
	m.codes[Hash(code)] = pairingCode{expires: expires}
	return code, expires
}

// CompletePairing consumes a pairing code and registers a device. It
// returns the device and its token (shown to the device once, as a cookie).
func (m *Manager) CompletePairing(ctx context.Context, code, name string) (model.Device, string, error) {
	name, err := cleanName(name)
	if err != nil {
		return model.Device{}, "", err
	}
	h := Hash(code)
	m.mu.Lock()
	pc, ok := m.codes[h]
	delete(m.codes, h) // single use, even if expired
	m.mu.Unlock()
	if !ok || !m.now().Before(pc.expires) {
		return model.Device{}, "", ErrBadCode
	}
	token := RandomToken()
	d := model.Device{ID: RandomToken()[:22], Name: name, CreatedAt: m.now().UTC()}
	if err := m.store.CreateDevice(ctx, d, Hash(token)); err != nil {
		return model.Device{}, "", err
	}
	return d, token, nil
}

// Device authenticates a device token.
func (m *Manager) Device(ctx context.Context, token string) (Principal, error) {
	if token == "" {
		return Principal{}, ErrUnauthenticated
	}
	d, err := m.store.DeviceByTokenHash(ctx, Hash(token))
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return Principal{}, ErrUnauthenticated
		}
		return Principal{}, err
	}
	m.touch(ctx, d.ID)
	return Principal{Role: RoleDevice, ID: d.ID, Name: d.Name, CSRFToken: m.deviceCSRF(d.ID)}, nil
}

// touch records device activity at most once a minute.
func (m *Manager) touch(ctx context.Context, id string) {
	now := m.now()
	m.mu.Lock()
	last := m.lastTouch[id]
	if now.Sub(last) < time.Minute {
		m.mu.Unlock()
		return
	}
	m.lastTouch[id] = now
	m.mu.Unlock()
	_ = m.store.TouchDevice(ctx, id, now)
}

func (m *Manager) deviceCSRF(deviceID string) string {
	mac := hmac.New(sha256.New, m.csrfKey[:])
	mac.Write([]byte("device-csrf:" + deviceID))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// CheckCSRF verifies a CSRF token for a principal in constant time.
func CheckCSRF(p Principal, token string) bool {
	return token != "" && subtle.ConstantTimeCompare([]byte(p.CSRFToken), []byte(token)) == 1
}

func (m *Manager) gcLocked() {
	now := m.now()
	for k, s := range m.sessions {
		if !now.Before(s.expires) {
			delete(m.sessions, k)
		}
	}
	for k, c := range m.codes {
		if !now.Before(c.expires) {
			delete(m.codes, k)
		}
	}
}

func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Paired device"
	}
	if len([]rune(name)) > 60 {
		return "", ErrBadName
	}
	for _, r := range name {
		// Control and format characters (bidi overrides, zero-width
		// characters) could disguise one device as another in the list.
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == utf8.RuneError {
			return "", ErrBadName
		}
	}
	return name, nil
}
