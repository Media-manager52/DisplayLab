// SPDX-License-Identifier: AGPL-3.0-only

// Package api serves DisplayLab's REST API, WebSocket event stream and
// web UI on two listeners: one on the loopback interface for the desktop
// and an optional LAN listener for paired phones.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/Media-manager52/DisplayLab/internal/auth"
	"github.com/Media-manager52/DisplayLab/internal/events"
	"github.com/Media-manager52/DisplayLab/internal/measurement"
	"github.com/Media-manager52/DisplayLab/internal/storage"
)

// Config configures the server.
type Config struct {
	Version  string
	DataDir  string
	Loopback *net.TCPAddr // address of the loopback listener
}

// Deps are the server's collaborators.
type Deps struct {
	Store  *storage.Store
	Engine *measurement.Engine
	Sims   *measurement.SimulatorProvider
	Bus    *events.Bus
	Auth   *auth.Manager
	Web    fs.FS // built web UI; may lack index.html in development
	Log    *slog.Logger
}

// Server is the HTTP API.
type Server struct {
	cfg  Config
	deps Deps
	log  *slog.Logger

	loginLimiter *auth.Limiter
	pairLimiter  *auth.Limiter

	lan *lanManager

	wsMu    sync.Mutex
	wsConns map[*wsConn]struct{}
}

// listenerKind distinguishes the two listeners.
type listenerKind string

const (
	kindLoopback listenerKind = "loopback"
	kindLAN      listenerKind = "lan"
)

type listenerInfo struct {
	kind     listenerKind
	insecure bool // plain HTTP on the LAN (explicit compatibility mode)
	// gen identifies the LAN listener instance; connections from a listener
	// that has since been switched off or replaced are refused.
	gen uint64
}

type ctxKey int

const listenerKey ctxKey = iota

func listenerOf(r *http.Request) listenerInfo {
	li, _ := r.Context().Value(listenerKey).(listenerInfo)
	return li
}

// New creates a server.
func New(cfg Config, deps Deps) *Server {
	s := &Server{
		cfg:          cfg,
		deps:         deps,
		log:          deps.Log,
		loginLimiter: auth.NewLimiter(10, 5),
		pairLimiter:  auth.NewLimiter(10, 5),
		wsConns:      map[*wsConn]struct{}{},
	}
	s.lan = newLANManager(s)
	return s
}

// LoopbackHandler returns the handler for the loopback listener.
func (s *Server) LoopbackHandler() http.Handler {
	port := s.cfg.Loopback.Port
	allowed := map[string]bool{}
	for _, h := range []string{"127.0.0.1", "localhost", "::1"} {
		allowed[net.JoinHostPort(h, fmt.Sprint(port))] = true
	}
	return s.handler(listenerInfo{kind: kindLoopback}, func(host string) bool { return allowed[strings.ToLower(host)] })
}

// Shutdown stops the LAN listener and closes WebSocket connections.
func (s *Server) Shutdown(ctx context.Context) {
	s.lan.disable(ctx, "shutdown")
	s.closeWS(func(*wsConn) bool { return true }, websocket.StatusGoingAway, "server shutting down")
}

// LANStatus returns the LAN listener status (used by main for logging).
func (s *Server) LANStatus() LANStatus { return s.lan.status() }

func (s *Server) handler(li listenerInfo, hostAllowed func(string) bool) http.Handler {
	mux := http.NewServeMux()
	s.routes(mux, li)
	var h http.Handler = mux
	cop := http.NewCrossOriginProtection()
	h = cop.Handler(h)
	h = s.securityHeaders(h)
	h = s.hostCheck(hostAllowed, h)
	h = s.recoverer(h)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), listenerKey, li)
		h.ServeHTTP(w, r.WithContext(ctx))
	})
}

// hostCheck rejects requests whose Host header is not one of this
// listener's names. This defeats DNS rebinding: a hostile page that
// re-points its own domain at this machine still sends its own Host.
func (s *Server) hostCheck(allowed func(string) bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allowed(r.Host) {
			writeError(w, http.StatusMisdirectedRequest, "bad_host", "unexpected Host header")
			return
		}
		next.ServeHTTP(w, r)
	})
}

const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
	"connect-src 'self'; manifest-src 'self'; worker-src 'none'; font-src 'self'; object-src 'none'; " +
	"base-uri 'none'; frame-ancestors 'none'; form-action 'self'"

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), usb=(), payment=()")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				s.log.Error("panic in handler", "path", r.URL.Path, "panic", v)
				writeError(w, http.StatusInternalServerError, "internal", "internal error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// apiError is the JSON error body.
type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(true)
	_ = enc.Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]apiError{"error": {Code: code, Message: msg}})
}

const maxBody = 64 << 10

// decodeJSON reads exactly one JSON object with no unknown fields.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "bad_content_type", "Content-Type must be application/json")
		return false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeError(w, http.StatusRequestEntityTooLarge, "too_large", "request body too large")
		} else {
			writeError(w, http.StatusBadRequest, "bad_body", "could not read the request body")
		}
		return false
	}
	// Exactly one JSON object: not null, an array or a bare value, which
	// would otherwise leave the destination at its zero value.
	if trimmed := bytes.TrimLeft(body, " \t\r\n"); len(trimmed) == 0 || trimmed[0] != '{' {
		writeError(w, http.StatusBadRequest, "bad_json", "request body must be a JSON object")
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeError(w, http.StatusBadRequest, "bad_json", "invalid request body: "+err.Error())
		return false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "bad_json", "request body must contain a single JSON object")
		return false
	}
	return true
}

// writeDomainError maps domain errors to HTTP responses.
func (s *Server) writeDomainError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, storage.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "not found")
	case errors.Is(err, measurement.ErrInvalidRequest):
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, measurement.ErrBusy):
		writeError(w, http.StatusConflict, "busy", "another session is running")
	case errors.Is(err, measurement.ErrInvalidState), errors.Is(err, measurement.ErrNotActive), errors.Is(err, storage.ErrInvalidTransition):
		writeError(w, http.StatusConflict, "invalid_state", err.Error())
	case errors.Is(err, measurement.ErrNoHardware):
		writeError(w, http.StatusConflict, "no_hardware", err.Error())
	case errors.Is(err, measurement.ErrShuttingDown):
		writeError(w, http.StatusServiceUnavailable, "shutting_down", "DisplayLab is shutting down")
	case errors.Is(err, context.Canceled):
		writeError(w, http.StatusServiceUnavailable, "canceled", "request canceled")
	default:
		s.log.Error("request failed", "path", r.URL.Path, "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// newHTTPServer configures an http.Server. Connection-level errors (for
// example TLS handshakes from a phone that does not trust the local CA yet)
// are routine and logged at debug level.
func (s *Server) newHTTPServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(s.deps.Log.Handler(), slog.LevelDebug),
	}
}

// NewLoopbackServer returns an http.Server for the loopback listener.
func (s *Server) NewLoopbackServer() *http.Server { return s.newHTTPServer(s.LoopbackHandler()) }
