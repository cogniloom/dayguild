package guild

import (
	"net/http"

	"github.com/cogniloom/dayguild/internal/core"
)

func (s *Server) handleResults(w http.ResponseWriter, r *http.Request, i *instance, p core.Principal, op string) error {
	var a core.ResultAction
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if e := decodeBody(w, r, &a); e != nil {
		return e
	}
	out, e := i.svc.GuildResults(p, op, a)
	if e == nil {
		output(w, 200, out)
	}
	return e
}

func (s *Server) workerResults(w http.ResponseWriter, r *http.Request, i *instance, id, token string) error {
	var a core.PublishAction
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	if e := decodeBody(w, r, &a); e != nil {
		return e
	}
	out, e := i.svc.PublishResult(id, token, r.Header.Get("X-Dayguild-Installation"), a)
	if e == nil {
		output(w, 200, out)
	}
	return e
}

// The separate storage Worker calls back for authorization before serving
// each file or range. Only a signed capability is accepted, never a path,
// a forwarded browser cookie or a storage credential.
func (s *Server) verifyResult(w http.ResponseWriter, r *http.Request) {
	var a struct{ GuildID, Token string }
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if decodeBody(w, r, &a) != nil || !idPattern.MatchString(a.GuildID) || len(a.Token) < 65 {
		fail(w, core.Forbidden())
		return
	}
	i, release, e := s.acquire(a.GuildID)
	if e != nil {
		fail(w, core.Forbidden())
		return
	}
	defer release()
	if !i.svc.VerifyResult(a.Token) {
		fail(w, core.Forbidden())
		return
	}
	output(w, http.StatusNoContent, nil)
}
