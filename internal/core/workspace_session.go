package core

import "time"

// SessionGrant binds a destination session to a locally authenticated root
// session and an explicit, version-bound account link. It is never an API token.
// These identifiers are internal; none is a bearer credential.
type SessionGrant struct {
	IdentityID    string `json:"identityId"`
	SourceTenant  string `json:"sourceTenant"`
	SourceUser    string `json:"sourceUser"`
	SourceSession string `json:"sourceSession"`
	SourceVersion int64  `json:"sourceVersion"`
	TargetTenant  string `json:"targetTenant"`
	TargetUser    string `json:"targetUser"`
	TargetVersion int64  `json:"targetVersion"`
	Expires       int64  `json:"expires"`
}

// LocalBrowserProof only accepts a session established using this tenant's own
// password/MFA. Refusing federated roots prevents trust cycles and recursive locks.
func (s *Service) LocalBrowserProof(id string) (Principal, *BrowserSession, error) {
	return s.browserSessionIdentity(id, false)
}

// BrowserProof is used only inside the origin router to check a handoff's source
// session. HTTP callers must instead supply their raw HttpOnly session cookie.
func (s *Service) BrowserProof(id string) (Principal, *BrowserSession, error) {
	return s.browserSessionIdentity(id, true)
}

func (s *Service) MFARequired(p Principal) (bool, error) {
	var enabled bool
	e := s.Store.Read(func(t *Tx) error {
		if e := t.validatePrincipal(p); e != nil {
			return e
		}
		f, e := get[authFactor](t, "auth-factor", p.ID)
		if StatusOf(e) == 404 {
			return nil
		}
		if e != nil {
			return e
		}
		enabled = f.Enabled
		return nil
	})
	return enabled, e
}

// NewWorkspaceSession is called only after the router's same-browser, single-use
// handoff. Local membership remains the authority for every destination action.
func (s *Service) NewWorkspaceSession(p Principal, agent string, grant SessionGrant) (string, *BrowserSession, error) {
	if grant.TargetTenant != s.TenantID || grant.TargetUser != p.ID || grant.TargetVersion != p.UserVersion || grant.Expires <= time.Now().Unix() || s.ValidateSessionGrant == nil {
		return "", nil, Forbidden()
	}
	if e := s.ValidateSessionGrant(&grant); e != nil {
		return "", nil, e
	}
	var u *User
	e := s.Store.Read(func(t *Tx) error {
		var e error
		u, e = get[User](t, "user", p.ID)
		if e != nil || !activeUser(u) || u.Version != p.UserVersion {
			return Forbidden()
		}
		return nil
	})
	if e != nil {
		return "", nil, e
	}
	return s.newBrowserSession(u, agent, &grant)
}
