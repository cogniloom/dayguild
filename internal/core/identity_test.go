package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

type identityMailbox struct {
	mu       sync.Mutex
	messages []string
	fail     bool
}

func (m *identityMailbox) Send(_ context.Context, to, subject, body string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail {
		return errors.New("fixture SMTP failure")
	}
	m.messages = append(m.messages, to+"\n"+subject+"\n"+body)
	return nil
}
func identitySetup(t *testing.T) (*Service, *Base, *Base, Principal, AccessPolicy) {
	s, b, other, member, policy := accessFixture(t)
	s.IdentityPublicURL = "https://alpha.strata.test"
	s.SecurityKey = bytes.Repeat([]byte{7}, 32)
	s.IdentityMailer = &identityMailbox{}
	return s, b, other, member, policy
}
func inviteArgs(b *Base) InvitationInput {
	return InvitationInput{RequestID: Secret(), Name: "Guest reviewer", Email: "guest@example.test", BaseID: b.ID, RoleID: "reader", Kind: "guest", AccessExpiresAt: time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339), InviteDays: 1, Delivery: "manual"}
}
func issued(t *testing.T, s *Service, p Principal, a InvitationInput) (string, map[string]any) {
	t.Helper()
	v, e := s.IdentityCommand(p, "identity.invitations.create", mustJSON(a))
	if e != nil {
		t.Fatal(e)
	}
	out := v.(map[string]any)
	link, ok := out["link"].(string)
	if !ok {
		t.Fatal("no private link")
	}
	return strings.Split(link, "/#invite/")[1], out["invitation"].(map[string]any)
}
func TestInvitationSingleUseAndScopedGuest(t *testing.T) {
	s, b, private, _, _ := identitySetup(t)
	token, _ := issued(t, s, admin, inviteArgs(b))
	if _, e := s.CheckIdentityTicket("recover", token); e == nil {
		t.Fatal("cross-purpose ticket")
	}
	if _, e := s.CheckIdentityTicket("invite", token); e != nil {
		t.Fatal(e)
	}
	if e := s.CompleteIdentityTicket("invite", token, accountTestPassword, ""); e != nil {
		t.Fatal(e)
	}
	if e := s.CompleteIdentityTicket("invite", token, accountTestPassword, ""); e == nil {
		t.Fatal("replay")
	}
	u, e := s.Login("guest@example.test", accountTestPassword)
	if e != nil {
		t.Fatal(e)
	}
	p := principal(u)
	if u.Role != "member" || u.MembershipKind != "guest" || u.MembershipExpiresAt == "" {
		t.Fatal("guest defaults")
	}
	if !s.Permission(p, "records.read", b.ID, "") || s.Permission(p, "records.read", private.ID, "") || s.Permission(p, "records.write", b.ID, "") {
		t.Fatal("scope exceeded")
	}
	v, e := s.Bootstrap(p)
	if e != nil {
		t.Fatal(e)
	}
	raw := string(mustJSON(v))
	if strings.Contains(raw, token) || strings.Contains(raw, "identity-ticket") {
		t.Fatal("ticket disclosed")
	}
}
func TestInvitationConcurrentAcceptance(t *testing.T) {
	s, b, _, _, _ := identitySetup(t)
	token, _ := issued(t, s, admin, inviteArgs(b))
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); results <- s.CompleteIdentityTicket("invite", token, accountTestPassword, "") }()
	}
	wg.Wait()
	close(results)
	count := 0
	for e := range results {
		if e == nil {
			count++
		}
	}
	if count != 1 {
		t.Fatal("acceptance count", count)
	}
}
func TestInvitationRequestDeduplication(t *testing.T) {
	s, b, _, _, _ := identitySetup(t)
	a := inviteArgs(b)
	_, first := issued(t, s, admin, a)
	out, e := s.IdentityCommand(admin, "identity.invitations.create", mustJSON(a))
	if e != nil {
		t.Fatal(e)
	}
	replay := out.(map[string]any)
	if replay["replayed"] != true || replay["link"] != nil || replay["invitation"].(map[string]any)["id"] != first["id"] {
		t.Fatal("unsafe retry")
	}
	a.Email = "other@example.test"
	_, e = s.IdentityCommand(admin, "identity.invitations.create", mustJSON(a))
	if StatusOf(e) != 409 {
		t.Fatal("conflicting retry", e)
	}
}
func TestDelegatedInvitationCannotEscalate(t *testing.T) {
	s, b, private, member, _ := identitySetup(t)
	d := &Delegation{UserID: member.ID, BaseID: b.ID, RoleIDs: []string{"reader"}, MaxAccessDays: 7, ExpiresAt: time.Now().Add(8 * 24 * time.Hour).UTC().Format(time.RFC3339)}
	out, e := s.IdentityCommand(admin, "identity.delegations.save", mustJSON(d))
	if e != nil {
		t.Fatal(e)
	}
	d = out.(*Delegation)
	if _, e = s.IdentityCommand(member, "identity.list", mustJSON(struct{}{})); e != nil {
		t.Fatal(e)
	}
	a := inviteArgs(b)
	a.DelegationID = d.ID
	token, _ := issued(t, s, member, a)
	for _, mutate := range []func(*InvitationInput){func(a *InvitationInput) { a.BaseID = private.ID }, func(a *InvitationInput) { a.Kind = "employee"; a.AccessExpiresAt = "" }, func(a *InvitationInput) { a.RoleID = "contributor" }, func(a *InvitationInput) {
		a.AccessExpiresAt = time.Now().Add(30 * 24 * time.Hour).UTC().Format(time.RFC3339)
	}} {
		bad := a
		bad.RequestID = Secret()
		mutate(&bad)
		if _, e = s.IdentityCommand(member, "identity.invitations.create", mustJSON(bad)); e == nil {
			t.Fatal("delegation escaped")
		}
	}
	if _, e = s.IdentityCommand(member, "identity.delegations.save", mustJSON(d)); StatusOf(e) != 403 {
		t.Fatal("delegation editing")
	}
	if _, e = s.IdentityCommand(admin, "identity.delegations.revoke", mustJSON(map[string]any{"id": d.ID, "version": d.Version})); e != nil {
		t.Fatal(e)
	}
	if e = s.CompleteIdentityTicket("invite", token, accountTestPassword, ""); e == nil {
		t.Fatal("revoked issuer authority accepted")
	}
}
func TestInvitationAuthorityChangesAndRoleExpansion(t *testing.T) {
	s, b, _, _, policy := identitySetup(t)
	token, _ := issued(t, s, admin, inviteArgs(b))
	policy.Roles[0].Actions = append(policy.Roles[0].Actions, "records.write")
	savePolicy(t, s, policy)
	if _, e := s.CheckIdentityTicket("invite", token); e == nil {
		t.Fatal("role elevation survived")
	}
}
func TestAcceptedInvitationRevocationPreservesOtherGrants(t *testing.T) {
	s, b, _, _, _ := identitySetup(t)
	token, inv := issued(t, s, admin, inviteArgs(b))
	if e := s.CompleteIdentityTicket("invite", token, accountTestPassword, ""); e != nil {
		t.Fatal(e)
	}
	var row *identityTicket
	s.Store.Read(func(tx *Tx) error {
		row, _ = get[identityTicket](tx, "identity-ticket", inv["id"].(string))
		return nil
	})
	_, e := s.IdentityCommand(admin, "identity.invitations.revoke", mustJSON(map[string]any{"id": row.ID, "version": row.Version}))
	if e != nil {
		t.Fatal(e)
	}
	u, e := s.Login("guest@example.test", accountTestPassword)
	if e != nil {
		t.Fatal(e)
	}
	if s.Permission(principal(u), "records.read", b.ID, "") {
		t.Fatal("revoked grant active")
	}
}
func TestMembershipExpiryClosesEveryCredentialPath(t *testing.T) {
	s, b, _, _, _ := identitySetup(t)
	token, _ := issued(t, s, admin, inviteArgs(b))
	if e := s.CompleteIdentityTicket("invite", token, accountTestPassword, ""); e != nil {
		t.Fatal(e)
	}
	u, _ := s.Login("guest@example.test", accountTestPassword)
	cookie, _, e := s.NewBrowserSession(u, "guest browser")
	if e != nil {
		t.Fatal(e)
	}
	p, _, _ := s.BrowserIdentity(cookie)
	api := "st_" + Secret()
	e = s.Store.Write(admin, func(tx *Tx) error {
		tok := &Token{Name: "fixture", UserID: u.ID, Hash: HashToken(api), Scope: "read", ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}
		if e := tx.put("token", tok); e != nil {
			return e
		}
		// Time passes without an account version change; expiry cannot rely on a sweeper.
		raw := tx.raw("user", u.ID)
		var data map[string]any
		json.Unmarshal(raw, &data)
		data["membershipExpiresAt"] = time.Now().Add(-time.Second).UTC().Format(time.RFC3339)
		tx.changes["user/"+u.ID] = mustJSON(data)
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Login(u.Email, accountTestPassword); e == nil {
		t.Fatal("expired login")
	}
	if _, _, e = s.BrowserIdentity(cookie); e == nil {
		t.Fatal("expired cookie")
	}
	if _, e = s.Bearer(api); e == nil {
		t.Fatal("expired bearer")
	}
	if _, _, e = s.LocalIdentity(u.ID); e == nil {
		t.Fatal("expired GitHub identity")
	}
	if _, e = s.Execute(p, "workspace.get", nil); e == nil {
		t.Fatal("mid-request expiry")
	}
}
func TestMembershipAdminSafetyAndCredentialRevocation(t *testing.T) {
	s, _, _, member, _ := identitySetup(t)
	var owner *User
	s.Store.Read(func(tx *Tx) error { owner, _ = get[User](tx, "user", "admin"); return nil })
	for _, a := range []MembershipInput{{ID: owner.ID, Version: owner.Version, Kind: "employee", Suspended: true}, {ID: owner.ID, Version: owner.Version, Kind: "guest", ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}} {
		if _, e := s.IdentityCommand(admin, "identity.memberships.save", mustJSON(a)); e == nil {
			t.Fatal("last admin lost")
		}
	}
	if _, e := s.IdentityCommand(member, "identity.memberships.save", mustJSON(MembershipInput{ID: member.ID, Version: member.UserVersion, Kind: "employee"})); StatusOf(e) != 403 {
		t.Fatal(e)
	}
	out, e := s.IdentityCommand(admin, "identity.memberships.save", mustJSON(MembershipInput{ID: member.ID, Version: member.UserVersion, Kind: "guest", ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Execute(member, "workspace.get", nil); StatusOf(e) != 401 {
		t.Fatal("stale principal survived", e)
	}
	u := out.(*User)
	_, e = s.AuthCommand(admin, "users.save", mustJSON(map[string]any{"id": u.ID, "version": u.Version, "name": u.Name, "email": u.Email, "role": "admin"}))
	if e == nil {
		t.Fatal("guest promoted")
	}
}
func recoverToken(t *testing.T, s *Service, email string) string {
	t.Helper()
	if e := s.RequestPasswordRecovery(email); e != nil {
		t.Fatal(e)
	}
	if e := s.DeliverIdentityMail(context.Background()); e != nil {
		t.Fatal(e)
	}
	m := s.IdentityMailer.(*identityMailbox)
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.messages) == 0 {
		t.Fatal("missing recovery email")
	}
	body := m.messages[len(m.messages)-1]
	a := strings.Split(body, "/#recover/")
	if len(a) != 2 {
		t.Fatal("missing recovery link")
	}
	return strings.Fields(a[1])[0]
}
func TestPasswordRecoverySingleUseAndCredentialRevocation(t *testing.T) {
	s, p, cookie := securityFixture(t)
	s.IdentityPublicURL = "https://alpha.strata.test"
	s.IdentityMailer = &identityMailbox{}
	token := recoverToken(t, s, p.Email)
	if e := s.CompleteIdentityTicket("recover", token, "New-fixture-password-2026!", ""); e != nil {
		t.Fatal(e)
	}
	if _, _, e := s.BrowserIdentity(cookie); e == nil {
		t.Fatal("session survived recovery")
	}
	if _, e := s.Login(p.Email, accountTestPassword); e == nil {
		t.Fatal("old password accepted")
	}
	if _, e := s.Login(p.Email, "New-fixture-password-2026!"); e != nil {
		t.Fatal(e)
	}
	if e := s.CompleteIdentityTicket("recover", token, "Other-fixture-password-2026!", ""); e == nil {
		t.Fatal("recovery replay")
	}
}
func TestPasswordRecoveryPreservesMFA(t *testing.T) {
	s, p, _ := securityFixture(t)
	s.IdentityPublicURL = "https://alpha.strata.test"
	s.IdentityMailer = &identityMailbox{}
	secret := []byte("MFAFixtureSecret00000")
	sealed, e := s.sealFactor(p.ID, secret)
	if e != nil {
		t.Fatal(e)
	}
	e = s.Store.Write(admin, func(tx *Tx) error {
		return tx.put("auth-factor", &authFactor{Meta: Meta{ID: p.ID}, Secret: sealed, Enabled: true, LastStep: -1, Recovery: []string{recoveryHash(p.ID, "fixture-code")}})
	})
	if e != nil {
		t.Fatal(e)
	}
	token := recoverToken(t, s, p.Email)
	if e = s.CompleteIdentityTicket("recover", token, "New-fixture-password-2026!", ""); e == nil {
		t.Fatal("MFA bypass")
	}
	if e = s.CompleteIdentityTicket("recover", token, "New-fixture-password-2026!", "fixture-code"); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Login(p.Email, "New-fixture-password-2026!"); e == nil {
		t.Fatal("MFA disabled by recovery")
	}
	s.Store.Read(func(tx *Tx) error {
		f, _ := get[authFactor](tx, "auth-factor", p.ID)
		if !f.Enabled || len(f.Recovery) != 0 {
			t.Fatal("factor state changed incorrectly")
		}
		return nil
	})
}
func TestRecoveryUnknownAccountAndPersistentQuota(t *testing.T) {
	s, _, _, _, _ := identitySetup(t)
	for i := 0; i < 5; i++ {
		if e := s.RequestPasswordRecovery("nobody@example.test"); e != nil {
			t.Fatal(e)
		}
	}
	s.Store.Read(func(tx *Tx) error {
		if len(all[identityMail](tx, "identity-mail")) != 0 || len(all[identityTicket](tx, "identity-ticket")) != 0 {
			t.Fatal("unknown account created mail")
		}
		return nil
	})
	for i := 0; i < 5; i++ {
		if e := s.RequestPasswordRecovery("admin@example.test"); e != nil {
			t.Fatal(e)
		}
	}
	s.Store.Read(func(tx *Tx) error {
		if len(all[identityMail](tx, "identity-mail")) != 3 {
			t.Fatal("recovery quota bypass")
		}
		return nil
	})
}
func TestIdentityMailEncryptedLeasedRetryAndCancellation(t *testing.T) {
	s, b, _, _, _ := identitySetup(t)
	m := s.IdentityMailer.(*identityMailbox)
	m.fail = true
	a := inviteArgs(b)
	a.Delivery = "email"
	out, e := s.IdentityCommand(admin, "identity.invitations.create", mustJSON(a))
	if e != nil {
		t.Fatal(e)
	}
	if out.(map[string]any)["link"] != nil {
		t.Fatal("emailed secret returned")
	}
	s.Store.Read(func(tx *Tx) error {
		for _, v := range all[identityMail](tx, "identity-mail") {
			if strings.Contains(v.Payload, a.Email) || strings.Contains(v.Payload, "invite") {
				t.Fatal("unencrypted mail")
			}
		}
		return nil
	})
	if e = s.DeliverIdentityMail(context.Background()); e != nil {
		t.Fatal(e)
	}
	s.Store.Write(admin, func(tx *Tx) error {
		for _, v := range all[identityMail](tx, "identity-mail") {
			if v.State != "pending" || v.Attempts != 1 {
				t.Fatal("retry not persisted")
			}
			v.NextAttempt = 0
			return tx.put("identity-mail", v)
		}
		return nil
	})
	m.fail = false
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _ = s.DeliverIdentityMail(context.Background()) }()
	}
	wg.Wait()
	if len(m.messages) != 1 {
		t.Fatal("duplicate leased delivery", len(m.messages))
	}
	s.Store.Read(func(tx *Tx) error {
		for _, v := range all[identityMail](tx, "identity-mail") {
			if v.Payload != "" || v.State != "sent" {
				t.Fatal("delivered secret retained")
			}
		}
		return nil
	})
}
func TestExpiryAppliesToGrantWithoutDeletingMembership(t *testing.T) {
	s, b, _, member, policy := identitySetup(t)
	policy.Grants[0].ExpiresAt = time.Now().Add(-time.Second).UTC().Format(time.RFC3339)
	savePolicy(t, s, policy)
	if s.Permission(member, "records.read", b.ID, "") {
		t.Fatal("expired grant")
	}
	if _, _, e := s.LocalIdentity(member.ID); e != nil {
		t.Fatal("grant expiry disabled account", e)
	}
}

func TestDelegatedInvitationCannotBypassFineGrainedRestrictions(t *testing.T) {
	for _, field := range []bool{false, true} {
		t.Run(map[bool]string{false: "record", true: "field"}[field], func(t *testing.T) {
			s, b, _, member, policy := identitySetup(t)
			record := as(t, s, admin, "records.save", map[string]any{"baseId": b.ID, "title": "Confidential", "kind": "task", "status": "backlog", "priority": "normal"}).(*Record)
			d := &Delegation{UserID: member.ID, BaseID: b.ID, RoleIDs: []string{"reader"}, MaxAccessDays: 7, ExpiresAt: time.Now().Add(8 * 24 * time.Hour).UTC().Format(time.RFC3339)}
			out, e := s.IdentityCommand(admin, "identity.delegations.save", mustJSON(d))
			if e != nil {
				t.Fatal(e)
			}
			d = out.(*Delegation)
			if field {
				policy.FieldRules = []FieldRule{{ID: "private-title", Name: "Private title", Kind: "record", Field: "title", Effect: "deny", Actions: []string{"read"}, UserID: member.ID, BaseID: b.ID, RecordID: record.ID}}
			} else {
				policy.Rules = []AccessRule{{ID: "private-row", Name: "Private row", Effect: "deny", Actions: []string{"records.read"}, UserID: member.ID, BaseID: b.ID, RecordID: record.ID}}
			}
			savePolicy(t, s, policy)
			a := inviteArgs(b)
			a.DelegationID = d.ID
			if _, e = s.IdentityCommand(member, "identity.invitations.create", mustJSON(a)); StatusOf(e) != 403 {
				t.Fatal("fine-grained delegation bypass", e)
			}
		})
	}
}

func TestRecoveryMailCancelledAfterMembershipChange(t *testing.T) {
	s, _, _, _, _ := identitySetup(t)
	if e := s.RequestPasswordRecovery("admin@example.test"); e != nil {
		t.Fatal(e)
	}
	// Setup uses this address; verify a real queued ticket exists before mutation.
	count := 0
	if e := s.Store.Write(admin, func(tx *Tx) error {
		for _, v := range all[identityTicket](tx, "identity-ticket") {
			if v.Purpose == "recover" {
				count++
				u, e := get[User](tx, "user", v.TargetID)
				if e != nil {
					return e
				}
				u.Disabled = true
				return tx.put("user", u)
			}
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	if count != 1 {
		t.Fatalf("expected queued recovery, got %d", count)
	}
	if e := s.DeliverIdentityMail(context.Background()); e != nil {
		t.Fatal(e)
	}
	box := s.IdentityMailer.(*identityMailbox)
	if len(box.messages) != 0 {
		t.Fatal("stale recovery sent")
	}
}
