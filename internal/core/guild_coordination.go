package core

// Coordination is a shared assignment policy. Guests see the same routing
// as the owner without access to the owner's private jobs or preferences.
func (t *Tx) dawnCoordinates() bool {
	if t.store.guild == nil {
		return false
	}
	for _, u := range all[User](t.unrestricted(), "user") {
		if u.Role == "admin" && activeUser(u) {
			return t.personal(u.ID).DawnCoordinates
		}
	}
	return false
}

func (s *Service) GuildCoordination(p Principal, enabled bool, version int64) error {
	if !hiringOwner(p) || p.guildMCP != nil || p.UserVersion > 0 && p.SessionID == "" || s.Store.guild == nil {
		return Forbidden()
	}
	return s.Store.Write(p, func(t *Tx) error {
		if err := t.validatePrincipal(p); err != nil {
			return err
		}
		a := t.personal(p.ID)
		if a.CoordinationVersion != version {
			return Conflict()
		}
		if a.DawnCoordinates == enabled {
			return nil
		}
		a.DawnCoordinates = enabled
		a.CoordinationVersion++
		a.ReleaseReviews = nil
		a.ReviewUntil, a.ReviewGrant, a.ReviewInstallation = 0, 0, ""
		return t.put(guildPrivate, a)
	})
}
