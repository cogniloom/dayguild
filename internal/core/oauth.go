package core

import (
	"crypto/sha256"
	"encoding/base64"
	"net/url"
	"strings"
	"time"
)

type OAuthConfig struct{ Issuer, Resource string }
type OAuthClientInput struct {
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
}
type OAuthClient struct {
	ClientID                string   `json:"client_id"`
	ClientSecret            string   `json:"client_secret,omitempty"`
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
}
type OAuthAuthorizationInput struct{ ClientID, RedirectURI, Resource, Scope, CodeChallenge string }
type OAuthTokenInput struct{ GrantType, ClientID, Code, RedirectURI, Resource, CodeVerifier, RefreshToken, Scope, ClientSecret, ClientAuthMethod string }
type OAuthTokenResult struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
}
type OAuthError struct {
	*Problem
	Code string
}

func oauthErr(code string) error { return &OAuthError{&Problem{400, "OAuth request rejected."}, code} }

type oauthClient struct {
	Meta
	Client     OAuthClient
	SecretHash string
}
type oauthCode struct {
	Meta
	OAuthAuthorizationInput
	UserID      string
	UserVersion int64
	Expires     int64
	Used        bool
}
type oauthGrant struct {
	Meta
	ClientID, Resource, Scope, UserID, TokenID, AccessHash, RefreshHash string
	UserVersion, AccessExpires, RefreshExpires                          int64
	UsedRefresh                                                         []string
	Revoked                                                             bool
}

