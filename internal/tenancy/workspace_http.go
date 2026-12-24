package tenancy

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/httpapi"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
)

type workspaceInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Origin      string `json:"origin"`
	AccountName string `json:"accountName"`
	Email       string `json:"email"`
	Role        string `json:"role"`
	Current     bool   `json:"current"`
}

func info(inst *instance, p core.Principal, current bool) workspaceInfo {
	return workspaceInfo{inst.tenant.ID, inst.tenant.Name, inst.tenant.PublicURL, p.Name, p.Email, p.Role, current}
}
func reply(w http.ResponseWriter, v any, e error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if e != nil {
		code := core.StatusOf(e)
		text := e.Error()
		if code >= 500 {
			text = "Workspace operation could not be completed. Check the current state before retrying."
		}
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": text, "status": code})
		return
	}
	_ = json.NewEncoder(w).Encode(v)
}
func decode[T any](w http.ResponseWriter, r *http.Request) (T, error) {
	var out T
	ct, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || ct != "application/json" {
		return out, &core.Problem{Status: 415, Message: "Use application/json."}
	}
	raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if e != nil {
		return out, core.Bad("Workspace request is too large or incomplete.")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if e := d.Decode(&out); e != nil {
		return out, core.Bad("Invalid workspace request.")
	}
	if d.Decode(new(any)) != io.EOF {
		return out, core.Bad("One JSON object is required.")
	}
	return out, nil
}
func flowCookieName(inst *instance) string {
	if strings.HasPrefix(inst.tenant.PublicURL, "https:") {
		return "__Host-strata_workspace_flow"
	}
	return "strata_workspace_flow"
}
func flowCookie(w http.ResponseWriter, inst *instance, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: flowCookieName(inst), Value: value, Path: "/", HttpOnly: true, Secure: strings.HasPrefix(inst.tenant.PublicURL, "https:"), SameSite: http.SameSiteStrictMode, MaxAge: age})
}
func sessionCookie(w http.ResponseWriter, inst *instance, value string, expires int64) {
	http.SetCookie(w, &http.Cookie{Name: httpapi.SessionCookieName(strings.HasPrefix(inst.tenant.PublicURL, "https:")), Value: value, Path: "/", HttpOnly: true, Secure: strings.HasPrefix(inst.tenant.PublicURL, "https:"), SameSite: http.SameSiteStrictMode, MaxAge: int(expires - time.Now().Unix())})
}
func (rt *Runtime) workspaceHTTP(inst *instance, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	if strings.HasPrefix(inst.tenant.PublicURL, "https:") {
		w.Header().Set("Strict-Transport-Security", "max-age=31536000")
	}
	origin := r.Header.Get("Origin")
	if (origin != "" && origin != inst.tenant.PublicURL) || (r.Method != "GET" && origin != inst.tenant.PublicURL) || r.Header.Get("Authorization") != "" {
		reply(w, nil, core.Forbidden())
		return
	}
	op := strings.TrimPrefix(r.URL.Path, "/api/workspaces")
	if op == "" && r.Method != "GET" || op != "" && r.Method != "POST" {
		w.WriteHeader(405)
		return
	}
	if op == "/switch/begin" || op == "/switch/finish" {
		rt.switchPublic(inst, w, r, op)
		return
	}
	cookie, e := r.Cookie(httpapi.SessionCookieName(strings.HasPrefix(inst.tenant.PublicURL, "https:")))
	if e != nil {
		reply(w, nil, &core.Problem{Status: 401, Message: "Sign in to this workspace first."})
		return
	}
	p, s, e := inst.service.BrowserIdentity(cookie.Value)
	if e != nil {
		reply(w, nil, e)
		return
	}
	if r.Method != "GET" && subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF-Token")), []byte(s.CSRF)) != 1 {
		reply(w, nil, core.Forbidden())
		return
	}
	if op == "" {
		v, e := rt.listWorkspaces(inst, p)
		reply(w, v, e)
		return
	}
	if op == "/provision" {
		a, e := decode[provisionRequest](w, r)
		if e != nil {
			reply(w, nil, e)
			return
		}
		v, e := rt.provision(inst, p, s, a)
		reply(w, v, e)
		return
	}
	if op == "/connect/start" {
		a, e := decode[struct {
			Origin string `json:"origin"`
		}](w, r)
		if e != nil {
			reply(w, nil, e)
			return
		}
		if e = freshLocal(p, s); e != nil {
			reply(w, nil, e)
			return
		}
		var target *instance
		rt.mu.RLock()
		for _, i := range rt.ids {
			if i.tenant.PublicURL == a.Origin {
				target = i
				break
			}
		}
		rt.mu.RUnlock()
		if target == nil || target == inst {
			reply(w, nil, core.Bad("Enter the exact origin of another workspace registered in this deployment."))
			return
		}
		token, e := rt.flows.issue(handoff{Kind: "connect", Source: actorMember(inst, p), SourceSession: s.ID, Target: member{Tenant: target.tenant.ID}})
		reply(w, map[string]string{"redirect": bridge(target, "connect-approve", token)}, e)
		return
	}
	if op == "/switch/start" || op == "/unlink" {
		a, e := decode[struct {
			TenantID string `json:"tenantId"`
		}](w, r)
		if e != nil {
			reply(w, nil, e)
			return
		}
		rows, e := rt.registry.group(actorMember(inst, p))
		if e != nil {
			reply(w, nil, e)
			return
		}
		var m member
		for _, v := range rows {
			if v.Tenant == a.TenantID {
				m = v
			}
		}
		target := rt.byID(m.Tenant)
		_, e = rt.valid(m)
		if target == nil || e != nil || target == inst {
			reply(w, nil, core.Forbidden())
			return
		}
		if op == "/unlink" {
			e = rt.registry.unlink(actorMember(inst, p), m)
			reply(w, map[string]bool{"unlinked": e == nil}, e)
			return
		}
		if s.Grant != nil && s.Grant.SourceTenant == target.tenant.ID {
			reply(w, map[string]string{"redirect": target.tenant.PublicURL + "/#workspaces"}, nil)
			return
		}
		if _, e = rt.rootGrant(inst, p, s, m); e != nil {
			reply(w, nil, e)
			return
		}
		token, e := rt.flows.issue(handoff{Kind: "switch", Source: actorMember(inst, p), SourceSession: s.ID, Target: m})
		reply(w, map[string]string{"redirect": bridge(target, "switch-begin", token)}, e)
		return
	}
	a, e := decode[struct {
		Flow string `json:"flow"`
	}](w, r)
	if e != nil {
		reply(w, nil, e)
		return
	}
	var result any
	switch op {
	case "/connect/info":
		e = rt.flows.use(a.Flow, "connect", "started", func(f *handoff) error {
			if f.Target.Tenant != inst.tenant.ID {
				return core.Forbidden()
			}
			sp, e := rt.valid(f.Source)
			if e != nil {
				return e
			}
			result = map[string]any{"source": info(rt.byID(f.Source.Tenant), sp, false), "target": info(inst, p, true)}
			return nil
		})
	case "/connect/approve":
		if e = freshLocal(p, s); e != nil {
			reply(w, nil, e)
			return
		}
		e = rt.flows.rotate(a.Flow, "connect", "started", "approved", func(f *handoff, next string) error {
			if f.Target.Tenant != inst.tenant.ID {
				return core.Forbidden()
			}
			if _, e := rt.valid(f.Source); e != nil {
				return e
			}
			f.Target = actorMember(inst, p)
			f.TargetSession = s.ID
			result = map[string]string{"redirect": bridge(rt.byID(f.Source.Tenant), "connect-finish", next)}
			return nil
		})
	case "/connect/finish":
		e = rt.flows.use(a.Flow, "connect", "approved", func(f *handoff) error {
			if e := matchSource(f, inst, p); e != nil {
				return e
			}
			if _, e := rt.valid(f.Target); e != nil {
				return e
			}
			target := rt.byID(f.Target.Tenant)
			tp, _, e := target.service.LocalBrowserProof(f.TargetSession)
			if e != nil || tp.ID != f.Target.User || tp.UserVersion != f.Target.Version {
				return core.Forbidden()
			}
			id, e := rt.registry.link(f.Source, f.Target)
			if e != nil {
				return e
			}
			f.Stage = "consumed"
			result = map[string]string{"identityId": id, "redirect": inst.tenant.PublicURL + "/#workspaces"}
			return nil
		})
	case "/switch/authorize":
		e = rt.flows.rotate(a.Flow, "switch", "bound", "authorized", func(f *handoff, next string) error {
			if e := matchSource(f, inst, p); e != nil {
				return e
			}
			if _, e := rt.rootGrant(inst, p, s, f.Target); e != nil {
				return e
			}
			result = map[string]string{"redirect": bridge(rt.byID(f.Target.Tenant), "switch-finish", next)}
			return nil
		})
	default:
		e = &core.Problem{Status: 404, Message: "Unknown workspace operation."}
	}
	reply(w, result, e)
}
func (rt *Runtime) switchPublic(inst *instance, w http.ResponseWriter, r *http.Request, op string) {
	a, e := decode[struct {
		Flow string `json:"flow"`
	}](w, r)
	if e != nil {
		reply(w, nil, e)
		return
	}
	var result any
	if op == "/switch/begin" {
		e = rt.flows.use(a.Flow, "switch", "started", func(f *handoff) error {
			if f.Target.Tenant != inst.tenant.ID {
				return core.Forbidden()
			}
			nonce := core.Secret()
			f.NonceHash = core.HashToken(nonce)
			f.Stage = "bound"
			flowCookie(w, inst, nonce, 180)
			result = map[string]string{"redirect": bridge(rt.byID(f.Source.Tenant), "switch-authorize", a.Flow)}
			return nil
		})
	} else {
		cookie, err := r.Cookie(flowCookieName(inst))
		if err != nil {
			reply(w, nil, core.Forbidden())
			return
		}
		e = rt.flows.use(a.Flow, "switch", "authorized", func(f *handoff) error {
			if f.Target.Tenant != inst.tenant.ID || subtle.ConstantTimeCompare([]byte(f.NonceHash), []byte(core.HashToken(cookie.Value))) != 1 {
				return core.Forbidden()
			}
			source := rt.byID(f.Source.Tenant)
			if source == nil {
				return core.Forbidden()
			}
			sp, ss, e := source.service.BrowserProof(f.SourceSession)
			if e != nil {
				return e
			}
			if e = matchSource(f, source, sp); e != nil {
				return e
			}
			grant, e := rt.rootGrant(source, sp, ss, f.Target)
			if e != nil {
				return e
			}
			tp, e := rt.valid(f.Target)
			if e != nil {
				return e
			}
			token, session, e := inst.service.NewWorkspaceSession(tp, r.UserAgent(), grant)
			if e != nil {
				return e
			}
			f.Stage = "consumed"
			flowCookie(w, inst, "", -1)
			sessionCookie(w, inst, token, session.Expires)
			result = map[string]string{"redirect": inst.tenant.PublicURL + "/#workspaces"}
			return nil
		})
	}
	reply(w, result, e)
}
func (rt *Runtime) listWorkspaces(inst *instance, p core.Principal) (any, error) {
	rows, e := rt.registry.group(actorMember(inst, p))
	if e != nil {
		return nil, e
	}
	out := []workspaceInfo{info(inst, p, true)}
	identity := ""
	for _, m := range rows {
		if m.Tenant == inst.tenant.ID {
			identity = m.Identity
			continue
		}
		other := rt.byID(m.Tenant)
		up, e := rt.valid(m)
		if other == nil || e != nil {
			continue
		}
		out = append(out, info(other, up, false))
	}
	return map[string]any{"current": inst.tenant.ID, "linkedSignIn": p.LinkedSession, "identityId": identity, "workspaces": out, "provisioning": rt.provisionPolicy(inst, p)}, nil
}
