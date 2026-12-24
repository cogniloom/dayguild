package githubapp

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// GitHub endpoints use both page numbers and opaque before/after cursors. Only
// pagination values are copied; host, path and filters remain server-controlled.
func paginationNext(h http.Header, current, base string) (string, bool, error) {
	for _, part := range strings.Split(h.Get("Link"), ",") {
		if !strings.Contains(part, `rel="next"`) {
			continue
		}
		a, b := strings.Index(part, "<"), strings.Index(part, ">")
		if a < 0 || b <= a {
			return "", false, fmt.Errorf("invalid pagination header")
		}
		next, e := url.Parse(part[a+1 : b])
		if e != nil || next.User != nil || (next.Host != "" && (next.Host != "api.github.com" || next.Scheme != "https")) {
			return "", false, fmt.Errorf("untrusted pagination target")
		}
		root, e := url.Parse(base)
		if e != nil {
			return "", false, e
		}
		if next.EscapedPath() != "" && next.EscapedPath() != root.EscapedPath() {
			return "", false, fmt.Errorf("pagination changed endpoint")
		}
		q, nq := root.Query(), next.Query()
		q.Del("page")
		q.Del("before")
		q.Del("after")
		q.Set("per_page", "100")
		if after := nq.Get("after"); after != "" {
			if len(after) > 4096 {
				return "", false, fmt.Errorf("pagination cursor too large")
			}
			q.Set("after", after)
		} else if before := nq.Get("before"); before != "" {
			if len(before) > 4096 {
				return "", false, fmt.Errorf("pagination cursor too large")
			}
			q.Set("before", before)
		} else {
			page, e := strconv.Atoi(nq.Get("page"))
			if e != nil || page < 1 {
				return "", false, fmt.Errorf("invalid next page")
			}
			q.Set("page", strconv.Itoa(page))
		}
		root.RawQuery = q.Encode()
		root.Fragment = ""
		result := root.RequestURI()
		old, _ := url.Parse(current)
		if old.EscapedPath() == root.EscapedPath() && old.Query().Encode() == root.Query().Encode() {
			return "", false, fmt.Errorf("pagination did not advance")
		}
		return result, true, nil
	}
	return "", false, nil
}