func oauthCallback(raw string) bool {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.Host != "chatgpt.com" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" {
		return false
	}
	if u.Path == "/connector_platform_oauth_redirect" {
		return true
	}
	p := strings.TrimPrefix(u.Path, "/connector/oauth/")
	return p != u.Path && p != "" && !strings.Contains(p, "/")
}
func oauthLookup(t *Tx, id string) (*OAuthClient, error) {
	if id == "https://chatgpt.com/oauth/client.json" {
		return &OAuthClient{ClientID: id, ClientName: "ChatGPT", RedirectURIs: []string{"https://chatgpt.com/connector_platform_oauth_redirect"}, TokenEndpointAuthMethod: "none"}, nil
	}
	p := strings.TrimSuffix(strings.TrimPrefix(id, "https://chatgpt.com/oauth/"), "/client.json")
	if id == "https://chatgpt.com/oauth/"+p+"/client.json" && p != "" && !strings.ContainsAny(p, "/?#%") {
		return &OAuthClient{ClientID: id, ClientName: "ChatGPT", RedirectURIs: []string{"https://chatgpt.com/connector/oauth/" + p}, TokenEndpointAuthMethod: "none"}, nil
	}
	v, e := get[oauthClient](t, "oauthClient", id)
	if e != nil {
		return nil, oauthErr("invalid_client")
	}
	c := v.Client
	c.ClientSecret = ""
	return &c, nil
}
func (s *Service) OAuthRegisterClient(c OAuthConfig, in OAuthClientInput) (*OAuthClient, error) {
	if len(in.ClientName) > 120 || len(in.RedirectURIs) < 1 || len(in.RedirectURIs) > 8 {
		return nil, oauthErr("invalid_client_metadata")
	}
	for _, r := range in.RedirectURIs {
		if !oauthCallback(r) {
			return nil, oauthErr("invalid_redirect_uri")
		}
	}
	m := in.TokenEndpointAuthMethod
	if m == "" {
		m = "none"
	}
	if m != "none" && m != "client_secret_post" && m != "client_secret_basic" {
		return nil, oauthErr("invalid_client_metadata")
	}
	out := OAuthClient{ClientID: ID(), ClientName: in.ClientName, RedirectURIs: in.RedirectURIs, TokenEndpointAuthMethod: m}
	v := &oauthClient{Client: out}
	v.ID = out.ClientID
	if m != "none" {
		out.ClientSecret = Secret()
		v.SecretHash = HashToken(out.ClientSecret)
	}
	e := s.Store.Write(Principal{}, func(t *Tx) error {
		t.silent = true
		if len(all[oauthClient](t, "oauthClient")) >= 10000 {
			return oauthErr("temporarily_unavailable")
		}
		return t.put("oauthClient", v)
	})
	return &out, e
}
func (s *Service) OAuthClient(c OAuthConfig, id string) (out *OAuthClient, e error) {
	e = s.Store.Read(func(t *Tx) error { out, e = oauthLookup(t, id); return e })
	return
}
func oauthScope(scope string) (string, error) {
	r, w := false, false
	for _, v := range strings.Fields(scope) {
		switch v {
		case "mcp:read":
			r = true
		case "mcp:write":
			w = true
		default:
			return "", oauthErr("invalid_scope")
		}
	}
	if !r && !w {
		return "", oauthErr("invalid_scope")
	}
	if r && w {
		return "mcp:read mcp:write", nil
	}
	if w {
		return "mcp:write", nil
	}
	return "mcp:read", nil
}
func oauthPKCE(v string) bool {
	if len(v) < 43 || len(v) > 128 {
		return false
	}
	for _, r := range v {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-._~", r)) {
			return false
		}
	}
	return true
}
func (s *Service) OAuthAuthorize(c OAuthConfig, p Principal, in OAuthAuthorizationInput) (string, error) {
	code := Secret()
	e := s.Store.Write(p, func(t *Tx) error {
		t.silent = true
		cl, e := oauthLookup(t, in.ClientID)
		if e != nil {
			return e
		}
		ok := false
		for _, r := range cl.RedirectURIs {
			ok = ok || r == in.RedirectURI
		}
		if !ok || in.Resource != c.Resource || c.Resource == "" || !oauthPKCE(in.CodeChallenge) || len(in.CodeChallenge) != 43 {
			return oauthErr("invalid_request")
		}
		scope, e := oauthScope(in.Scope)
		if e != nil {
			return e
		}
		in.Scope = scope
		sess, e := get[BrowserSession](t, "browser-session", p.SessionID)
		if e != nil || sess.Grant != nil || sess.UserID != p.ID || sess.Expires <= time.Now().Unix() || p.LinkedSession || p.TokenScope != "" {
			return Forbidden()
		}
		u, e := get[User](t, "user", p.ID)
		if e != nil || !activeUser(u) || u.Version != sess.UserVersion {
			return Forbidden()
		}
		if strings.Contains(scope, "mcp:write") && !principal(u).CanWrite() {
			return oauthErr("invalid_scope")
		}
		return t.put("oauthCode", &oauthCode{Meta: Meta{ID: HashToken(code)}, OAuthAuthorizationInput: in, UserID: u.ID, UserVersion: u.Version, Expires: time.Now().Add(5 * time.Minute).Unix()})
	})
	return code, e
}
func oauthAuthenticate(t *Tx, in OAuthTokenInput) error {
	cl, e := oauthLookup(t, in.ClientID)
	if e != nil {
		return e
	}
	if cl.TokenEndpointAuthMethod == "none" {
		if in.ClientSecret != "" || in.ClientAuthMethod != "" && in.ClientAuthMethod != "none" {
			return oauthErr("invalid_client")
		}
		return nil
	}
	v, e := get[oauthClient](t, "oauthClient", in.ClientID)
	if e != nil || in.ClientAuthMethod != cl.TokenEndpointAuthMethod || HashToken(in.ClientSecret) != v.SecretHash {
		return oauthErr("invalid_client")
	}
	return nil
}
func oauthValid(t *Tx, g *oauthGrant) bool {
	u, e := get[User](t, "user", g.UserID)
	if e != nil || !activeUser(u) || u.Version != g.UserVersion || g.Revoked {
		return false
	}
	_, e = get[Token](t, "token", g.TokenID)
	return e == nil
}
func (s *Service) OAuthExchange(c OAuthConfig, in OAuthTokenInput) (*OAuthTokenResult, error) {
	var out *OAuthTokenResult
	var rejected error
	e := s.Store.Write(Principal{}, func(t *Tx) error {
		t.silent = true
		if e := oauthAuthenticate(t, in); e != nil {
			return e
		}
		now := time.Now().Unix()
		var g *oauthGrant
		switch in.GrantType {
		case "authorization_code":
			v, e := get[oauthCode](t, "oauthCode", HashToken(in.Code))
			h := sha256.Sum256([]byte(in.CodeVerifier))
			if e != nil || v.Used || v.Expires <= now || v.ClientID != in.ClientID || v.RedirectURI != in.RedirectURI || v.Resource != c.Resource || in.Resource != c.Resource || !oauthPKCE(in.CodeVerifier) || base64.RawURLEncoding.EncodeToString(h[:]) != v.CodeChallenge {
				return oauthErr("invalid_grant")
			}
			u, e := get[User](t, "user", v.UserID)
			if e != nil || !activeUser(u) || u.Version != v.UserVersion {
				return oauthErr("invalid_grant")
			}
			v.Used = true
			if e = t.put("oauthCode", v); e != nil {
				return e
			}
			tok := &Token{Name: "OAuth: " + in.ClientID, UserID: u.ID, Scope: "read", Hash: "oauth-unusable", ExpiresAt: time.Now().Add(30 * 24 * time.Hour).UTC().Format(time.RFC3339)}
			if strings.Contains(v.Scope, "mcp:write") {
				tok.Scope = "write"
			}
			if e = t.put("token", tok); e != nil {
				return e
			}
			g = &oauthGrant{ClientID: in.ClientID, Resource: c.Resource, Scope: v.Scope, UserID: u.ID, UserVersion: u.Version, TokenID: tok.ID}
		case "refresh_token":
			for _, v := range all[oauthGrant](t, "oauthGrant") {
				if v.ClientID != in.ClientID {
					continue
				}
				for _, old := range v.UsedRefresh {
					if old == HashToken(in.RefreshToken) {
						v.Revoked = true
						rejected = oauthErr("invalid_grant")
						return t.put("oauthGrant", v)
					}
				}
				if v.RefreshHash == HashToken(in.RefreshToken) {
					g = v
				}
			}
			if g == nil || !oauthValid(t, g) || g.RefreshExpires <= now || (in.Resource != "" && in.Resource != c.Resource) || g.Resource != c.Resource {
				return oauthErr("invalid_grant")
			}
			if in.Scope != "" {
				scope, e := oauthScope(in.Scope)
				if e != nil {
					return e
				}
				for _, v := range strings.Fields(scope) {
					if !strings.Contains(g.Scope, v) {
						return oauthErr("invalid_scope")
					}
				}
				g.Scope = scope
			}
			g.UsedRefresh = append(g.UsedRefresh, g.RefreshHash)
		default:
			return oauthErr("unsupported_grant_type")
		}
		out = &OAuthTokenResult{AccessToken: "oa_" + Secret(), RefreshToken: "or_" + Secret(), TokenType: "Bearer", ExpiresIn: 3600, Scope: g.Scope}
		g.AccessHash = HashToken(out.AccessToken)
		g.RefreshHash = HashToken(out.RefreshToken)
		g.AccessExpires = now + 3600
		g.RefreshExpires = now + 30*86400
		return t.put("oauthGrant", g)
	})
	if e == nil {
		e = rejected
	}
	return out, e
}
func (s *Service) OAuthBearer(c OAuthConfig, token string) (p Principal, e error) {
	e = s.Store.Read(func(t *Tx) error {
		for _, g := range all[oauthGrant](t, "oauthGrant") {
			if g.AccessHash != HashToken(token) || g.Resource != c.Resource || g.AccessExpires <= time.Now().Unix() || !oauthValid(t, g) {
				continue
			}
			u, _ := get[User](t, "user", g.UserID)
			p = principal(u)
			p.TokenID = g.TokenID
			p.TokenScope = "read"
			p.Role = "viewer"
			if strings.Contains(g.Scope, "mcp:write") {
				p.TokenScope = "write"
				p.Role = u.Role
				if p.Role == "admin" {
					p.Role = "editor"
				}
			}
			return nil
		}
		return &Problem{401, "Invalid OAuth access token."}
	})
	return
}
func (s *Service) OAuthRevoke(c OAuthConfig, id, secret, method, token string) error {
	return s.Store.Write(Principal{}, func(t *Tx) error {
		t.silent = true
		if e := oauthAuthenticate(t, OAuthTokenInput{ClientID: id, ClientSecret: secret, ClientAuthMethod: method}); e != nil {
			return e
		}
		for _, g := range all[oauthGrant](t, "oauthGrant") {
			if g.ClientID == id && (g.AccessHash == HashToken(token) || g.RefreshHash == HashToken(token)) {
				g.Revoked = true
				if e := t.put("oauthGrant", g); e != nil {
					return e
				}
			}
		}
		return nil
	})
}
