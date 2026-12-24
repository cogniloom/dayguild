package httpapi

// SessionCookieName uses the browser-enforced host-only prefix on HTTPS. The
// unprefixed development cookie is never accepted by a secure deployment; a
// sibling subdomain therefore cannot inject a parent-domain login cookie.
func SessionCookieName(secure bool) string {
	if secure {
		return "__Host-strata_session"
	}
	return "strata_session"
}
