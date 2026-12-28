package core

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// The external Worker receives no Dayguild credentials. Read links carry an
// encrypted reference so each GET (including Range) can be checked against
// the current session, membership and result. Upload grants are separate.
type resultLink struct {
	Mode     string `json:"mode"`
	Days     int64  `json:"days,omitempty"`
	Guild    string `json:"guild"`
	Audience string `json:"aud"`
	Key      string `json:"key"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
	Exp      int64  `json:"exp"`
	Version  string `json:"version,omitempty"`
	Name     string `json:"name,omitempty"`
	Kind     string `json:"kind,omitempty"`
	Download bool   `json:"download,omitempty"`
	Proof    string `json:"proof,omitempty"`
}

func macResult(key, msg string) string {
	secret, _ := hex.DecodeString(key)
	h := hmac.New(sha256.New, secret)
	h.Write([]byte(msg))
	return hex.EncodeToString(h.Sum(nil))
}

func (s *Service) resultLink(r *resultRevision, n int, mode string, expires int64) resultLink {
	f := r.Manifest.Files[n]
	return resultLink{Mode: mode, Guild: s.TenantID, Audience: r.Endpoint,
		Key:  strings.Join([]string{"dayguild", "v1", s.TenantID, r.Project, r.ID, r.Objects[n]}, "/"),
		Size: f.Size, SHA256: f.SHA256, Exp: expires}
}

func (l resultLink) url(key string) string {
	b := base64.RawURLEncoding.EncodeToString(mustJSON(l))
	return l.Audience + "/v1/file?t=" + b + "." + macResult(key, "link\n"+b)
}

func (l resultLink) receipt(key, receipt string) (string, error) {
	v, sig, ok := strings.Cut(receipt, ".")
	msg := fmt.Sprintf("receipt\n%s\n%d\n%s\n%s", l.Key, l.Size, l.SHA256, v)
	if !ok || !entityIDPattern.MatchString(v) || !hmac.Equal([]byte(sig), []byte(macResult(key, msg))) {
		return "", Bad("Storage did not confirm the expected file.")
	}
	return v, nil
}

func (s *Service) openResult(t *Tx, p Principal, a ResultAction) (any, error) {
	r, e := get[resultRevision](t, resultKind, a.ID)
	if e != nil || !r.visible(p) || r.State == "revoked" || !t.resultProject(p, r.Project) || t.resultRecord(p, r.Project, r.Record) == nil {
		return nil, Missing()
	}
	n := r.file(p, a.FileID)
	st := t.resultStore(r.Project)
	if n < 0 || st.Endpoint != r.Endpoint {
		return nil, Missing()
	}
	key, e := s.resultKey(st)
	if e != nil {
		return nil, e
	}
	expires := time.Now().UTC().Add(5 * time.Minute)
	l := s.resultLink(r, n, "read", expires.Unix())
	f := r.Manifest.Files[n]
	l.Name, l.Kind, l.Version, l.Download = f.Name, f.Kind, r.Versions[n], a.Download || f.Kind == "build" || f.Kind == "source"
	proof := &SharedItem{Meta: Meta{ID: "read-" + r.ID}}
	if e = s.sharedSeal(proof, p.SessionID); e != nil {
		return nil, e
	}
	l.Proof = proof.Private
	return map[string]any{"url": l.url(key), "expiresAt": expires.Format(time.RFC3339)}, nil
}

func (s *Service) VerifyResult(token string) bool {
	b, sig, ok := strings.Cut(token, ".")
	raw, e := base64.RawURLEncoding.DecodeString(b)
	var l resultLink
	if !ok || e != nil || json.Unmarshal(raw, &l) != nil || l.Exp <= time.Now().Unix() || l.Guild != s.TenantID {
		return false
	}
	parts := strings.Split(l.Key, "/")
	if len(parts) != 6 || !entityIDPattern.MatchString(parts[3]) || !entityIDPattern.MatchString(parts[4]) {
		return false
	}
	if l.Mode == "expire" {
		return s.expireResult(l, parts, b, sig, time.Now().UTC())
	}
	if l.Mode != "read" {
		return false
	}
	err := s.Store.Read(func(t *Tx) error {
		st := t.resultStore(parts[3])
		key, e := s.resultKey(st)
		if e != nil || st.Endpoint != l.Audience || !hmac.Equal([]byte(sig), []byte(macResult(key, "link\n"+b))) {
			return Forbidden()
		}
		r, e := get[resultRevision](t, resultKind, parts[4])
		if e != nil || r.Project != st.ID || r.Endpoint != st.Endpoint || r.Published == "" || r.State == "revoked" {
			return Forbidden()
		}
		sessionID, e := s.sharedContent(&SharedItem{Meta: Meta{ID: "read-" + r.ID}, Private: l.Proof})
		if e != nil || sessionID == "" {
			return Forbidden()
		}
		sess, e := get[BrowserSession](t, "browser-session", sessionID)
		if e != nil || sess.Grant != nil {
			return Forbidden()
		}
		u, e := get[User](t, "user", sess.UserID)
		if e != nil {
			return Forbidden()
		}
		p := principal(u)
		p.SessionID = sessionID
		if t.validatePrincipal(p) != nil || !t.resultProject(p, r.Project) || t.resultRecord(p, r.Project, r.Record) == nil {
			return Forbidden()
		}
		n := r.file(p, parts[5])
		if n < 0 || s.resultLink(r, n, l.Mode, l.Exp).Key != l.Key || r.Versions[n] != l.Version {
			return Forbidden()
		}
		return nil
	})
	return err == nil
}

// The owner's optional scheduled cleanup sends a short-lived proof per object.
// Withdraw the whole revision before authorizing its first deletion, under the
// same transaction as human review. Approved and accepted versions are pinned.
// Subsequent sweeps can finish a partially completed cleanup after an outage.
func (s *Service) expireResult(l resultLink, parts []string, payload, sig string, now time.Time) bool {
	if l.Exp <= now.Unix() || l.Exp > now.Unix()+120 || l.Days < 7 || l.Days > 3650 ||
		parts[0] != "dayguild" || parts[1] != "v1" || parts[2] != s.TenantID || !entityIDPattern.MatchString(l.Version) {
		return false
	}
	return s.Store.Write(Principal{}, func(t *Tx) error {
		st := t.resultStore(parts[3])
		key, e := s.resultKey(st)
		if e != nil || l.Audience != st.Endpoint || !hmac.Equal([]byte(sig), []byte(macResult(key, "expire\n"+payload))) {
			return Forbidden()
		}
		r, e := get[resultRevision](t, resultKind, parts[4])
		if e != nil || r.Project != st.ID || r.Endpoint != st.Endpoint || !eligibleToExpire(r, parts[5], l.Version, now, l.Days) {
			return Forbidden()
		}
		if r.ExpiredAt != "" {
			return nil
		}
		r.ExpiredAt = Now()
		r.State = "revoked"
		t.event("results.expired", r.Record, "Project files expired", map[string]string{"revision": r.ID})
		return t.put(resultKind, r)
	}) == nil
}

func eligibleToExpire(r *resultRevision, object, version string, now time.Time, days int64) bool {
	if days < 7 || days > 3650 || r.AcceptedAt != "" {
		return false
	}
	since := r.Published
	switch r.State {
	case "ready", "changes_requested", "revoked":
		if since == "" && r.ExpiredAt != "" {
			since = r.CreatedAt
		}
	case "failed", "uploading":
		if since != "" || r.Expires > now.Unix() {
			return false
		}
		since = r.CreatedAt
	default:
		return false
	}
	stamp, err := time.Parse(time.RFC3339Nano, since)
	if err != nil || stamp.After(now.AddDate(0, 0, -int(days))) {
		return false
	}
	for i, id := range r.Objects {
		if id == object {
			return r.Published == "" || i < len(r.Versions) && r.Versions[i] == version
		}
	}
	return false
}
