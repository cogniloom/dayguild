package guild

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// A pending link may live only in this process, for at most 10 minutes.
// No OpenAI credential is involved. The personal runner authenticates its
// first poll using a separate secret that is never placed in a browser URL.
type connection struct {
	digest, code, token string
	expires             time.Time
}
type linkStore struct {
	sync.Mutex
	pending map[string]*connection
}

func (s *linkStore) prune(now time.Time) {
	for id, v := range s.pending {
		if !now.Before(v.expires) {
			delete(s.pending, id)
		}
	}
}
func linkRandom(n int) string {
	data := make([]byte, n)
	if _, err := rand.Read(data); err != nil {
		panic("randomness unavailable")
	}
	return hex.EncodeToString(data)
}
func expiredLink() error {
	return &core.Problem{Status: 410, Message: "This connection request has expired or was already used. Reopen Dayguild Connect."}
}
func (s *Server) startLink(w http.ResponseWriter, r *http.Request, host string) error {
	if !s.limit("connect/"+host, 6) {
		return busy()
	}
	if e := decodeBody(w, r, &struct{}{}); e != nil {
		return e
	}
	id, secret := linkRandom(16), linkRandom(32)
	n, e := rand.Int(rand.Reader, big.NewInt(100000000))
	if e != nil {
		return e
	}
	code := fmt.Sprintf("%08d", n)
	now := time.Now()
	s.links.Lock()
	s.links.prune(now)
	if s.links.pending == nil {
		s.links.pending = make(map[string]*connection)
	}
	if len(s.links.pending) >= 2048 {
		s.links.Unlock()
		return busy()
	}
	s.links.pending[id] = &connection{digest: core.HashToken(secret), code: code, expires: now.Add(10 * time.Minute)}
	s.links.Unlock()
	output(w, 200, map[string]any{"id": id, "secret": secret, "code": code, "expiresIn": 600})
	return nil
}
func (s *Server) pollLink(w http.ResponseWriter, r *http.Request) error {
	var q struct{ ID string }
	if e := decodeBody(w, r, &q); e != nil {
		return e
	}
	s.links.Lock()
	v := s.links.pending[q.ID]
	if v == nil || !time.Now().Before(v.expires) {
		delete(s.links.pending, q.ID)
		s.links.Unlock()
		return expiredLink()
	}
	auth := r.Header.Get("Authorization")
	if len(auth) != 71 || auth[:7] != "Bearer " || subtle.ConstantTimeCompare([]byte(v.digest), []byte(core.HashToken(auth[7:]))) != 1 {
		s.links.Unlock()
		return unauthorized()
	}
	token := v.token
	if token != "" {
		delete(s.links.pending, q.ID)
	}
	s.links.Unlock()
	if token == "" {
		output(w, 204, nil)
	} else {
		output(w, 200, map[string]string{"token": token})
	}
	return nil
}
func (s *Server) linkInfo(w http.ResponseWriter, r *http.Request) error {
	id := r.URL.Query().Get("id")
	s.links.Lock()
	v := s.links.pending[id]
	if v == nil || !time.Now().Before(v.expires) || v.token != "" {
		s.links.Unlock()
		return expiredLink()
	}
	code := v.code
	s.links.Unlock()
	output(w, 200, map[string]string{"code": code})
	return nil
}
func (s *Server) approveLink(w http.ResponseWriter, r *http.Request, i *instance, p core.Principal) error {
	if !s.limit("approve/"+p.ID, 6) {
		return busy()
	}
	var q struct {
		ID             string
		Consent        bool
		PairBackground *bool
	}
	if e := decodeBody(w, r, &q); e != nil {
		return e
	}
	if !q.Consent {
		return core.Bad("Confirm the matching code and consent to connect this device.")
	}
	s.links.Lock()
	defer s.links.Unlock()
	v := s.links.pending[q.ID]
	if v == nil || !time.Now().Before(v.expires) || v.token != "" {
		return expiredLink()
	}
	token, e := i.svc.GuildAction(p, "connect", core.GuildAction{Mode: "byos", PairBackground: q.PairBackground})
	if e != nil {
		return e
	}
	v.token = token
	v.expires = time.Now().Add(60 * time.Second)
	output(w, 200, map[string]bool{"ok": true})
	return nil
}

var downloads = map[string]string{
	"linux-amd64": "dayguild-worker", "darwin-arm64": "dayguild-worker",
	"darwin-arm64.zip": "Dayguild-Connect-macOS.zip", "linux-amd64.tar.gz": "Dayguild-Connect-Linux.tar.gz",
	"windows-amd64.zip": "Dayguild-Connect-Windows-x64.zip",
	"windows-arm64.zip": "Dayguild-Connect-Windows-ARM64.zip",
}

func (s *Server) availableDownloads() []string {
	a := []string{}
	if s.c.Downloads != "" {
		for k := range downloads {
			if st, e := os.Stat(filepath.Join(s.c.Downloads, k)); e == nil && st.Mode().IsRegular() && st.Size() > 0 {
				a = append(a, k)
			}
		}
	}
	return a
}
