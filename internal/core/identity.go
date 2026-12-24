package core

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Delegation permits membership grants, not administration of identities or IAM
// policy. Both the saved action ceiling and the manager's current access apply.
type Delegation struct {
	Meta
	UserID        string   `json:"userId"`
	BaseID        string   `json:"baseId"`
	RoleIDs       []string `json:"roleIds"`
	ActionCeiling []string `json:"actionCeiling"`
	MaxAccessDays int      `json:"maxAccessDays"`
	ExpiresAt     string   `json:"expiresAt"`
	Revoked       bool     `json:"revoked"`
}

type InvitationInput struct {
	RequestID       string `json:"requestId"`
	Name            string `json:"name"`
	Email           string `json:"email"`
	BaseID          string `json:"baseId"`
	RoleID          string `json:"roleId"`
	Kind            string `json:"kind"`
	AccessExpiresAt string `json:"accessExpiresAt"`
	InviteDays      int    `json:"inviteDays"`
	DelegationID    string `json:"delegationId"`
	Delivery        string `json:"delivery"`
}

type MembershipInput struct {
	ID        string `json:"id"`
	Version   int64  `json:"version"`
	Kind      string `json:"kind"`
	ExpiresAt string `json:"expiresAt"`
	Suspended bool   `json:"suspended"`
}

type identityTicket struct {
	Meta
	Purpose           string   `json:"purpose"`
	Email             string   `json:"email"`
	Name              string   `json:"name"`
	BaseID            string   `json:"baseId"`
	RoleID            string   `json:"roleId"`
	Actions           []string `json:"actions"`
	Kind              string   `json:"kind"`
	AccessExpiresAt   string   `json:"accessExpiresAt"`
	ExpiresAt         string   `json:"expiresAt"`
	IssuerID          string   `json:"issuerId"`
	IssuerVersion     int64    `json:"issuerVersion"`
	DelegationID      string   `json:"delegationId"`
	DelegationVersion int64    `json:"delegationVersion"`
	TargetID          string   `json:"targetId"`
	TargetVersion     int64    `json:"targetVersion"`
	RequestKey        string   `json:"requestKey"`
	RequestHash       string   `json:"requestHash"`
	State             string   `json:"state"`
}

