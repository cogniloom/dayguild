package tenancy

import (
	"crypto/subtle"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"sync"
	"time"
)

const handoffLifetime = 3 * time.Minute
const maxHandoffs = 4096
const maxSourceHandoffs = 16
const maxTenantHandoffs = 256

type handoff struct {
	Kind          string
	Stage         string
	Source        member
	Target        member
	TargetSession string
	SourceSession string
	NonceHash     string
	Expires       time.Time
}
type handoffs struct {
	mu      sync.Mutex
	entries map[string]*handoff
}

func newHandoffs() *handoffs { return &handoffs{entries: map[string]*handoff{}} }
func (h *handoffs) issue(f handoff) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	sourceCount, tenantCount := 0, 0
	now := time.Now()
	for k, v := range h.entries {
		if !now.Before(v.Expires) {
			delete(h.entries, k)
			continue
		}
		if v.Source.Tenant == f.Source.Tenant {
			tenantCount++
			if v.Source.User == f.Source.User {
				sourceCount++
			}
		}
	}
	if len(h.entries) >= maxHandoffs || sourceCount >= maxSourceHandoffs || tenantCount >= maxTenantHandoffs {
		return "", &core.Problem{Status: 429, Message: "Workspace connection capacity reached. Try again later."}
	}
	token := "wf_" + core.Secret()
	f.Expires = time.Now().Add(handoffLifetime)
	f.Stage = "started"
	h.entries[core.HashToken(token)] = &f
	return token, nil
}
func (h *handoffs) use(token, kind, stage string, fn func(*handoff) error) error {
	if len(token) != 67 {
		return core.Bad("This workspace handoff is invalid or expired.")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	key := core.HashToken(token)
	f := h.entries[key]
	if f == nil || f.Kind != kind || f.Stage != stage || !time.Now().Before(f.Expires) {
		return core.Bad("This workspace handoff is invalid or expired.")
	}
	if e := fn(f); e != nil {
		return e
	}
	if f.Stage == "consumed" {
		delete(h.entries, key)
	}
	return nil
}

// rotate keeps the pre-approval handle from becoming a post-approval credential.
// A copied start URL cannot be pre-bound or polled to steal a later approval.
// The new handle is returned only to the approving browser; original expiry and
// source-session/target-nonce bindings remain unchanged.
func (h *handoffs) rotate(token, kind, stage, nextStage string, fn func(*handoff, string) error) error {
	if len(token) != 67 {
		return core.Bad("This workspace handoff is invalid or expired.")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	key := core.HashToken(token)
	f := h.entries[key]
	if f == nil || f.Kind != kind || f.Stage != stage || !time.Now().Before(f.Expires) {
		return core.Bad("This workspace handoff is invalid or expired.")
	}
	next := "wf_" + core.Secret()
	updated := *f
	if e := fn(&updated, next); e != nil {
		return e
	}
	updated.Stage = nextStage
	delete(h.entries, key)
	h.entries[core.HashToken(next)] = &updated
	return nil
}
func actorMember(inst *instance, p core.Principal) member {
	return member{Tenant: inst.tenant.ID, User: p.ID, Version: p.UserVersion}
}
func (rt *Runtime) valid(m member) (core.Principal, error) {
	inst := rt.byID(m.Tenant)
	if inst == nil {
		return core.Principal{}, core.Forbidden()
	}
	p, version, e := inst.service.LocalIdentity(m.User)
	if e != nil || version != m.Version {
		return core.Principal{}, core.Forbidden()
	}
	return p, nil
}
func (rt *Runtime) verifyGrant(g *core.SessionGrant) error {
	if g == nil || g.SourceTenant == g.TargetTenant || g.Expires <= time.Now().Unix() {
		return core.Forbidden()
	}
	a := member{Tenant: g.SourceTenant, User: g.SourceUser, Version: g.SourceVersion}
	b := member{Tenant: g.TargetTenant, User: g.TargetUser, Version: g.TargetVersion}
	if !rt.registry.linked(a, b, g.IdentityID) {
		return core.Forbidden()
	}
	root := rt.byID(a.Tenant)
	if root == nil {
		return core.Forbidden()
	}
	p, session, e := root.service.LocalBrowserProof(g.SourceSession)
	if e != nil || p.ID != a.User || p.UserVersion != a.Version || session.Expires < g.Expires {
		return core.Forbidden()
	}
	// Destination account/MFA changes increment its version and revoke sessions.
	// Source factor changes also revoke the root. Never compare email addresses.
	return nil
}
func (rt *Runtime) rootGrant(inst *instance, p core.Principal, session *core.BrowserSession, target member) (core.SessionGrant, error) {
	a := actorMember(inst, p)
	root := inst
	rootSession := session
	rootP := p
	if session.Grant != nil {
		g := session.Grant
		root = rt.byID(g.SourceTenant)
		if root == nil {
			return core.SessionGrant{}, core.Forbidden()
		}
		var e error
		rootP, rootSession, e = root.service.LocalBrowserProof(g.SourceSession)
		if e != nil {
			return core.SessionGrant{}, e
		}
		a = actorMember(root, rootP)
	}
	if a.Tenant == target.Tenant {
		return core.SessionGrant{}, core.Bad("Open the workspace where you originally signed in; that local session is already present.")
	}
	rows, e := rt.registry.group(a)
	if e != nil {
		return core.SessionGrant{}, e
	}
	identity := ""
	for _, m := range rows {
		if m.Tenant == target.Tenant && m.User == target.User && m.Version == target.Version {
			identity = m.Identity
		}
	}
	if identity == "" {
		return core.SessionGrant{}, core.Forbidden()
	}
	dest := rt.byID(target.Tenant)
	tp, e := rt.valid(target)
	if e != nil {
		return core.SessionGrant{}, e
	}
	required, e := dest.service.MFARequired(tp)
	if e != nil {
		return core.SessionGrant{}, e
	}
	strong, e := root.service.MFARequired(rootP)
	if e != nil {
		return core.SessionGrant{}, e
	}
	if required && !strong {
		return core.SessionGrant{}, core.Bad("The destination requires MFA. Sign in locally there or enable MFA in your sign-in workspace first.")
	}
	expires := rootSession.Expires
	if limit := time.Now().Add(8 * time.Hour).Unix(); expires > limit {
		expires = limit
	}
	return core.SessionGrant{IdentityID: identity, SourceTenant: a.Tenant, SourceUser: a.User, SourceVersion: a.Version, SourceSession: rootSession.ID, TargetTenant: target.Tenant, TargetUser: target.User, TargetVersion: target.Version, Expires: expires}, nil
}
func freshLocal(p core.Principal, s *core.BrowserSession) error {
	if s == nil {
		return core.Forbidden()
	}
	at, e := time.Parse(time.RFC3339Nano, s.CreatedAt)
	if p.LinkedSession || e != nil || time.Since(at) > 10*time.Minute {
		return &core.Problem{Status: 403, Message: "Sign out and sign in locally again before linking identities or creating a workspace. A recent password/MFA sign-in is required."}
	}
	return nil
}
func matchSource(f *handoff, inst *instance, p core.Principal) error {
	if f.Source.Tenant != inst.tenant.ID || f.Source.User != p.ID || f.Source.Version != p.UserVersion || subtle.ConstantTimeCompare([]byte(f.SourceSession), []byte(p.SessionID)) != 1 {
		return core.Forbidden()
	}
	return nil
}
func bridge(inst *instance, step, token string) string {
	return fmt.Sprintf("%s/#workspace/%s/%s", inst.tenant.PublicURL, step, token)
}
