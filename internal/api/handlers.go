// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/coder/websocket"

	"github.com/Media-manager52/DisplayLab/internal/auth"
	"github.com/Media-manager52/DisplayLab/internal/measurement"
	"github.com/Media-manager52/DisplayLab/internal/model"
	"github.com/Media-manager52/DisplayLab/internal/simulator"
)

// CSRFHeader carries the CSRF token on state-changing requests.
const CSRFHeader = "X-CSRF-Token"

type authedHandler func(w http.ResponseWriter, r *http.Request, p auth.Principal)

func (s *Server) routes(mux *http.ServeMux, li listenerInfo) {
	mux.HandleFunc("GET /api/v1/health", s.handleHealth)
	if li.kind == kindLoopback {
		mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	}
	mux.HandleFunc("POST /api/v1/pairing/complete", s.handlePairingComplete)
	mux.HandleFunc("POST /api/v1/auth/logout", s.handleLogout)
	mux.Handle("GET /api/v1/auth/me", s.authed(s.handleMe))
	mux.Handle("GET /api/v1/status", s.authed(s.handleStatus))
	mux.Handle("GET /api/v1/sessions", s.authed(s.handleListSessions))
	mux.Handle("POST /api/v1/sessions", s.authed(s.handleCreateSession))
	mux.Handle("GET /api/v1/sessions/{id}", s.authed(s.handleGetSession))
	mux.Handle("GET /api/v1/sessions/{id}/export", s.authed(s.handleExport))
	mux.Handle("POST /api/v1/sessions/{id}/{action}", s.authed(s.handleSessionAction))
	mux.Handle("GET /api/v1/ws", s.authed(s.handleWS))
	mux.Handle("GET /api/v1/lan", s.admin(s.handleGetLAN))
	mux.Handle("PUT /api/v1/lan", s.admin(s.handlePutLAN))
	mux.Handle("POST /api/v1/pairing", s.admin(s.handleCreatePairing))
	mux.Handle("GET /api/v1/devices", s.admin(s.handleListDevices))
	mux.Handle("DELETE /api/v1/devices/{id}", s.admin(s.handleRevokeDevice))
	if li.kind == kindLAN {
		mux.HandleFunc("GET /ca.crt", s.handleCACert)
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "no such endpoint")
	})
	mux.Handle("/", s.staticHandler())
}

// principal resolves the caller. The admin cookie is honoured only on the
// loopback listener and device cookies only on the LAN listener.
func (s *Server) principal(r *http.Request) (auth.Principal, error) {
	switch listenerOf(r).kind {
	case kindLoopback:
		c, err := r.Cookie(auth.AdminCookie)
		if err != nil {
			return auth.Principal{}, auth.ErrUnauthenticated
		}
		return s.deps.Auth.Admin(c.Value)
	case kindLAN:
		c, err := r.Cookie(auth.DeviceCookie)
		if err != nil {
			return auth.Principal{}, auth.ErrUnauthenticated
		}
		return s.deps.Auth.Device(r.Context(), c.Value)
	}
	return auth.Principal{}, auth.ErrUnauthenticated
}

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

func (s *Server) authed(h authedHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := s.principal(r)
		if err != nil {
			if errors.Is(err, auth.ErrUnauthenticated) {
				writeError(w, http.StatusUnauthorized, "unauthenticated", "sign in or pair this device first")
				return
			}
			s.writeDomainError(w, r, err)
			return
		}
		if !safeMethod(r.Method) && !auth.CheckCSRF(p, r.Header.Get(CSRFHeader)) {
			writeError(w, http.StatusForbidden, "csrf", "missing or invalid CSRF token")
			return
		}
		if listenerOf(r).kind == kindLAN {
			// Only authenticated use keeps phone access from idling out.
			s.lan.touch()
		}
		h(w, r, p)
	})
}

func (s *Server) admin(h authedHandler) http.Handler {
	return s.authed(func(w http.ResponseWriter, r *http.Request, p auth.Principal) {
		if p.Role != auth.RoleAdmin {
			writeError(w, http.StatusForbidden, "forbidden", "only the desktop UI on this computer can do this")
			return
		}
		h(w, r, p)
	})
}