func expires(value string, now time.Time) bool {
	if value == "" {
		return false
	}
	v, err := time.Parse(time.RFC3339, value)
	return err != nil || !now.Before(v)
}
func activeUser(u *User) bool {
	return u != nil && !u.Disabled && !expires(u.MembershipExpiresAt, time.Now())
}
func permanentAdmin(u *User) bool {
	return activeUser(u) && u.Role == "admin" && u.MembershipKind != "guest" && u.MembershipExpiresAt == ""
}
func requireOtherAdmin(t *Tx, id string) error {
	for _, u := range all[User](t.unrestricted(), "user") {
		if u.ID != id && permanentAdmin(u) {
			return nil
		}
	}
	return Bad("Keep at least one active, non-expiring tenant administrator.")
}
func canonicalExpiry(value string, required bool, maxDays int) (string, error) {
	if value == "" && !required {
		return "", nil
	}
	v, err := time.Parse(time.RFC3339, value)
	now := time.Now()
	if err != nil || !now.Before(v) || v.After(now.Add(time.Duration(maxDays)*24*time.Hour)) {
		return "", Bad(fmt.Sprintf("Choose an expiry in the next %d days.", maxDays))
	}
	return v.UTC().Format(time.RFC3339), nil
}
func accessRole(t *Tx, id string) *AccessRole {
	for _, r := range t.accessPolicy().Roles {
		if r.ID == id {
			v := r
			return &v
		}
	}
	return nil
}
func subset(xs, allowed []string) bool {
	for _, x := range xs {
		if !has(allowed, x) {
			return false
		}
	}
	return true
}
func (t *Tx) delegationFor(p Principal, id string) (*Delegation, error) {
	d, err := get[Delegation](t.unrestricted(), "identity-delegation", id)
	if err != nil || d.UserID != p.ID || d.Revoked || expires(d.ExpiresAt, time.Now()) || !p.CanWrite() || p.TokenScope == "read" {
		return nil, Forbidden()
	}
	return d, nil
}
func (t *Tx) canManageIdentity(p Principal) bool {
	if p.IsAdmin() {
		return true
	}
	for _, d := range all[Delegation](t.unrestricted(), "identity-delegation") {
		if _, e := t.delegationFor(p, d.ID); e == nil && t.allowed(p, "bases.read", d.BaseID, "") {
			return true
		}
	}
	return false
}
func (t *Tx) invitationAuthority(p Principal, v *identityTicket) error {
	role := accessRole(t, v.RoleID)
	if role == nil || len(role.Actions) == 0 || !subset(role.Actions, v.Actions) {
		return Forbidden()
	}
	b, e := get[Base](t.unrestricted(), "base", v.BaseID)
	if e != nil || b.Archived {
		return Forbidden()
	}
	if p.IsAdmin() {
		return nil
	}
	d, e := t.delegationFor(p, v.DelegationID)
	if e != nil || d.Version != v.DelegationVersion || !has(d.RoleIDs, v.RoleID) || !t.inBase(d.BaseID, v.BaseID) || !subset(role.Actions, d.ActionCeiling) || v.Kind != "guest" || v.Email == p.Email {
		return Forbidden()
	}
	end, e := time.Parse(time.RFC3339, v.AccessExpiresAt)
	bound, be := time.Parse(time.RFC3339, d.ExpiresAt)
	if e != nil || be != nil || !time.Now().Before(end) || end.After(bound) || end.After(time.Now().Add(time.Duration(d.MaxAccessDays)*24*time.Hour)) {
		return Forbidden()
	}
	for _, a := range role.Actions {
		if !t.allowed(p, a, v.BaseID, "") {
			return Forbidden()
		}
	}
	// A manager with a hidden child/record/field cannot mint a broader role for
	// a second identity. Fine-grained exceptions require a tenant administrator.
	for _, child := range all[Base](t.unrestricted(), "base") {
		if !t.inBase(v.BaseID, child.ID) {
			continue
		}
		for _, a := range role.Actions {
			if !t.allowed(p, a, child.ID, "") {
				return Forbidden()
			}
		}
		for _, action := range []string{"read", "write"} {
			if has(role.Actions, "bases."+action) && !t.fieldAllowed(p, "base", action, child.ID, child.ID, "budget") {
				return Forbidden()
			}
		}
	}
	for _, record := range all[Record](t.unrestricted(), "record") {
		if !t.inBase(v.BaseID, record.BaseID) {
			continue
		}
		for _, a := range role.Actions {
			if !t.allowed(p, a, record.BaseID, record.ID) {
				return Forbidden()
			}
		}
		for _, action := range []string{"read", "write"} {
			if !has(role.Actions, "records."+action) {
				continue
			}
			for _, field := range t.fieldCatalog("record", record.BaseID) {
				if !t.fieldAllowed(p, "record", action, record.BaseID, record.ID, field) {
					return Forbidden()
				}
			}
		}
	}
	return nil
}
func (t *Tx) issuedAuthority(v *identityTicket) error {
	u, e := get[User](t.unrestricted(), "user", v.IssuerID)
	if e != nil || !activeUser(u) || u.Version != v.IssuerVersion {
		return Forbidden()
	}
	return t.invitationAuthority(principal(u), v)
}
func ticketKey(tenant, purpose, token string) string {
	return HashToken("strata/identity/" + tenant + "/" + purpose + "/" + token)
}
func invalidTicket() error {
	return Bad("This link is invalid, expired or no longer authorized. Request a new link.")
}
func (s *Service) ticket(t *Tx, purpose, token string) (*identityTicket, error) {
	if (purpose != "invite" && purpose != "recover") || len(token) != 67 || !strings.HasPrefix(token, "it_") {
		return nil, invalidTicket()
	}
	v, e := get[identityTicket](t, "identity-ticket", ticketKey(s.TenantID, purpose, token))
	if e != nil || v.Purpose != purpose || v.State != "pending" || expires(v.ExpiresAt, time.Now()) {
		return nil, invalidTicket()
	}
	if purpose == "invite" && (expires(v.AccessExpiresAt, time.Now()) || t.issuedAuthority(v) != nil) {
		return nil, invalidTicket()
	}
	if v.TargetID != "" {
		u, e := get[User](t, "user", v.TargetID)
		if e != nil || !activeUser(u) || u.Version != v.TargetVersion || u.Email != v.Email {
			return nil, invalidTicket()
		}
	}
	return v, nil
}
func invitationState(v *identityTicket) string {
	if v.State == "pending" && (expires(v.ExpiresAt, time.Now()) || expires(v.AccessExpiresAt, time.Now())) {
		return "expired"
	}
	return v.State
}
func invitationView(v *identityTicket) map[string]any {
	return map[string]any{"id": v.ID, "version": v.Version, "email": v.Email, "name": v.Name, "baseId": v.BaseID, "roleId": v.RoleID, "kind": v.Kind, "accessExpiresAt": v.AccessExpiresAt, "expiresAt": v.ExpiresAt, "state": invitationState(v), "issuerId": v.IssuerID, "createdAt": v.CreatedAt}
}

