package core

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" // RFC 6238 HMAC-SHA-1, not a password hash or signature.
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
)

type BrowserSession struct {
	Meta
	UserID      string        `json:"userId"`
	UserVersion int64         `json:"userVersion"`
	CSRF        string        `json:"csrf"`
	Expires     int64         `json:"expires"`
	UserAgent   string        `json:"userAgent"`
	Grant       *SessionGrant `json:"grant,omitempty"`
}
type authFactor struct {
	Meta
	Secret       string   `json:"secret"` // AES-GCM ciphertext, never serialized to an API.
	Enabled      bool     `json:"enabled"`
	PendingUntil int64    `json:"pendingUntil"`
	UserVersion  int64    `json:"userVersion"`
	LastStep     int64    `json:"lastStep"`
	Recovery     []string `json:"recovery"` // Domain-bound hashes, never raw codes.
	Failures     int      `json:"failures"`
	Window       int64    `json:"window"`
}

func (s *Service) sealFactor(user string, secret []byte) (string, error) {
	block, e := aes.NewCipher(s.SecurityKey)
	if e != nil {
		return "", fmt.Errorf("MFA encryption is not configured")
	}
	a, e := cipher.NewGCM(block)
	if e != nil {
		return "", e
	}
	nonce := make([]byte, a.NonceSize())
	if _, e = rand.Read(nonce); e != nil {
		return "", e
	}
	aad := []byte("strata/mfa/" + s.TenantID + "/" + user)
	return base64.RawStdEncoding.EncodeToString(a.Seal(nonce, nonce, secret, aad)), nil
}
func (s *Service) openFactor(user, sealed string) ([]byte, error) {
	raw, e := base64.RawStdEncoding.DecodeString(sealed)
	if e != nil {
		return nil, e
	}
	block, e := aes.NewCipher(s.SecurityKey)
	if e != nil {
		return nil, e
	}
	a, e := cipher.NewGCM(block)
	if e != nil {
		return nil, e
	}
	n := a.NonceSize()
	if len(raw) < n {
		return nil, fmt.Errorf("invalid MFA credential")
	}
	return a.Open(nil, raw[:n], raw[n:], []byte("strata/mfa/"+s.TenantID+"/"+user))
}
func totp(secret []byte, step int64, digits int) string {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, uint64(step))
	m := hmac.New(sha1.New, secret)
	_, _ = m.Write(b)
	h := m.Sum(nil)
	i := int(h[len(h)-1] & 15)
	v := binary.BigEndian.Uint32(h[i:i+4]) & 0x7fffffff
	mod := uint32(1000000)
	if digits == 8 {
		mod = 100000000
	}
	return fmt.Sprintf("%0*d", digits, v%mod)
}
func factorCode(secret []byte, code string, now, last int64) (int64, bool) {
	if len(code) != 6 {
		return 0, false
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	for _, delta := range []int64{0, -1, 1} {
		step := now/30 + delta
		if step <= last {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(totp(secret, step, 6)), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}
func recoveryHash(user, code string) string {
	code = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
	return HashToken("strata/recovery/" + user + "/" + code)
}
func (s *Service) checkFactor(f *authFactor, code string, now int64) error {
	if now-f.Window >= 60 {
		f.Window = now
		f.Failures = 0
	}
	if f.Failures >= 5 {
		return &Problem{429, "Too many verification attempts. Wait one minute."}
	}
	secret, e := s.openFactor(f.ID, f.Secret)
	if e != nil {
		return fmt.Errorf("cannot decrypt MFA credential")
	}
	if step, ok := factorCode(secret, strings.TrimSpace(code), now, f.LastStep); ok {
		f.LastStep = step
		f.Failures = 0
		return nil
	}
	wanted := recoveryHash(f.ID, code)
	for i, hash := range f.Recovery {
		if subtle.ConstantTimeCompare([]byte(wanted), []byte(hash)) == 1 {
			f.Recovery = append(f.Recovery[:i], f.Recovery[i+1:]...)
			f.Failures = 0
			return nil
		}
	}
	f.Failures++
	return &Problem{401, "Enter a valid, unused authenticator code or recovery code."}
}
func (s *Service) LoginWithFactor(email, password, code string) (*User, error) {
	u, e := s.verifyPassword(email, password)
	if e != nil {
		return nil, e
	}
	var resultErr error
	e = s.Store.Write(principal(u), func(t *Tx) error {
		current, e := get[User](t, "user", u.ID)
		if e != nil || !activeUser(current) || current.Version != u.Version {
			return &Problem{401, "Account changed. Sign in again."}
		}
		f, e := get[authFactor](t, "auth-factor", u.ID)
		if StatusOf(e) == 404 {
			return nil
		}
		if e != nil {
			return e
		}
		if !f.Enabled {
			return nil
		}
		if code == "" {
			return &Problem{401, "Authenticator code required. Enter your current code or a recovery code."}
		}
		resultErr = s.checkFactor(f, code, time.Now().Unix())
		t.silent = true
		// Persist failed attempts too; returning the verification error here would
		// roll back the rate-limit state and allow unlimited guesses.
		return t.put("auth-factor", f)
	})
	if e != nil {
		return nil, e
	}
	if resultErr != nil {
		return nil, resultErr
	}
	return u, nil
}
func (s *Service) Login(email, password string) (*User, error) {
	return s.LoginWithFactor(email, password, "")
}
func (s *Service) NewBrowserSession(u *User, agent string) (string, *BrowserSession, error) {
	return s.newBrowserSession(u, agent, nil)
}

func (s *Service) newBrowserSession(u *User, agent string, grant *SessionGrant) (string, *BrowserSession, error) {
	secret := Secret()
	if len(agent) > 240 {
		agent = agent[:240]
	}
	session := &BrowserSession{Meta: Meta{ID: HashToken(secret)}, UserID: u.ID, UserVersion: u.Version, CSRF: Secret(), Expires: time.Now().Add(24 * time.Hour).Unix(), UserAgent: agent, Grant: grant}
	if grant != nil && grant.Expires < session.Expires {
		session.Expires = grant.Expires
	}
	e := s.Store.Write(principal(u), func(t *Tx) error {
		current, e := get[User](t, "user", u.ID)
		if e != nil || !activeUser(current) || current.Version != u.Version {
			return Forbidden()
		}
		n, own := 0, 0
		for _, old := range all[BrowserSession](t, "browser-session") {
			if old.Expires < time.Now().Unix() {
				if e = t.remove("browser-session", old.ID, old.Version); e != nil {
					return e
				}
				continue
			}
			n++
			if old.UserID == u.ID {
				own++
			}
		}
		if n >= 10000 || own >= 50 {
			return &Problem{429, "Active session capacity reached. Revoke an older session."}
		}
		t.silent = true
		return t.put("browser-session", session)
	})
	return secret, session, e
}
func (s *Service) BrowserIdentity(token string) (Principal, *BrowserSession, error) {
	return s.browserSessionIdentity(HashToken(token), true)
}

func (s *Service) browserSessionIdentity(id string, external bool) (Principal, *BrowserSession, error) {
	var p Principal
	var session *BrowserSession
	e := s.Store.Read(func(t *Tx) error {
		var e error
		session, e = get[BrowserSession](t, "browser-session", id)
		if e != nil || session.Expires <= time.Now().Unix() {
			return &Problem{401, "Session expired. Sign in again."}
		}
		u, e := get[User](t, "user", session.UserID)
		if e != nil || !activeUser(u) || u.Version != session.UserVersion {
			return &Problem{401, "Session expired. Sign in again."}
		}
		p = principal(u)
		p.SessionID = session.ID
		p.TenantID = s.TenantID
		return nil
	})
	if e == nil && session.Grant != nil {
		p.LinkedSession = true
		if !external || s.ValidateSessionGrant == nil || s.ValidateSessionGrant(session.Grant) != nil {
			return Principal{}, nil, &Problem{401, "Workspace sign-in expired. Sign in again."}
		}
	}
	return p, session, e
}
func (s *Service) RevokeBrowserSession(p Principal, id string) error {
	return s.Store.Write(p, func(t *Tx) error {
		old, e := get[BrowserSession](t, "browser-session", id)
		if StatusOf(e) == 404 {
			return nil
		}
		if e != nil {
			return e
		}
		if old.UserID != p.ID {
			return Forbidden()
		}
		t.silent = true
		return t.remove("browser-session", id, old.Version)
	})
}
func revokeUserCredentials(t *Tx, user string) error {
	for _, tok := range all[Token](t, "token") {
		if tok.UserID == user {
			if e := t.remove("token", tok.ID, tok.Version); e != nil {
				return e
			}
		}
	}
	for _, sess := range all[BrowserSession](t, "browser-session") {
		if sess.UserID == user {
			if e := t.remove("browser-session", sess.ID, sess.Version); e != nil {
				return e
			}
		}
	}
	return nil
}
func (s *Service) SecurityCommand(p Principal, op string, data json.RawMessage) (any, error) {
	if s.Store.guild != nil && (op != "security.status" && op != "security.sessions" && op != "security.sessions.revoke") {
		return nil, Forbidden()
	}
	if p.ID == "" {
		return nil, Forbidden()
	}
	if e := s.checkIdentity(p); e != nil {
		return nil, e
	}
	if op == "security.status" {
		out := map[string]any{"mfaEnabled": false, "recoveryRemaining": 0, "encryptionReady": len(s.SecurityKey) == 32, "tenantId": s.TenantID}
		e := s.Store.Read(func(t *Tx) error {
			f, e := get[authFactor](t, "auth-factor", p.ID)
			if StatusOf(e) == 404 {
				return nil
			}
			if e != nil {
				return e
			}
			out["mfaEnabled"] = f.Enabled
			out["recoveryRemaining"] = len(f.Recovery)
			return nil
		})
		return out, e
	}
	// Credentials cannot be administered through bearer tokens, even admin tokens.
	if p.SessionID == "" || p.TokenScope != "" {
		return nil, Forbidden()
	}
	if op == "security.sessions" {
		out := []map[string]any{}
		e := s.Store.Read(func(t *Tx) error {
			rows := all[BrowserSession](t, "browser-session")
			sort.Slice(rows, func(i, j int) bool { return rows[i].CreatedAt > rows[j].CreatedAt })
			for _, v := range rows {
				if v.UserID == p.ID && v.Expires > time.Now().Unix() {
					out = append(out, map[string]any{"id": v.ID, "createdAt": v.CreatedAt, "expiresAt": time.Unix(v.Expires, 0).UTC().Format(time.RFC3339), "userAgent": v.UserAgent, "current": v.ID == p.SessionID})
				}
			}
			return nil
		})
		return out, e
	}
	if op == "security.sessions.revoke" {
		a, e := input[struct {
			ID string `json:"id"`
		}](data)
		if e != nil {
			return nil, e
		}
		e = s.RevokeBrowserSession(p, a.ID)
		return map[string]bool{"revoked": e == nil}, e
	}
	a, e := input[struct {
		Password    string `json:"password"`
		NewPassword string `json:"newPassword"`
		Code        string `json:"code"`
	}](data)
	if e != nil {
		return nil, e
	}
	if len(a.Code) > 80 || len(a.Password) > 1024 || len(a.NewPassword) > 1024 {
		return nil, Bad("Invalid verification code.")
	}
	var user *User
	e = s.Store.Read(func(t *Tx) error { var e error; user, e = get[User](t, "user", p.ID); return e })
	if e != nil {
		return nil, e
	}
	if op != "security.mfa.confirm" && !CheckPassword(a.Password, user.PasswordHash) {
		return nil, Bad("Current password is incorrect.")
	}
	hash := ""
	if op == "security.password" {
		hash, e = PasswordHash(a.NewPassword)
		if e != nil {
			return nil, e
		}
	}
	var result any = map[string]bool{"ok": true}
	var verificationErr error
	e = s.Store.Write(p, func(t *Tx) error {
		u, e := get[User](t, "user", p.ID)
		if e != nil || !activeUser(u) || u.Version != user.Version {
			return Forbidden()
		}
		current, e := get[BrowserSession](t, "browser-session", p.SessionID)
		if e != nil || current.UserID != u.ID || current.UserVersion != u.Version || current.Expires <= time.Now().Unix() {
			return Forbidden()
		}
		f, e := get[authFactor](t, "auth-factor", p.ID)
		if StatusOf(e) == 404 {
			f = &authFactor{Meta: Meta{ID: p.ID}, LastStep: -1}
		} else if e != nil {
			return e
		}
		now := time.Now().Unix()
		if op == "security.mfa.begin" {
			if f.Enabled {
				return Bad("MFA is already enabled. Disable it before replacing the authenticator.")
			}
			secret := make([]byte, 20)
			if _, e = rand.Read(secret); e != nil {
				return e
			}
			f.Secret, e = s.sealFactor(u.ID, secret)
			if e != nil {
				return e
			}
			f.UserVersion = u.Version
			f.PendingUntil = now + 600
			f.LastStep = -1
			f.Failures = 0
			f.Window = now
			encoded := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret)
			label := s.WorkspaceName
			if label == "" {
				label = "Strata"
			}
			label += " (" + s.TenantID + "):" + u.Email
			q := url.Values{"secret": {encoded}, "issuer": {"Strata"}, "algorithm": {"SHA1"}, "digits": {"6"}, "period": {"30"}}
			result = map[string]any{"secret": encoded, "uri": "otpauth://totp/" + url.PathEscape(label) + "?" + q.Encode(), "expiresAt": f.PendingUntil}
			t.silent = true
			return t.put("auth-factor", f)
		}
		if op == "security.mfa.confirm" {
			if f.Enabled || f.PendingUntil < now || f.Secret == "" || f.UserVersion != u.Version {
				return Bad("Authenticator setup expired. Start it again.")
			}
			verificationErr = s.checkFactor(f, a.Code, now)
			if verificationErr != nil {
				t.silent = true
				return t.put("auth-factor", f)
			}
			codes := []string{}
			f.Recovery = []string{}
			for i := 0; i < 10; i++ {
				code := Secret()[:32]
				display := code[:8] + "-" + code[8:16] + "-" + code[16:24] + "-" + code[24:]
				codes = append(codes, display)
				f.Recovery = append(f.Recovery, recoveryHash(u.ID, display))
			}
			f.Enabled = true
			f.PendingUntil = 0
			result = map[string]any{"enabled": true, "recoveryCodes": codes, "reauthenticate": true}
		} else if op == "security.password" || op == "security.mfa.disable" {
			if f.Enabled {
				verificationErr = s.checkFactor(f, a.Code, now)
				if verificationErr != nil {
					t.silent = true
					return t.put("auth-factor", f)
				}
			}
			if op == "security.password" {
				u.PasswordHash = hash
			} else {
				f.Enabled = false
				f.Secret = ""
				f.Recovery = nil
				f.PendingUntil = 0
			}
			result = map[string]bool{"ok": true, "reauthenticate": true}
		} else {
			return Bad("Unknown security command.")
		}
		if e = t.put("user", u); e != nil {
			return e
		}
		if e = t.put("auth-factor", f); e != nil {
			return e
		}
		if e = revokeUserCredentials(t, u.ID); e != nil {
			return e
		}
		t.event(op, u.ID, "Account security changed; sessions and API tokens revoked", nil)
		return nil
	})
	if e != nil {
		return nil, e
	}
	if verificationErr != nil {
		if StatusOf(verificationErr) == 401 {
			return nil, Bad(verificationErr.Error())
		}
		return nil, verificationErr
	}
	return result, nil
}
