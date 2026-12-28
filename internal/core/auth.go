package core

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const passwordIterations = 600000

// PBKDF2SHA256 derives one 32-byte block. Test vectors are included in auth_test.go.
func PBKDF2SHA256(password, salt []byte, iterations int) []byte {
	mac := hmac.New(sha256.New, password)
	_, _ = mac.Write(salt)
	var block [4]byte
	binary.BigEndian.PutUint32(block[:], 1)
	_, _ = mac.Write(block[:])
	u := mac.Sum(nil)
	out := append([]byte(nil), u...)
	for i := 1; i < iterations; i++ {
		mac.Reset()
		_, _ = mac.Write(u)
		u = mac.Sum(u[:0])
		for j := range out {
			out[j] ^= u[j]
		}
	}
	return out
}
func PasswordHash(password string) (string, error) {
	if len(password) < 16 || len(password) > 1024 {
		return "", Bad("Use a password of 16–1024 characters.")
	}
	salt := make([]byte, 24)
	if _, e := rand.Read(salt); e != nil {
		return "", e
	}
	h := PBKDF2SHA256([]byte(password), salt, passwordIterations)
	return fmt.Sprintf("pbkdf2-sha256$%d$%x$%x", passwordIterations, salt, h), nil
}
func CheckPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iterations, e := strconv.Atoi(parts[1])
	if e != nil || iterations < 10000 || iterations > 2000000 {
		return false
	}
	salt, e := hex.DecodeString(parts[2])
	if e != nil || len(salt) < 16 {
		return false
	}
	expected, e := hex.DecodeString(parts[3])
	if e != nil || len(expected) != 32 {
		return false
	}
	actual := PBKDF2SHA256([]byte(password), salt, iterations)
	return subtle.ConstantTimeCompare(expected, actual) == 1
}
func Secret() string {
	var b [32]byte
	if _, e := rand.Read(b[:]); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b[:])
}
func HashToken(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func principal(u *User) Principal {
	return Principal{ID: u.ID, Name: u.Name, Email: u.Email, Role: u.Role, IdentityRole: u.Role, UserVersion: u.Version,
		ReviewerProjectID: u.ReviewerProjectID, SourceAccess: u.SourceAccess}
}
func (s *Service) EnsureAdmin(email, name, password string) error {
	exists := false
	e := s.Store.Read(func(t *Tx) error { exists = len(all[User](t, "user")) > 0; return nil })
	if e != nil || exists {
		return e
	}
	if !validateEmail(email) {
		return errors.New("STRATA_ADMIN_EMAIL must be a valid email address")
	}
	hash, e := PasswordHash(password)
	if e != nil {
		return e
	}
	return s.Store.Write(Principal{ID: "system", Name: "System", Role: "admin"}, func(t *Tx) error {
		if len(all[User](t, "user")) > 0 {
			return nil
		}
		u := &User{Meta: Meta{ID: "admin"}, Name: name, Email: strings.ToLower(email), Role: "admin", PasswordHash: hash}
		if e := t.put("user", u); e != nil {
			return e
		}
		t.event("admin.created", u.ID, u.Name, nil)
		return nil
	})
}
func (s *Service) verifyPassword(email, password string) (*User, error) {
	var found *User
	s.Store.Read(func(t *Tx) error {
		for _, u := range all[User](t, "user") {
			if strings.EqualFold(strings.TrimSpace(email), u.Email) {
				found = u
				break
			}
		}
		return nil
	})
	if len(password) > 1024 {
		return nil, &Problem{401, "Invalid email or password."}
	}
	if found == nil {
		_ = PBKDF2SHA256([]byte(password), []byte("strata-fixed-timing-salt-24"), passwordIterations)
		return nil, &Problem{401, "Invalid email or password."}
	}
	if !CheckPassword(password, found.PasswordHash) || !activeUser(found) {
		return nil, &Problem{401, "Invalid email or password."}
	}
	return found, nil
}
func (s *Service) SessionUser(id string, version int64) (Principal, error) {
	var out Principal
	err := s.Store.Read(func(t *Tx) error {
		u, e := get[User](t, "user", id)
		if e != nil || !activeUser(u) || u.Version != version {
			return &Problem{401, "Session expired. Please sign in again."}
		}
		out = principal(u)
		return nil
	})
	return out, err
}
func (s *Service) Bearer(token string) (Principal, error) {
	var out Principal
	hash := HashToken(token)
	err := s.Store.Read(func(t *Tx) error {
		for _, tok := range all[Token](t, "token") {
			if subtle.ConstantTimeCompare([]byte(hash), []byte(tok.Hash)) != 1 {
				continue
			}
			expiry, e := time.Parse(time.RFC3339, tok.ExpiresAt)
			if e != nil || time.Now().After(expiry) {
				break
			}
			u, e := get[User](t, "user", tok.UserID)
			if e != nil || !activeUser(u) || u.Role == "reviewer" {
				break
			}
			out = principal(u)
			out.TokenScope = tok.Scope
			out.TokenID = tok.ID
			if tok.Scope == "read" {
				out.Role = "viewer"
			} else if tok.Scope == "write" && out.Role == "admin" {
				out.Role = "editor"
			}
			return nil
		}
		return &Problem{401, "Invalid or expired API token."}
	})
	return out, err
}
func (s *Service) AuthCommand(p Principal, op string, data json.RawMessage) (any, error) {
	if s.Store.guild != nil && op == "users.save" {
		return nil, &Problem{403, "This Guild uses Dayguild accounts. The Guild owner can invite or remove members under Your guild → Members."}
	}
	if p.LinkedSession {
		return nil, &Problem{403, "Sign in locally before managing credentials or accounts."}
	}
	if e := requireAdmin(p); e != nil {
		return nil, e
	}
	var result any
	e := s.Store.Write(p, func(t *Tx) error {
		switch op {
		case "users.save":
			a, e := input[struct {
				ID       string `json:"id"`
				Version  int64  `json:"version"`
				Name     string `json:"name"`
				Email    string `json:"email"`
				Role     string `json:"role"`
				Password string `json:"password"`
				Disabled bool   `json:"disabled"`
			}](data)
			if e != nil {
				return e
			}
			if !text(a.Name, 120) || !validateEmail(a.Email) || (a.Role != "admin" && a.Role != "editor" && a.Role != "viewer" && a.Role != "member") {
				return Bad("Provide a name, email and valid workspace role.")
			}
			var old *User
			if a.ID != "" {
				old, e = get[User](t, "user", a.ID)
				if e != nil {
					return e
				}
			}
			for _, u := range all[User](t, "user") {
				if u.ID != a.ID && strings.EqualFold(u.Email, a.Email) {
					return Bad("This email already has an account.")
				}
			}
			u := &User{Meta: Meta{ID: a.ID, Version: a.Version}, Name: a.Name, Email: strings.ToLower(a.Email), Role: a.Role, Disabled: a.Disabled}
			if old != nil {
				u.PasswordHash = old.PasswordHash
				u.MembershipKind = old.MembershipKind
				u.MembershipExpiresAt = old.MembershipExpiresAt
			}
			if u.Role == "admin" && (u.MembershipKind == "guest" || u.MembershipExpiresAt != "") {
				return Bad("Administrators require a non-expiring employee membership.")
			}
			if a.Password != "" || old == nil {
				u.PasswordHash, e = PasswordHash(a.Password)
				if e != nil {
					return e
				}
			}
			if old != nil && old.Role == "admin" && !old.Disabled && (a.Disabled || a.Role != "admin") {
				admins := 0
				for _, v := range all[User](t, "user") {
					if permanentAdmin(v) {
						admins++
					}
				}
				if admins <= 1 {
					return Bad("The last active administrator cannot be disabled or demoted.")
				}
			}
			if e = t.put("user", u); e != nil {
				return e
			}
			if old != nil {
				if e = revokeUserCredentials(t, u.ID); e != nil {
					return e
				}
			}
			t.event("user.saved", u.ID, u.Name, nil)
			u.PasswordHash = ""
			result = u
		case "tokens.create":
			a, e := input[struct {
				Name  string `json:"name"`
				Scope string `json:"scope"`
				Days  int    `json:"days"`
			}](data)
			if e != nil {
				return e
			}
			if !text(a.Name, 120) || a.Days < 1 || a.Days > 365 || (a.Scope != "read" && a.Scope != "write" && a.Scope != "admin") {
				return Bad("Specify a token name, scope (read/write/admin), and lifetime of 1–365 days.")
			}
			secret := "st_" + Secret()
			if s.Store.guild != nil {
				secret = "dg." + s.TenantID + "." + secret
			}
			tok := &Token{Name: a.Name, UserID: p.ID, Scope: a.Scope, Hash: HashToken(secret), ExpiresAt: time.Now().UTC().AddDate(0, 0, a.Days).Format(time.RFC3339)}
			if e = t.put("token", tok); e != nil {
				return e
			}
			t.event("token.created", tok.ID, tok.Name, map[string]string{"scope": tok.Scope})
			tok.Hash = ""
			result = map[string]any{"token": tok, "secret": secret}
		case "tokens.delete":
			a, e := input[struct {
				ID      string `json:"id"`
				Version int64  `json:"version"`
			}](data)
			if e != nil {
				return e
			}
			tok, e := get[Token](t, "token", a.ID)
			if e != nil {
				return e
			}
			if e = t.remove("token", a.ID, a.Version); e != nil {
				return e
			}
			t.event("token.revoked", a.ID, tok.Name, nil)
			result = map[string]bool{"revoked": true}
		default:
			return Bad("Unknown authentication command.")
		}
		return nil
	})
	return result, e
}

// LocalIdentity revalidates a local account for integration handshakes and grants.
// Password material is never returned.
func (s *Service) LocalIdentity(id string) (Principal, int64, error) {
	var p Principal
	var version int64
	err := s.Store.Read(func(t *Tx) error {
		u, e := get[User](t, "user", id)
		if e != nil || !activeUser(u) {
			return Forbidden()
		}
		p = principal(u)
		version = u.Version
		return nil
	})
	return p, version, err
}
