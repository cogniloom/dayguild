package core

import (
	"bytes"
	"encoding/base32"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const accountTestPassword = "Only-a-fixture-password-2026!"

func securityFixture(t *testing.T) (*Service, Principal, string) {
	t.Helper()
	s, _ := setup(t)
	s.TenantID = "alpha"
	s.WorkspaceName = "Alpha workspace"
	s.SecurityKey = bytes.Repeat([]byte{0x37}, 32)
	hash, e := PasswordHash(accountTestPassword)
	if e != nil {
		t.Fatal(e)
	}
	_ = s.Store.Write(admin, func(tx *Tx) error {
		u, e := get[User](tx, "user", "admin")
		if e != nil {
			return e
		}
		u.PasswordHash = hash
		return tx.put("user", u)
	})
	u, e := s.Login("admin@example.test", accountTestPassword)
	if e != nil {
		t.Fatal(e)
	}
	cookie, _, e := s.NewBrowserSession(u, "Round 1 test browser")
	if e != nil {
		t.Fatal(e)
	}
	p, _, e := s.BrowserIdentity(cookie)
	if e != nil {
		t.Fatal(e)
	}
	return s, p, cookie
}
func securityCall(t *testing.T, s *Service, p Principal, op string, arg any) any {
	t.Helper()
	v, e := s.SecurityCommand(p, op, mustJSON(arg))
	if e != nil {
		t.Fatalf("%s: %v", op, e)
	}
	return v
}
func enableFactor(t *testing.T, s *Service, p Principal) ([]byte, []string, string) {
	t.Helper()
	v := securityCall(t, s, p, "security.mfa.begin", map[string]any{"password": accountTestPassword}).(map[string]any)
	secret, e := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(v["secret"].(string))
	if e != nil {
		t.Fatal(e)
	}
	enrollmentCode := totp(secret, time.Now().Unix()/30, 6)
	v = securityCall(t, s, p, "security.mfa.confirm", map[string]any{"code": enrollmentCode}).(map[string]any)
	return secret, v["recoveryCodes"].([]string), enrollmentCode
}
func TestTOTPMatchesRFC6238Vectors(t *testing.T) {
	secret := []byte("12345678901234567890")
	for _, v := range []struct {
		at   int64
		want string
	}{{59, "94287082"}, {1111111109, "07081804"}, {1111111111, "14050471"}, {1234567890, "89005924"}, {2000000000, "69279037"}, {20000000000, "65353130"}} {
		if got := totp(secret, v.at/30, 8); got != v.want {
			t.Fatalf("at %d got %s want %s", v.at, got, v.want)
		}
	}
	if _, ok := factorCode(secret, "é0000", 59, -1); ok {
		t.Fatal("accepted malformed code")
	}
	code := totp(secret, 2, 6)
	if _, ok := factorCode(secret, code, 59, -1); !ok {
		t.Fatal("adjacent step rejected")
	}
	if _, ok := factorCode(secret, code, 59, 2); ok {
		t.Fatal("replay accepted")
	}
}
func TestMFAEnrollmentLoginRecoveryAndRevocation(t *testing.T) {
	s, p, cookie := securityFixture(t)
	token, e := s.AuthCommand(p, "tokens.create", mustJSON(map[string]any{"name": "before MFA", "scope": "admin", "days": 1}))
	if e != nil {
		t.Fatal(e)
	}
	secret, codes, enrollmentCode := enableFactor(t, s, p)
	if len(codes) != 10 {
		t.Fatal(codes)
	}
	if _, _, e = s.BrowserIdentity(cookie); StatusOf(e) != 401 {
		t.Fatal("MFA did not revoke session", e)
	}
	if _, e = s.Bearer(token.(map[string]any)["secret"].(string)); StatusOf(e) != 401 {
		t.Fatal("MFA did not revoke token", e)
	}
	if _, e = s.Login("admin@example.test", accountTestPassword); StatusOf(e) != 401 {
		t.Fatal("password-only MFA bypass", e)
	}
	// Reuse the exact submitted code even when a time step elapsed during password checks.
	if _, e = s.LoginWithFactor("admin@example.test", accountTestPassword, enrollmentCode); StatusOf(e) != 401 {
		t.Fatal("replayed enrollment code", e)
	}
	u, e := s.LoginWithFactor("admin@example.test", accountTestPassword, codes[0])
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.LoginWithFactor("admin@example.test", accountTestPassword, codes[0]); StatusOf(e) != 401 {
		t.Fatal("replayed recovery code", e)
	}
	token2, _, e := s.NewBrowserSession(u, "Recovered session")
	if e != nil {
		t.Fatal(e)
	}
	p2, _, e := s.BrowserIdentity(token2)
	if e != nil {
		t.Fatal(e)
	}
	status := securityCall(t, s, p2, "security.status", nil).(map[string]any)
	if status["mfaEnabled"] != true || status["recoveryRemaining"] != 9 {
		t.Fatal(status)
	}
	_ = s.Store.Read(func(tx *Tx) error {
		raw := tx.raw("auth-factor", p.ID)
		encoded := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret)
		if bytes.Contains(raw, []byte(encoded)) || bytes.Contains(raw, []byte(codes[1])) {
			t.Fatal("raw credentials persisted")
		}
		return nil
	})
	// A read token must never enroll/disable MFA or see a session directory.
	bearer := p2
	bearer.TokenScope = "read"
	for _, op := range []string{"security.mfa.begin", "security.sessions", "security.password"} {
		if _, e := s.SecurityCommand(bearer, op, nil); StatusOf(e) != 403 {
			t.Fatal(op, e)
		}
	}
}
func TestMFAConcurrentCodeConsumption(t *testing.T) {
	s, p, _ := securityFixture(t)
	_, codes, _ := enableFactor(t, s, p)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, e := s.LoginWithFactor("admin@example.test", accountTestPassword, codes[0])
			results <- e
		}()
	}
	wg.Wait()
	close(results)
	success, denied := 0, 0
	for e := range results {
		if e == nil {
			success++
		} else if StatusOf(e) == 401 {
			denied++
		} else {
			t.Fatal(e)
		}
	}
	if success != 1 || denied != 1 {
		t.Fatal(success, denied)
	}
}
func TestMFAEncryptionDomainBindingAndLockout(t *testing.T) {
	s, p, _ := securityFixture(t)
	secret := []byte("12345678901234567890")
	sealed, e := s.sealFactor(p.ID, secret)
	if e != nil {
		t.Fatal(e)
	}
	for _, user := range []string{"different", ""} {
		if _, e = s.openFactor(user, sealed); e == nil {
			t.Fatal("credential swapped across users")
		}
	}
	copy := *s
	copy.TenantID = "beta"
	if _, e = copy.openFactor(p.ID, sealed); e == nil {
		t.Fatal("credential swapped across tenants")
	}
	copy = *s
	copy.SecurityKey = bytes.Repeat([]byte{8}, 32)
	if _, e = copy.openFactor(p.ID, sealed); e == nil {
		t.Fatal("wrong key accepted")
	}
	f := &authFactor{Meta: Meta{ID: p.ID}, Secret: sealed, Enabled: true, LastStep: -1}
	for i := 0; i < 5; i++ {
		if e = s.checkFactor(f, "wrong", 1000); StatusOf(e) != 401 {
			t.Fatal(e)
		}
	}
	if e = s.checkFactor(f, totp(secret, 1000/30, 6), 1000); StatusOf(e) != 429 {
		t.Fatal("lockout not enforced", e)
	}
	if e = s.checkFactor(f, totp(secret, 1061/30, 6), 1061); e != nil {
		t.Fatal("lockout did not expire", e)
	}
}
func TestSessionsPersistentAndOwnedRevocation(t *testing.T) {
	s, p, cookie := securityFixture(t)
	u, e := s.Login("admin@example.test", accountTestPassword)
	if e != nil {
		t.Fatal(e)
	}
	otherCookie, other, e := s.NewBrowserSession(u, "Another browser")
	if e != nil {
		t.Fatal(e)
	}
	if e = s.RevokeBrowserSession(Principal{ID: "another", Role: "admin"}, other.ID); StatusOf(e) != 403 {
		t.Fatal("revoked another user's session", e)
	}
	rows := securityCall(t, s, p, "security.sessions", nil).([]map[string]any)
	if len(rows) != 2 {
		t.Fatal(rows)
	}
	serialized := string(mustJSON(rows))
	if strings.Contains(serialized, cookie) || strings.Contains(serialized, "csrf") {
		t.Fatal("raw session credentials exposed")
	}
	snapshot := filepath.Join(t.TempDir(), "persistent.db")
	if e = s.Store.Backup(snapshot); e != nil {
		t.Fatal(e)
	}
	st, e := NewStore(snapshot)
	if e != nil {
		t.Fatal(e)
	}
	defer st.Close()
	otherService := &Service{Store: st, TenantID: s.TenantID, SecurityKey: s.SecurityKey}
	if _, _, e = otherService.BrowserIdentity(cookie); e != nil {
		t.Fatal("session lost after reopening store", e)
	}
	if e = s.RevokeBrowserSession(p, other.ID); e != nil {
		t.Fatal(e)
	}
	if _, _, e = s.BrowserIdentity(otherCookie); StatusOf(e) != 401 {
		t.Fatal(e)
	}
	if _, _, e = s.BrowserIdentity(cookie); e != nil {
		t.Fatal("unrelated session revoked", e)
	}
}
func TestPasswordChangeRevokesTokensAndOldPrincipals(t *testing.T) {
	s, p, cookie := securityFixture(t)
	v, e := s.AuthCommand(p, "tokens.create", mustJSON(map[string]any{"name": "token", "scope": "admin", "days": 1}))
	if e != nil {
		t.Fatal(e)
	}
	token := v.(map[string]any)["secret"].(string)
	oldTokenPrincipal, e := s.Bearer(token)
	if e != nil {
		t.Fatal(e)
	}
	next := "Another-test-password-long-enough!"
	if _, e = s.SecurityCommand(p, "security.password", mustJSON(map[string]any{"password": "wrong", "newPassword": next})); StatusOf(e) != 400 {
		t.Fatal(e)
	}
	securityCall(t, s, p, "security.password", map[string]any{"password": accountTestPassword, "newPassword": next})
	if _, e = s.Login("admin@example.test", accountTestPassword); StatusOf(e) != 401 {
		t.Fatal("old password valid", e)
	}
	if _, e = s.Login("admin@example.test", next); e != nil {
		t.Fatal(e)
	}
	if _, _, e = s.BrowserIdentity(cookie); StatusOf(e) != 401 {
		t.Fatal("old session valid", e)
	}
	if _, e = s.Bearer(token); StatusOf(e) != 401 {
		t.Fatal("old token valid", e)
	}
	for _, old := range []Principal{p, oldTokenPrincipal} {
		if _, e = s.Bootstrap(old); StatusOf(e) != 401 {
			t.Fatal("stale identity accessed data", e)
		}
		if _, e = s.AccessCommand(old, "iam.get", nil); StatusOf(e) != 401 {
			t.Fatal("stale admin accessed policy", e)
		}
	}
}
func TestMFAEnrollmentExpiryAndAccountChange(t *testing.T) {
	s, p, _ := securityFixture(t)
	v := securityCall(t, s, p, "security.mfa.begin", map[string]any{"password": accountTestPassword}).(map[string]any)
	secret, _ := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(v["secret"].(string))
	_ = s.Store.Write(admin, func(tx *Tx) error {
		f, e := get[authFactor](tx, "auth-factor", p.ID)
		if e != nil {
			return e
		}
		f.PendingUntil = 1
		return tx.put("auth-factor", f)
	})
	if _, e := s.SecurityCommand(p, "security.mfa.confirm", mustJSON(map[string]any{"code": totp(secret, time.Now().Unix()/30, 6)})); StatusOf(e) != 400 {
		t.Fatal(e)
	}
	status := securityCall(t, s, p, "security.status", nil).(map[string]any)
	if status["mfaEnabled"] != false {
		t.Fatal(status)
	}
	// Enrollment pending is harmless to password-only login.
	if _, e := s.Login("admin@example.test", accountTestPassword); e != nil {
		t.Fatal(e)
	}
}
func TestMFADisableNeedsPasswordAndFactor(t *testing.T) {
	s, p, _ := securityFixture(t)
	_, codes, _ := enableFactor(t, s, p)
	u, e := s.LoginWithFactor("admin@example.test", accountTestPassword, codes[0])
	if e != nil {
		t.Fatal(e)
	}
	cookie, _, e := s.NewBrowserSession(u, "MFA session")
	if e != nil {
		t.Fatal(e)
	}
	p, _, e = s.BrowserIdentity(cookie)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.SecurityCommand(p, "security.mfa.disable", json.RawMessage(`{"password":"Only-a-fixture-password-2026!","code":"bad"}`)); StatusOf(e) != 400 {
		t.Fatal(e)
	}
	securityCall(t, s, p, "security.mfa.disable", map[string]any{"password": accountTestPassword, "code": codes[1]})
	if _, e = s.Login("admin@example.test", accountTestPassword); e != nil {
		t.Fatal(e)
	}
	if _, _, e = s.BrowserIdentity(cookie); StatusOf(e) != 401 {
		t.Fatal(e)
	}
}