func (s *Server) setCookie(w http.ResponseWriter, r *http.Request, name, value string, maxAge time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   int(maxAge.Seconds()),
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.loginLimiter.Allow(clientIP(r)) || !s.loginLimiter.Allow("global") {
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many attempts; wait a minute")
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	sess, err := s.deps.Auth.LoginAdmin(req.Token)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "bad_token", "the login link is invalid; use the link printed when DisplayLab started")
		return
	}
	s.setCookie(w, r, auth.AdminCookie, sess, auth.AdminSessionTTL)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	p, err := s.principal(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "not signed in")
		return
	}
	if !auth.CheckCSRF(p, r.Header.Get(CSRFHeader)) {
		writeError(w, http.StatusForbidden, "csrf", "missing or invalid CSRF token")
		return
	}
	if p.Role == auth.RoleAdmin {
		if c, err := r.Cookie(auth.AdminCookie); err == nil {
			s.deps.Auth.LogoutAdmin(c.Value)
		}
		s.setCookie(w, r, auth.AdminCookie, "", -time.Second)
		s.closeWS(func(c *wsConn) bool { return c.principal == p.ID }, websocket.StatusPolicyViolation, "signed out")
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func transportOf(r *http.Request) string {
	li := listenerOf(r)
	switch {
	case li.kind == kindLoopback:
		return "loopback"
	case li.insecure:
		return "lan-http-insecure"
	default:
		return "lan-https"
	}
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	writeJSON(w, http.StatusOK, map[string]any{
		"role":      p.Role,
		"name":      p.Name,
		"csrfToken": p.CSRFToken,
		"transport": transportOf(r),
		"insecure":  listenerOf(r).insecure,
	})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	active, _ := s.deps.Engine.Active()
	resp := map[string]any{
		"version":           s.cfg.Version,
		"time":              time.Now().UTC(),
		"activeSessionId":   active,
		"simulatorProfiles": simulator.Profiles(),
		"hardwareSupported": false,
		"epoch":             s.deps.Bus.Epoch(),
		"seq":               s.deps.Bus.Seq(),
	}
	if p.Role == auth.RoleAdmin {
		resp["lan"] = s.lan.status()
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request, _ auth.Principal) {
	list, err := s.deps.Store.ListSessions(r.Context(), 200)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if list == nil {
		list = []model.Session{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": list})
}

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	var req struct {
		measurement.GrayscaleRequest
		Start bool `json:"start"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	// A sweep that cannot start now would only leave an unused session.
	if _, busy := s.deps.Engine.Active(); req.Start && busy {
		s.writeDomainError(w, r, measurement.ErrBusy)
		return
	}
	sess, err := s.deps.Engine.CreateGrayscale(r.Context(), req.GrayscaleRequest, string(p.Role)+":"+p.Name)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if req.Start {
		started, err := s.deps.Engine.Start(r.Context(), sess.ID)
		if err != nil {
			// Another sweep won the race: drop the new session again.
			if aerr := s.deps.Engine.Abort(context.WithoutCancel(r.Context()), sess.ID); aerr != nil {
				s.log.Warn("could not abort a session that failed to start", "session", sess.ID, "err", aerr)
			}
			s.writeDomainError(w, r, err)
			return
		}
		sess = started
	}
	writeJSON(w, http.StatusCreated, sess)
}

// SessionDetail is the response of GET /api/v1/sessions/{id}.
type SessionDetail struct {
	Session      model.Session       `json:"session"`
	Measurements []model.Measurement `json:"measurements"`
	Transitions  []model.Transition  `json:"transitions"`
	Report       measurement.Report  `json:"report"`
	Active       bool                `json:"active"`
	Simulator    *simulator.Snapshot `json:"simulator"`
	// Live is the current step and latest reading while the session runs.
	Live *measurement.LiveSnapshot `json:"live"`
}

func (s *Server) sessionDetail(r *http.Request, id string) (SessionDetail, error) {
	ctx := r.Context()
	sess, err := s.deps.Store.GetSession(ctx, id)
	if err != nil {
		return SessionDetail{}, err
	}
	ms, err := s.deps.Store.Measurements(ctx, id)
	if err != nil {
		return SessionDetail{}, err
	}
	trs, err := s.deps.Store.Transitions(ctx, id)
	if err != nil {
		return SessionDetail{}, err
	}
	if ms == nil {
		ms = []model.Measurement{}
	}
	active, _ := s.deps.Engine.Active()
	d := SessionDetail{Session: sess, Measurements: ms, Transitions: trs, Report: measurement.Analyze(sess, ms), Active: active == id}
	if snap, ok := s.deps.Sims.Snapshot(id); ok {
		d.Simulator = &snap
	}
	if live, ok := s.deps.Engine.Live(id); ok {
		d.Live = &live
	}
	return d, nil
}

func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request, _ auth.Principal) {
	d, err := s.sessionDetail(r, r.PathValue("id"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// ExportVersion identifies the export file format.
const ExportVersion = 1

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request, _ auth.Principal) {
	d, err := s.sessionDetail(r, r.PathValue("id"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	type measurementWithReadings struct {
		model.Measurement
		Readings []model.Reading `json:"readings"`
	}
	out := make([]measurementWithReadings, 0, len(d.Measurements))
	for _, m := range d.Measurements {
		rs, err := s.deps.Store.Readings(r.Context(), m.ID)
		if err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		out = append(out, measurementWithReadings{Measurement: m, Readings: rs})
	}
	notice := ""
	if d.Session.Simulated {
		notice = "SIMULATED DATA: produced by the DisplayLab simulator, not measured on a real display."
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="displaylab-session-%s.json"`, d.Session.ID))
	writeJSON(w, http.StatusOK, map[string]any{
		"exportVersion": ExportVersion,
		"exportedAt":    time.Now().UTC(),
		"software":      s.cfg.Version,
		"simulated":     d.Session.Simulated,
		"notice":        notice,
		"session":       d.Session,
		"transitions":   d.Transitions,
		"measurements":  out,
		"report":        d.Report,
	})
}

func (s *Server) handleSessionAction(w http.ResponseWriter, r *http.Request, _ auth.Principal) {
	id := r.PathValue("id")
	var err error
	switch r.PathValue("action") {
	case "start", "resume":
		_, err = s.deps.Engine.Start(r.Context(), id)
	case "pause":
		err = s.deps.Engine.Pause(r.Context(), id)
	case "abort":
		err = s.deps.Engine.Abort(r.Context(), id)
	default:
		writeError(w, http.StatusNotFound, "not_found", "unknown action")
		return
	}
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	sess, err := s.deps.Store.GetSession(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) handleCreatePairing(w http.ResponseWriter, r *http.Request, _ auth.Principal) {
	st := s.lan.status()
	if !st.Enabled {
		writeError(w, http.StatusConflict, "lan_disabled", "enable LAN access before pairing a device")
		return
	}
	code, expires := s.deps.Auth.CreatePairingCode()
	url := st.URL + "/pair#code=" + code
	svg, err := qrSVG(url)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	resp := map[string]any{
		"url":       url,
		"expiresAt": expires.UTC(),
		"qrSvg":     "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(svg),
		"insecure":  st.Insecure,
	}
	if st.CADownloadURL != "" {
		caSVG, err := qrSVG(st.CADownloadURL)
		if err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		resp["caUrl"] = st.CADownloadURL
		resp["caQrSvg"] = "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(caSVG)
		resp["caFingerprint"] = st.CAFingerprint
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePairingComplete(w http.ResponseWriter, r *http.Request) {
	if listenerOf(r).kind != kindLAN {
		writeError(w, http.StatusForbidden, "lan_only", "pair from the phone over the LAN address")
		return
	}
	// Per address only: codes are 256-bit random and expire in minutes, so a
	// global limit would only let one LAN host block everyone's pairing.
	if !s.pairLimiter.Allow(clientIP(r)) {
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many attempts; wait a minute")
		return
	}
	var req struct {
		Code string `json:"code"`
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	d, token, err := s.deps.Auth.CompletePairing(r.Context(), req.Code, req.Name)
	switch {
	case errors.Is(err, auth.ErrBadCode):
		writeError(w, http.StatusUnauthorized, "bad_code", "the pairing code is invalid or expired; create a new one on the computer")
		return
	case errors.Is(err, auth.ErrBadName):
		writeError(w, http.StatusBadRequest, "bad_name", "device name must be at most 60 printable characters")
		return
	case err != nil:
		s.writeDomainError(w, r, err)
		return
	}
	s.setCookie(w, r, auth.DeviceCookie, token, auth.DeviceTokenTTL)
	s.deps.Bus.Publish("device.paired", map[string]any{"id": d.ID, "name": d.Name})
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request, _ auth.Principal) {
	ds, err := s.deps.Store.Devices(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if ds == nil {
		ds = []model.Device{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": ds})
}

func (s *Server) handleRevokeDevice(w http.ResponseWriter, r *http.Request, _ auth.Principal) {
	id := r.PathValue("id")
	if err := s.deps.Store.RevokeDevice(r.Context(), id, time.Now()); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.closeWS(func(c *wsConn) bool { return c.principal == id }, websocket.StatusPolicyViolation, "device revoked")
	s.deps.Bus.Publish("device.revoked", map[string]any{"id": id})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGetLAN(w http.ResponseWriter, r *http.Request, _ auth.Principal) {
	writeJSON(w, http.StatusOK, s.lan.statusWithCandidates())
}

func (s *Server) handlePutLAN(w http.ResponseWriter, r *http.Request, _ auth.Principal) {
	var req LANRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if !req.Enabled {
		s.lan.disable(r.Context(), "disabled_by_user")
		writeJSON(w, http.StatusOK, s.lan.statusWithCandidates())
		return
	}
	if err := s.lan.enable(r.Context(), req.LANSettings); err != nil {
		var ve *validationError
		if errors.As(err, &ve) {
			writeError(w, http.StatusBadRequest, "invalid_lan_settings", ve.Error())
			return
		}
		s.log.Error("enable LAN", "err", err)
		writeError(w, http.StatusInternalServerError, "lan_failed", "could not start the LAN listener: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.lan.statusWithCandidates())
}

func (s *Server) handleCACert(w http.ResponseWriter, r *http.Request) {
	pem := s.lan.caPEM()
	if pem == nil {
		writeError(w, http.StatusNotFound, "not_found", "no local CA in use")
		return
	}
	w.Header().Set("Content-Type", "application/x-x509-ca-cert")
	w.Header().Set("Content-Disposition", `attachment; filename="DisplayLab-local-CA.crt"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(pem)))
	_, _ = w.Write(pem)
}
