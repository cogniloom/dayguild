package httpapi

import (
	"strconv"
	"strings"
)

// Do not use a substring match: gzip;q=0 explicitly forbids gzip, and wildcard
// preferences apply only when the coding is not listed (RFC 9110 §12.5.3).
func acceptsGzip(values []string) bool {
	wildcard := false
	for _, value := range values {
		for _, item := range strings.Split(value, ",") {
			parts := strings.Split(item, ";")
			coding := strings.ToLower(strings.TrimSpace(parts[0]))
			if coding != "gzip" && coding != "*" {
				continue
			}
			quality := 1.0
			for _, parameter := range parts[1:] {
				name, value, ok := strings.Cut(strings.TrimSpace(parameter), "=")
				if !ok || !strings.EqualFold(strings.TrimSpace(name), "q") {
					quality = 0
					break
				}
				q, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
				if err != nil || !(q >= 0 && q <= 1) {
					quality = 0
					break
				}
				quality = q
			}
			if coding == "gzip" {
				return quality > 0
			}
			wildcard = quality > 0
		}
	}
	return wildcard
}

// Our weak validator identifies the semantic content of either representation.
// If-None-Match uses weak comparison and can contain a list or wildcard.
func matchesETag(values []string, etag string) bool {
	normalized := strings.TrimPrefix(etag, "W/")
	for _, value := range values {
		for _, candidate := range strings.Split(value, ",") {
			candidate = strings.TrimSpace(candidate)
			if candidate == "*" || strings.TrimPrefix(candidate, "W/") == normalized {
				return true
			}
		}
	}
	return false
}
