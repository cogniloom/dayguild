package httpapi

import (
	"encoding/json"
	"errors"
	"github.com/cogniloom/dayguild/internal/core"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func (s *Server) oauthConfig() core.OAuthConfig {
	return core.OAuthConfig{Issuer: s.config.PublicURL, Resource: s.config.PublicURL + "/mcp"}
}
func (s *Server) oauthEnabled() bool {
	u, _ := url.Parse(s.config.PublicURL)
	return s.secure || u.Hostname() == "localhost" || net.ParseIP(u.Hostname()) != nil && net.ParseIP(u.Hostname()).IsLoopback()
}
func oauthFailure(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	write(w, status, map[string]string{"error": code})
}
func oauthError(w http.ResponseWriter, e error) {
	var oe *core.OAuthError
	code := "server_error"
	status := 500
	if errors.As(e, &oe) {
		code = oe.Code
		status = 400
		if code == "invalid_client" {
			status = 401
		}
	}
	oauthFailure(w, status, code)
}
func (s *Server) oauthLimit(r *http.Request, kind string, n int) bool {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if host == "" {
		host = r.RemoteAddr
	}
	key := "oauth:" + kind + ":" + host
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	v := s.limits[key]
	if now.After(v.Reset) {
		v = limiter{Reset: now.Add(time.Minute)}
	}
	if v.Count >= n {
		return false
	}
	if len(s.limits) >= maxLoginLimiters {
		for k, v := range s.limits {
			if now.After(v.Reset) {
				delete(s.limits, k)
			}
		}
		if len(s.limits) >= maxLoginLimiters {
			return false
		}
	}
	v.Count++
	s.limits[key] = v
	return true
}
func (s *Server) oauthPublic(w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.Path
	if p != "/.well-known/oauth-protected-resource" && p != "/.well-known/oauth-protected-resource/mcp" && p != "/.well-known/oauth-authorization-server" && p != "/oauth/register" && p != "/oauth/token" && p != "/oauth/revoke" {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	if !s.oauthEnabled() {
		http.NotFound(w, r)
		return true
	}
	c := s.oauthConfig()
	if strings.HasPrefix(p, "/.well-known/") {
		if r.Method != "GET" {
			w.WriteHeader(405)
			return true
		}
		if p == "/.well-known/oauth-authorization-server" {
			write(w, 200, map[string]any{"authorization_response_iss_parameter_supported": true, "issuer": c.Issuer, "authorization_endpoint": c.Issuer + "/oauth/authorize", "token_endpoint": c.Issuer + "/oauth/token", "registration_endpoint": c.Issuer + "/oauth/register", "revocation_endpoint": c.Issuer + "/oauth/revoke", "response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code", "refresh_token"}, "token_endpoint_auth_methods_supported": []string{"none", "client_secret_post", "client_secret_basic"}, "code_challenge_methods_supported": []string{"S256"}, "scopes_supported": []string{"mcp:read", "mcp:write"}})
		} else {
			write(w, 200, map[string]any{"resource": c.Resource, "authorization_servers": []string{c.Issuer}, "scopes_supported": []string{"mcp:read", "mcp:write"}, "bearer_methods_supported": []string{"header"}})
		}
		return true
	}
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return true
	}
	count := 120
	if p == "/oauth/register" {
		count = 30
	}
	if !s.oauthLimit(r, p, count) {
		oauthFailure(w, 429, "temporarily_unavailable")
		return true
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if p == "/oauth/register" {
		ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if ct != "application/json" {
			oauthFailure(w, 400, "invalid_client_metadata")
			return true
		}
		var in core.OAuthClientInput
		d := json.NewDecoder(r.Body)
		if d.Decode(&in) != nil || d.Decode(new(any)) != io.EOF || len(in.RedirectURIs) > 8 {
			oauthFailure(w, 400, "invalid_client_metadata")
			return true
		}
		out, e := s.Service.OAuthRegisterClient(c, in)
		if e != nil {
			oauthError(w, e)
		} else {
			write(w, 201, out)
		}
		return true
	}
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ct != "application/x-www-form-urlencoded" || r.ParseForm() != nil {
		oauthFailure(w, 400, "invalid_request")
		return true
	}
	for _, v := range r.PostForm {
		if len(v) != 1 {
			oauthFailure(w, 400, "invalid_request")
			return true
		}
	}
	f := r.PostForm
	id, secret, method := f.Get("client_id"), f.Get("client_secret"), "none"
	if secret != "" {
		method = "client_secret_post"
	}
	if r.Header.Get("Authorization") != "" {
		a, b, ok := r.BasicAuth()
		if !ok || secret != "" {
			oauthFailure(w, 401, "invalid_client")
			return true
		}
		var e error
		a, e = url.QueryUnescape(a)
		if e != nil {
			oauthFailure(w, 401, "invalid_client")
			return true
		}
		b, e = url.QueryUnescape(b)
		if e != nil || id != "" && id != a {
			oauthFailure(w, 401, "invalid_client")
			return true
		}
		id, secret, method = a, b, "client_secret_basic"
	}
	if p == "/oauth/revoke" {
		if e := s.Service.OAuthRevoke(c, id, secret, method, f.Get("token")); e != nil {
			oauthError(w, e)
		} else {
			w.WriteHeader(200)
		}
		return true
	}
	out, e := s.Service.OAuthExchange(c, core.OAuthTokenInput{GrantType: f.Get("grant_type"), ClientID: id, ClientSecret: secret, ClientAuthMethod: method, Code: f.Get("code"), RedirectURI: f.Get("redirect_uri"), Resource: f.Get("resource"), CodeVerifier: f.Get("code_verifier"), RefreshToken: f.Get("refresh_token"), Scope: f.Get("scope")})
	if e != nil {
		oauthError(w, e)
	} else {
		write(w, 200, out)
	}
	return true
}

func (s *Server) oauthFailure(w http.ResponseWriter, status int, code string) {
	oauthFailure(w, status, code)
}
func (s *Server) oauthError(w http.ResponseWriter, err error) { oauthError(w, err) }