// IdentityCommand is deliberately separate from the general entity editor. A
// delegation can never change a password, an administrator or an ABAC policy.
func (s *Service) IdentityCommand(p Principal, op string, raw json.RawMessage) (any, error) {
	if s.Store.guild != nil && (op != "identity.list") {
		return nil, Forbidden()
	}
	if e := s.checkIdentity(p); e != nil {
		return nil, e
	}
	if op == "identity.list" {
		var out any
		e := s.Store.Read(func(t *Tx) error {
			if e := t.validatePrincipal(p); e != nil {
				return e
			}
			if !t.canManageIdentity(p) {
				return Forbidden()
			}
			invites := []map[string]any{}
			delegations := []*Delegation{}
			members := []*User{}
			for _, v := range all[identityTicket](t, "identity-ticket") {
				if v.Purpose == "invite" && (p.IsAdmin() || v.IssuerID == p.ID) {
					row := invitationView(v)
					if row["state"] == "pending" && t.issuedAuthority(v) != nil {
						row["state"] = "unauthorized"
					}
					invites = append(invites, row)
				}
			}
			sort.Slice(invites, func(i, j int) bool { return invites[i]["createdAt"].(string) > invites[j]["createdAt"].(string) })
			for _, d := range all[Delegation](t, "identity-delegation") {
				if p.IsAdmin() || d.UserID == p.ID {
					delegations = append(delegations, d)
				}
			}
			sort.Slice(delegations, func(i, j int) bool { return delegations[i].CreatedAt < delegations[j].CreatedAt })
			roles := []AccessRole{}
			for _, r := range t.accessPolicy().Roles {
				allowed := p.IsAdmin()
				for _, d := range delegations {
					if has(d.RoleIDs, r.ID) {
						allowed = true
					}
				}
				if allowed {
					roles = append(roles, r)
				}
			}
			if p.IsAdmin() {
				for _, u := range all[User](t, "user") {
					u.PasswordHash = ""
					members = append(members, u)
				}
			}
			sort.Slice(members, func(i, j int) bool { return members[i].Name < members[j].Name })
			mail := []map[string]any{}
			if p.IsAdmin() {
				for _, m := range all[identityMail](t, "identity-mail") {
					mail = append(mail, map[string]any{"id": m.ID, "state": m.State, "attempts": m.Attempts, "createdAt": m.CreatedAt, "nextAttempt": m.NextAttempt})
				}
			}
			out = map[string]any{"invitations": invites, "delegations": delegations, "members": members, "roles": roles, "mail": mail, "emailAvailable": s.IdentityMailer != nil, "publicUrl": s.IdentityPublicURL, "canAdminister": p.IsAdmin()}
			return nil
		})
		return out, e
	}
	if !p.CanWrite() || p.TokenScope == "read" {
		return nil, Forbidden()
	}
	var result any
	e := s.Store.Write(p, func(t *Tx) error {
		switch op {
		case "identity.delegations.save":
			if !p.IsAdmin() {
				return Forbidden()
			}
			d, e := input[Delegation](raw)
			if e != nil {
				return e
			}
			u, e := get[User](t, "user", d.UserID)
			if e != nil || !activeUser(u) || u.Role == "admin" || u.Role == "viewer" {
				return Bad("Choose an active, non-administrator member or editor.")
			}
			if d.BaseID == "" {
				return Bad("A delegation must have a project, programme or portfolio scope.")
			}
			b, e := get[Base](t, "base", d.BaseID)
			if e != nil || b.Archived {
				return Bad("Choose an active base.")
			}
			d.ExpiresAt, e = canonicalExpiry(d.ExpiresAt, true, 365)
			if e != nil {
				return e
			}
			if d.MaxAccessDays < 1 || d.MaxAccessDays > 365 || len(d.RoleIDs) == 0 || len(d.RoleIDs) > 100 {
				return Bad("Select roles and an access limit of 1–365 days.")
			}
			seen := map[string]bool{}
			d.ActionCeiling = []string{}
			for _, id := range d.RoleIDs {
				r := accessRole(t, id)
				if r == nil || seen[id] {
					return Bad("Unknown or duplicate delegated role.")
				}
				seen[id] = true
				for _, a := range r.Actions {
					if !has(d.ActionCeiling, a) {
						d.ActionCeiling = append(d.ActionCeiling, a)
					}
				}
			}
			sort.Strings(d.ActionCeiling)
			if d.ID == "" && len(all[Delegation](t, "identity-delegation")) >= 1000 {
				return Bad("Delegation limit reached.")
			}
			if e = t.put("identity-delegation", d); e != nil {
				return e
			}
			t.event("identity.delegation.saved", d.ID, "Scoped invitation authority updated", map[string]any{"userId": d.UserID, "baseId": d.BaseID})
			result = d
		case "identity.delegations.revoke":
			if !p.IsAdmin() {
				return Forbidden()
			}
			a, e := input[struct {
				ID      string `json:"id"`
				Version int64  `json:"version"`
			}](raw)
			if e != nil {
				return e
			}
			d, e := get[Delegation](t, "identity-delegation", a.ID)
			if e != nil {
				return e
			}
			if d.Version != a.Version {
				return Conflict()
			}
			d.Revoked = true
			if e = t.put("identity-delegation", d); e != nil {
				return e
			}
			t.event("identity.delegation.revoked", d.ID, "Delegation revoked; pending invitations invalidated", nil)
			result = d
		case "identity.memberships.save":
			if !p.IsAdmin() {
				return Forbidden()
			}
			a, e := input[MembershipInput](raw)
			if e != nil {
				return e
			}
			u, e := get[User](t, "user", a.ID)
			if e != nil {
				return e
			}
			if u.Version != a.Version {
				return Conflict()
			}
			if a.Kind != "employee" && a.Kind != "guest" {
				return Bad("Membership must be employee or guest.")
			}
			end := ""
			if a.ExpiresAt != "" && a.ExpiresAt == u.MembershipExpiresAt {
				end = a.ExpiresAt
			} else {
				end, e = canonicalExpiry(a.ExpiresAt, a.Kind == "guest", 3650)
				if e != nil {
					return e
				}
			}
			if u.Role == "admin" && (a.Kind == "guest" || end != "") {
				return Bad("Administrators must have non-expiring employee memberships. Demote the account first.")
			}
			if permanentAdmin(u) && a.Suspended {
				if e = requireOtherAdmin(t, u.ID); e != nil {
					return e
				}
			}
			u.MembershipKind = a.Kind
			u.MembershipExpiresAt = end
			u.Disabled = a.Suspended
			if e = t.put("user", u); e != nil {
				return e
			}
			if e = revokeUserCredentials(t, u.ID); e != nil {
				return e
			}
			t.event("identity.membership.saved", u.ID, "Membership updated; credentials revoked", nil)
			u.PasswordHash = ""
			result = u
		case "identity.invitations.create":
			a, e := input[InvitationInput](raw)
			if e != nil {
				return e
			}
			a.Email = strings.ToLower(strings.TrimSpace(a.Email))
			if !text(a.Name, 120) || !validateEmail(a.Email) || len(a.RequestID) < 16 || len(a.RequestID) > 120 || a.InviteDays < 1 || a.InviteDays > 7 || (a.Kind != "employee" && a.Kind != "guest") || (a.Delivery != "manual" && a.Delivery != "email") {
				return Bad("Provide a name, email, role, scoped base, request ID and a 1–7 day invitation lifetime.")
			}
			if a.Delivery == "email" && s.IdentityMailer == nil {
				return Bad("Email delivery is not configured. Choose a private invitation link.")
			}
			if s.IdentityPublicURL == "" {
				return Bad("The tenant public origin is not configured.")
			}
			end, e := canonicalExpiry(a.AccessExpiresAt, a.Kind == "guest", 3650)
			if e != nil {
				return e
			}
			u, e := get[User](t, "user", p.ID)
			if e != nil || !activeUser(u) {
				return Forbidden()
			}
			role := accessRole(t, a.RoleID)
			if role == nil {
				return Bad("Choose a current role.")
			}
			token := "it_" + Secret()
			v := &identityTicket{Meta: Meta{ID: ticketKey(s.TenantID, "invite", token)}, Purpose: "invite", Email: a.Email, Name: a.Name, BaseID: a.BaseID, RoleID: a.RoleID, Actions: append([]string{}, role.Actions...), Kind: a.Kind, AccessExpiresAt: end, ExpiresAt: time.Now().UTC().Add(time.Duration(a.InviteDays) * 24 * time.Hour).Format(time.RFC3339), IssuerID: p.ID, IssuerVersion: u.Version, DelegationID: a.DelegationID, RequestHash: HashToken(string(mustJSON(a))), RequestKey: HashToken(p.ID + "/" + a.RequestID), State: "pending"}
			if !p.IsAdmin() {
				d, e := t.delegationFor(p, a.DelegationID)
				if e != nil {
					return e
				}
				v.DelegationVersion = d.Version
			}
			if e = t.invitationAuthority(p, v); e != nil {
				return e
			}
			for _, old := range all[identityTicket](t, "identity-ticket") {
				if old.Purpose == "invite" && old.RequestKey == v.RequestKey {
					if old.RequestHash != v.RequestHash {
						return Conflict()
					}
					result = map[string]any{"invitation": invitationView(old), "replayed": true}
					return nil
				}
			}
			if len(all[identityTicket](t, "identity-ticket")) >= 10000 {
				return Bad("Invitation/recovery ticket limit reached; remove expired entries through maintenance.")
			}
			for _, target := range all[User](t, "user") {
				if target.Email == a.Email {
					if !activeUser(target) {
						return Bad("This account is inactive. A tenant administrator must review its membership.")
					}
					v.TargetID = target.ID
					v.TargetVersion = target.Version
				}
			}
			if e = t.put("identity-ticket", v); e != nil {
				return e
			}
			link := s.IdentityPublicURL + "/#invite/" + token
			if a.Delivery == "email" {
				if e = s.queueIdentityMail(t, v.ID, a.Email, "Your Strata invitation", "You have been invited to "+s.WorkspaceName+".\n\nOpen this private, single-use link:\n"+link+"\n\nInvitation expires: "+v.ExpiresAt+"\nIf this was unexpected, ignore this message."); e != nil {
					return e
				}
			}
			t.event("identity.invitation.created", v.ID, "Scoped invitation created", map[string]any{"baseId": v.BaseID, "delivery": a.Delivery})
			result = map[string]any{"invitation": invitationView(v), "delivery": a.Delivery}
			if a.Delivery == "manual" {
				result.(map[string]any)["link"] = link
			}
		case "identity.invitations.revoke":
			a, e := input[struct {
				ID      string `json:"id"`
				Version int64  `json:"version"`
			}](raw)
			if e != nil {
				return e
			}
			v, e := get[identityTicket](t, "identity-ticket", a.ID)
			if e != nil || v.Purpose != "invite" {
				return Missing()
			}
			if !p.IsAdmin() && (v.IssuerID != p.ID || t.invitationAuthority(p, v) != nil) {
				return Forbidden()
			}
			if v.Version != a.Version {
				return Conflict()
			}
			if v.State == "accepted" {
				iam := t.accessPolicy()
				grants := []AccessGrant{}
				for _, g := range iam.Grants {
					if g.ID != "invite-"+v.ID {
						grants = append(grants, g)
					}
				}
				iam.Grants = grants
				if e = t.put("access-policy", &iam); e != nil {
					return e
				}
			}
			v.State = "revoked"
			if e = t.put("identity-ticket", v); e != nil {
				return e
			}
			t.event("identity.invitation.revoked", v.ID, "Invitation and its associated grant revoked; other grants are unchanged", nil)
			result = invitationView(v)
		default:
			return Bad("Unknown identity operation.")
		}
		return nil
	})
	return result, e
}

