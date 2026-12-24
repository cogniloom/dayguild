package httpapi

import (
	"encoding/json"
	"github.com/cogniloom/dayguild/internal/core"
	"net"
	"net/http"
	"strings"
	"time"
)

func (s *Server) identityPublic(w http.ResponseWriter, r *http.Request) bool {
	op := ""
	switch r.URL.Path {
	case "/api/auth/recovery/request":
		op = "request"
	case "/api/auth/identity/check":
		op = "check"
	case "/api/auth/identity/complete":
		op = "complete"
	default:
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return true
	}
	if r.Header.Get("Origin") != "" && r.Header.Get("Origin") != s.config.PublicURL {
		problem(w, core.Forbidden())
		return true
	}
	// Do not trust forwarding headers for rate-limit identity.
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if !s.securityAttempt("public-identity/" + op + "/" + host) {
		w.Header().Set("Retry-After", "60")
		problem(w, &core.Problem{Status: 429, Message: "Too many identity requests. Retry in one minute."})
		return true
	}
	select {
	case s.loginSlots <- struct{}{}:
		defer func() { <-s.loginSlots }()
	default:
		problem(w, &core.Problem{Status: 429, Message: "Identity service is busy. Retry shortly."})
		return true
	}
	raw, e := body(w, r)
	if e != nil {
		problem(w, e)
		return true
	}
	var a struct {
		Email    string `json:"email"`
		Purpose  string `json:"purpose"`
		Token    string `json:"token"`
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if e = d.Decode(&a); e != nil || len(a.Email) > 255 || len(a.Token) > 100 || len(a.Password) > 1024 || len(a.Code) > 80 {
		problem(w, core.Bad("Invalid identity request."))
		return true
	}
	switch op {
	case "request":
		// Normalize known/unknown account response time; SMTP runs out of band.
		minimum := time.NewTimer(200 * time.Millisecond)
		defer minimum.Stop()
		e = s.Service.RequestPasswordRecovery(a.Email)
		select {
		case <-r.Context().Done():
			return true
		case <-minimum.C:
		}
		if e != nil {
			problem(w, e)
		} else {
			write(w, 202, map[string]any{"accepted": true, "message": "If an active account matches, a recovery email will arrive shortly. Check your inbox and spam folder."})
		}
	case "check":
		var v any
		v, e = s.Service.CheckIdentityTicket(a.Purpose, a.Token)
		if e != nil {
			problem(w, e)
		} else {
			write(w, 200, v)
		}
	case "complete":
		e = s.Service.CompleteIdentityTicket(a.Purpose, a.Token, a.Password, a.Code)
		if e != nil {
			problem(w, e)
		} else {
			write(w, 200, map[string]bool{"completed": true, "signInRequired": true})
		}
	}
	return true
}
