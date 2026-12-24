package core

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
)

func sharedGet(t *Tx, id string) (*SharedItem, error) {
	return get[SharedItem](t, SharedEntityKind, id)
}
func sharedList(t *Tx, baseID, kind, parentID string) []*SharedItem {
	out := []*SharedItem{}
	for _, x := range all[SharedItem](t, SharedEntityKind) {
		if x.BaseID == baseID && (kind == "" || x.Kind == kind) && (parentID == "" || x.ParentID == parentID) {
			out = append(out, x)
		}
	}
	return out
}
func (s *Service) sharedAEAD() (cipher.AEAD, error) {
	b, e := aes.NewCipher(s.SecurityKey)
	if e != nil {
		return nil, e
	}
	return cipher.NewGCM(b)
}
func (s *Service) sharedSeal(x *SharedItem, content string) error {
	if x.ID == "" {
		x.ID = ID()
	}
	a, e := s.sharedAEAD()
	if e != nil {
		return e
	}
	n := make([]byte, a.NonceSize())
	if _, e = rand.Read(n); e != nil {
		return e
	}
	x.Private = base64.RawStdEncoding.EncodeToString(a.Seal(n, n, []byte(content), []byte("strata/shared/"+s.TenantID+"/"+x.ID)))
	return nil
}
func (s *Service) sharedContent(x *SharedItem) (string, error) {
	if x.Private == "" {
		return "", nil
	}
	a, e := s.sharedAEAD()
	if e != nil {
		return "", e
	}
	b, e := base64.RawStdEncoding.DecodeString(x.Private)
	if e != nil {
		return "", e
	}
	n := a.NonceSize()
	if len(b) < n {
		return "", fmt.Errorf("invalid shared ciphertext")
	}
	v, e := a.Open(nil, b[:n], b[n:], []byte("strata/shared/"+s.TenantID+"/"+x.ID))
	return string(v), e
}
func (t *Tx) validateShared(x *SharedItem) error {
	if _, e := get[Base](t.unrestricted(), "base", x.BaseID); e != nil {
		return Bad("A real base is required.")
	}
	valid := map[string]bool{}
	for _, k := range []string{"brand", "asset", "assetRevision", "comment", "review", "role", "agentConnection", "run", "attempt", "approval", "conversation", "message", "proposal", "skill", "occurrence", "inbox", "todoistMapping"} {
		valid[k] = true
	}
	if !valid[x.Kind] {
		return Bad("Invalid shared kind.")
	}
	if !json.Valid(x.Payload) {
		return Bad("Invalid shared payload.")
	}
	if old := t.raw(SharedEntityKind, x.ID); old != nil {
		var y SharedItem
		if e := json.Unmarshal(old, &y); e != nil {
			return e
		}
		if x.BaseID != y.BaseID || x.Kind != y.Kind || x.ParentID != y.ParentID || x.OwnerID != y.OwnerID || x.CreatedBy != y.CreatedBy {
			return Bad("Shared ownership is immutable.")
		}
	}
	if x.ParentID != "" {
		p, e := sharedGet(t.unrestricted(), x.ParentID)
		if e != nil || p.BaseID != x.BaseID {
			return Bad("Invalid shared parent.")
		}
	}
	if x.RecordID != "" {
		r, e := get[Record](t.unrestricted(), "record", x.RecordID)
		if e != nil || r.BaseID != x.BaseID {
			return Bad("Invalid shared record.")
		}
	}
	if x.Key != "" {
		for _, y := range sharedList(t.unrestricted(), x.BaseID, x.Kind, "") {
			if y.ID != x.ID && y.Key == x.Key {
				return Conflict()
			}
		}
	}
	return nil
}