// CheckIdentityTicket exposes only the minimum enrollment form data after proof
// of possession of a live, tenant-bound secret. It never accepts a ticket ID.
func (s *Service) CheckIdentityTicket(purpose, token string) (any, error) {
	var out any
	e := s.Store.Read(func(t *Tx) error {
		v, e := s.ticket(t, purpose, token)
		if e != nil {
			return e
		}
		mfa := false
		if v.TargetID != "" {
			f, e := get[authFactor](t, "auth-factor", v.TargetID)
			if e == nil {
				mfa = f.Enabled
			} else if StatusOf(e) != 404 {
				return e
			}
		}
		out = map[string]any{"email": v.Email, "name": v.Name, "existing": v.TargetID != "", "mfaRequired": mfa, "expiresAt": v.ExpiresAt, "workspaceName": s.WorkspaceName, "kind": v.Kind, "accessExpiresAt": v.AccessExpiresAt}
		return nil
	})
	return out, e
}

// CompleteIdentityTicket does not establish a session. Password recovery retains
// MFA, consumes a live factor, revokes credentials and every recovery link.
func (s *Service) CompleteIdentityTicket(purpose, token, password, code string) error {
	if len(password) < 16 || len(password) > 1024 || len(code) > 80 {
		return Bad("Use a password of 16–1024 characters and a valid verification code.")
	}
	var initial *identityTicket
	var existing *User
	e := s.Store.Read(func(t *Tx) error {
		var e error
		initial, e = s.ticket(t, purpose, token)
		if e != nil {
			return e
		}
		if initial.TargetID != "" {
			existing, e = get[User](t, "user", initial.TargetID)
		}
		return e
	})
	if e != nil {
		return e
	}
	hash := ""
	if purpose == "invite" && existing != nil {
		if !CheckPassword(password, existing.PasswordHash) {
			return Bad("The current password or verification code is incorrect.")
		}
	} else {
		hash, e = PasswordHash(password)
		if e != nil {
			return e
		}
	}
	var verificationErr error
	e = s.Store.Write(Principal{ID: "identity-service", Name: "Identity service", Role: "admin"}, func(t *Tx) error {
		v, e := s.ticket(t, purpose, token)
		if e != nil {
			return e
		}
		var u *User
		if v.TargetID != "" {
			u, e = get[User](t, "user", v.TargetID)
			if e != nil || existing == nil || u.Version != existing.Version {
				return invalidTicket()
			}
			f, fe := get[authFactor](t, "auth-factor", u.ID)
			if fe != nil && StatusOf(fe) != 404 {
				return fe
			}
			if fe == nil && f.Enabled {
				verificationErr = s.checkFactor(f, code, time.Now().Unix())
				if e = t.put("auth-factor", f); e != nil {
					return e
				}
				if verificationErr != nil {
					t.silent = true
					return nil
				}
			}
		} else {
			for _, x := range all[User](t, "user") {
				if x.Email == v.Email {
					return invalidTicket()
				}
			}
			if purpose != "invite" {
				return invalidTicket()
			}
			u = &User{Name: v.Name, Email: v.Email, Role: "member", PasswordHash: hash, MembershipKind: v.Kind, MembershipExpiresAt: v.AccessExpiresAt}
			if e = t.put("user", u); e != nil {
				return e
			}
		}
		if purpose == "recover" {
			u.PasswordHash = hash
			if e = t.put("user", u); e != nil {
				return e
			}
			if e = revokeUserCredentials(t, u.ID); e != nil {
				return e
			}
			for _, x := range all[identityTicket](t, "identity-ticket") {
				if x.ID != v.ID && x.Purpose == "recover" && x.TargetID == u.ID && x.State == "pending" {
					x.State = "revoked"
					if e = t.put("identity-ticket", x); e != nil {
						return e
					}
				}
			}
			if s.IdentityMailer != nil {
				if e = s.queueIdentityMail(t, "", u.Email, "Your Strata password changed", "Your password for "+s.WorkspaceName+" was changed. All sessions and API tokens were revoked. Your MFA settings are unchanged. If this was not you, contact your tenant administrator."); e != nil {
					return e
				}
			}
		} else {
			iam := t.accessPolicy()
			if len(iam.Grants) >= 5000 {
				return Bad("Tenant grant limit reached. Contact an administrator.")
			}
			iam.Grants = append(iam.Grants, AccessGrant{ID: "invite-" + v.ID, UserID: u.ID, RoleID: v.RoleID, BaseID: v.BaseID, ExpiresAt: v.AccessExpiresAt})
			if e = t.put("access-policy", &iam); e != nil {
				return e
			}
		}
		v.State = "accepted"
		if purpose == "recover" {
			v.State = "used"
		}
		if e = t.put("identity-ticket", v); e != nil {
			return e
		}
		t.event("identity."+purpose+".completed", u.ID, "Identity link consumed", nil)
		return nil
	})
	if e != nil {
		return e
	}
	if verificationErr != nil {
		if StatusOf(verificationErr) == 429 {
			return verificationErr
		}
		return Bad("The current password or verification code is incorrect.")
	}
	return nil
}

type recoveryThrottle struct {
	Meta
	Count int   `json:"count"`
	Until int64 `json:"until"`
}

func (s *Service) RequestPasswordRecovery(email string) error {
	email = strings.ToLower(strings.TrimSpace(email))
	if !validateEmail(email) {
		return Bad("Provide a valid email address.")
	}
	if s.IdentityMailer == nil || s.IdentityPublicURL == "" || len(s.SecurityKey) != 32 {
		return &Problem{503, "Password recovery email is not configured. Contact your tenant administrator."}
	}
	// The HTTP layer returns an identical, time-normalized receipt. Unknown and
	// known addresses share a persistent quota so a restart cannot enable spam.
	token := "it_" + Secret()
	return s.Store.Write(Principal{ID: "identity-service", Name: "Identity service", Role: "admin"}, func(t *Tx) error {
		key := HashToken("recovery-throttle/" + email)
		now := time.Now().Unix()
		quota, e := get[recoveryThrottle](t, "identity-throttle", key)
		if StatusOf(e) == 404 {
			quota = &recoveryThrottle{Meta: Meta{ID: key}}
		} else if e != nil {
			return e
		}
		if quota.Until <= now {
			quota.Count = 0
			quota.Until = now + 900
		}
		if quota.Count >= 3 {
			return nil
		}
		if quota.Version == 0 && len(all[recoveryThrottle](t, "identity-throttle")) >= 10000 {
			return nil
		}
		quota.Count++
		t.silent = true
		if e = t.put("identity-throttle", quota); e != nil {
			return e
		}
		var u *User
		for _, x := range all[User](t, "user") {
			if x.Email == email && activeUser(x) {
				u = x
				break
			}
		}
		if u == nil || len(all[identityTicket](t, "identity-ticket")) >= 10000 || len(all[identityMail](t, "identity-mail")) >= 10000 {
			return nil
		}
		v := &identityTicket{Meta: Meta{ID: ticketKey(s.TenantID, "recover", token)}, Purpose: "recover", Email: email, Name: u.Name, TargetID: u.ID, TargetVersion: u.Version, ExpiresAt: time.Now().UTC().Add(15 * time.Minute).Format(time.RFC3339), State: "pending"}
		if e = t.put("identity-ticket", v); e != nil {
			return e
		}
		link := s.IdentityPublicURL + "/#recover/" + token
		return s.queueIdentityMail(t, v.ID, email, "Reset your Strata password", "A password reset was requested for "+s.WorkspaceName+".\n\nOpen this private, single-use link within 15 minutes:\n"+link+"\n\nYour authenticator or recovery code is still required when MFA is enabled. If you did not request this, ignore the message. No account change has occurred.")
	})
}

// IdentityMailer is configured by the operator, never by untrusted account data.
type IdentityMailer interface {
	Send(context.Context, string, string, string) error
}
type identityMail struct {
	Meta
	TicketID    string `json:"ticketId"`
	Payload     string `json:"payload"` // Authenticated ciphertext containing recipient/body.
	State       string `json:"state"`
	Attempts    int    `json:"attempts"`
	NextAttempt int64  `json:"nextAttempt"`
	LeaseUntil  int64  `json:"leaseUntil"`
	Lease       string `json:"lease"`
}

func (s *Service) queueIdentityMail(t *Tx, ticket, email, subject, text string) error {
	if len(all[identityMail](t, "identity-mail")) >= 10000 {
		return &Problem{503, "Identity mail queue is full."}
	}
	m := &identityMail{Meta: Meta{ID: ID()}, TicketID: ticket, State: "pending"}
	payload, _ := json.Marshal([]string{email, subject, text})
	var e error
	m.Payload, e = s.sealFactor("identity-mail:"+m.ID, payload)
	if e != nil {
		return e
	}
	return t.put("identity-mail", m)
}

// DeliverIdentityMail leases at most one message. Retries may repeat an email,
// but never mint another link or repeat the business mutation.
func (s *Service) DeliverIdentityMail(ctx context.Context) error {
	if s.IdentityMailer == nil {
		return nil
	}
	var selected *identityMail
	e := s.Store.Write(Principal{}, func(t *Tx) error {
		now := time.Now().Unix()
		rows := all[identityMail](t, "identity-mail")
		sort.Slice(rows, func(i, j int) bool { return rows[i].CreatedAt < rows[j].CreatedAt })
		for _, m := range rows {
			if (m.State != "pending" && m.State != "sending") || m.NextAttempt > now || m.LeaseUntil > now {
				continue
			}
			if m.TicketID != "" {
				v, e := get[identityTicket](t, "identity-ticket", m.TicketID)
				valid := e == nil && v.State == "pending" && !expires(v.ExpiresAt, time.Now())
				if valid && v.Purpose == "invite" {
					valid = !expires(v.AccessExpiresAt, time.Now()) && t.issuedAuthority(v) == nil
				}
				if valid && v.TargetID != "" {
					u, ue := get[User](t, "user", v.TargetID)
					valid = ue == nil && activeUser(u) && u.Version == v.TargetVersion && u.Email == v.Email
				}
				if !valid {
					m.State = "cancelled"
					m.Payload = ""
					m.Lease = ""
					t.silent = true
					return t.put("identity-mail", m)
				}
			}
			if m.Attempts >= 5 {
				m.State = "failed"
				m.Payload = ""
				m.Lease = ""
				t.silent = true
				return t.put("identity-mail", m)
			}
			m.State = "sending"
			m.Attempts++
			m.LeaseUntil = now + 90
			m.Lease = Secret()
			t.silent = true
			if e := t.put("identity-mail", m); e != nil {
				return e
			}
			selected = m
			break
		}
		return nil
	})
	if e != nil || selected == nil {
		return e
	}
	payload, e := s.openFactor("identity-mail:"+selected.ID, selected.Payload)
	var content []string
	if e == nil {
		e = json.Unmarshal(payload, &content)
		if e == nil && len(content) != 3 {
			e = fmt.Errorf("invalid identity email")
		}
	}
	if e == nil {
		bounded, cancel := context.WithTimeout(ctx, 30*time.Second)
		e = s.IdentityMailer.Send(bounded, content[0], content[1], content[2])
		cancel()
	}
	delivered := e == nil
	return s.Store.Write(Principal{}, func(t *Tx) error {
		m, err := get[identityMail](t, "identity-mail", selected.ID)
		if err != nil {
			return err
		}
		if subtle.ConstantTimeCompare([]byte(m.Lease), []byte(selected.Lease)) != 1 {
			return nil
		}
		m.Lease = ""
		m.LeaseUntil = 0
		if delivered {
			m.State = "sent"
			m.Payload = ""
		} else if m.Attempts >= 5 {
			m.State = "failed"
			m.Payload = ""
		} else {
			m.State = "pending"
			m.NextAttempt = time.Now().Unix() + int64(1<<m.Attempts)*15
		}
		t.silent = true
		return t.put("identity-mail", m)
	})
}
func (s *Service) RunIdentityMail(ctx context.Context) {
	tick := time.NewTicker(2 * time.Second)
	maintenance := time.NewTicker(time.Minute)
	defer tick.Stop()
	defer maintenance.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			_ = s.DeliverIdentityMail(ctx)
		case <-maintenance.C:
			_ = s.CleanIdentityHistory()
		}
	}
}
func (s *Service) CleanIdentityHistory() error {
	return s.Store.Write(Principal{}, func(t *Tx) error {
		now := time.Now()
		t.silent = true
		for _, q := range all[recoveryThrottle](t, "identity-throttle") {
			if q.Until < now.Unix() {
				if e := t.remove("identity-throttle", q.ID, q.Version); e != nil {
					return e
				}
			}
		}
		for _, m := range all[identityMail](t, "identity-mail") {
			created, e := time.Parse(time.RFC3339, m.CreatedAt)
			if e == nil && now.Sub(created) > 30*24*time.Hour {
				if e = t.remove("identity-mail", m.ID, m.Version); e != nil {
					return e
				}
			}
		}
		for _, v := range all[identityTicket](t, "identity-ticket") {
			end, e := time.Parse(time.RFC3339, v.ExpiresAt)
			// Accepted invitations remain the auditable revocation handle.
			if v.State != "accepted" && e == nil && now.Sub(end) > 30*24*time.Hour {
				if e = t.remove("identity-ticket", v.ID, v.Version); e != nil {
					return e
				}
			}
		}
		return nil
	})
}
