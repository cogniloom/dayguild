package githubapp

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"net/url"
	"strings"
)

func (s *Service) Webhook(delivery, event, signature string, payload []byte) (bool, error) {
	if len(payload) > 10<<20 {
		return false, &core.Problem{Status: 413, Message: "Webhook exceeds 10 MB."}
	}
	if !ident.MatchString(delivery) || len(event) > 100 || !ident.MatchString(event) {
		return false, core.Bad("Invalid webhook headers.")
	}
	app, e := s.store.App()
	if e != nil {
		return false, e
	}
	supplied, e := hex.DecodeString(strings.TrimPrefix(signature, "sha256="))
	if e != nil || !strings.HasPrefix(signature, "sha256=") || len(supplied) != 32 {
		return false, core.Forbidden()
	}
	mac := hmac.New(sha256.New, []byte(app.WebhookSecret))
	_, _ = mac.Write(payload)
	if !hmac.Equal(supplied, mac.Sum(nil)) {
		return false, core.Forbidden()
	}
	if !json.Valid(payload) {
		return false, core.Bad("Invalid webhook JSON.")
	}
	v := obj(payload)
	instID := num(m(v["installation"])["id"])
	repoID := num(m(v["repository"])["id"])
	action := str(v["action"])
	duplicate := false
	digest := core.HashToken(event + "\n" + string(payload))
	e = s.store.db.Transaction(func(c *sqlite.Conn) error {
		existing, e := c.Query(`SELECT digest FROM gh_deliveries WHERE tenant=? AND id=?`, s.store.tenant, delivery)
		if e != nil {
			return e
		}
		if len(existing) > 0 {
			if existing[0]["digest"] != digest {
				return core.Bad("Delivery ID reused with different content.")
			}
			duplicate = true
			return nil
		}
		if e = c.Exec(`INSERT INTO gh_deliveries VALUES(?,?,?,?,?)`, s.store.tenant, delivery, digest, event, s.timestamp()); e != nil {
			return e
		}
		if event == "ping" {
			return nil
		}
		inst, e := load[Installation](s.store, c, "installation", fmt.Sprint(instID))
		if core.StatusOf(e) == 404 {
			return nil
		}
		if e != nil {
			return e
		}
		if event == "installation" {
			if num(m(v["installation"])["app_id"]) != app.ID {
				return core.Forbidden()
			}
			if action == "deleted" || action == "suspend" {
				inst.Active = false
				if e = s.store.put(c, "installation", fmt.Sprint(inst.ID), inst); e != nil {
					return e
				}
				repos, e := list[Repository](s.store, c, "repo")
				if e != nil {
					return e
				}
				for _, r := range repos {
					if r.InstallationID != instID {
						continue
					}
					r.Active = false
					if e = s.store.put(c, "repo", fmt.Sprint(r.ID), r); e != nil {
						return e
					}
					if e = s.store.deleteRepoData(c, r.ID); e != nil {
						return e
					}
				}
			}
			if inst.Active {
				inst.CheckedAt = 0
				inst.AccessVersion++
				if e = s.store.put(c, "installation", fmt.Sprint(inst.ID), inst); e != nil {
					return e
				}
			}
			// Unsuspension requires a fresh verification; it never restores data exposure.
			return s.store.event(c, Event{ID: delivery, Type: event, Action: action, Actor: str(m(v["sender"])["login"]), Title: "Installation " + action, At: s.timestamp()})
		}
		if event == "installation_repositories" {
			for _, value := range arr(v["repositories_removed"]) {
				id := num(m(value)["id"])
				r, e := s.store.repo(c, id)
				if core.StatusOf(e) == 404 {
					continue
				}
				if e != nil {
					return e
				}
				if r.InstallationID != instID {
					continue
				}
				r.Active = false
				if e = s.store.put(c, "repo", fmt.Sprint(id), r); e != nil {
					return e
				}
				if e = s.store.deleteRepoData(c, id); e != nil {
					return e
				}
			}
			// New repositories are not implicitly shared. A local administrator verifies
			// and selects them through the user-installation intersection.
			return nil
		}
		if !inst.Active {
			return nil
		}
		r, e := s.store.repo(c, repoID)
		if core.StatusOf(e) == 404 {
			return nil
		}
		if e != nil {
			return e
		}
		if r.InstallationID != instID || !r.Active {
			return nil
		}
		if event == "repository" && (action == "deleted" || action == "transferred") {
			r.Active = false
			if e = s.store.put(c, "repo", fmt.Sprint(r.ID), r); e != nil {
				return e
			}
			return s.store.deleteRepoData(c, r.ID)
		}
		if event == "repository" {
			// Signed events can arrive out of order. Their metadata may never grant
			// access or roll back privacy/archival attributes used by ABAC. Invalidate
			// the lease and obtain current metadata under a repository-scoped token.
			r.CheckedAt = 0
			r.AccessVersion++
			if e = s.store.put(c, "repo", fmt.Sprint(r.ID), r); e != nil {
				return e
			}
		}
		ev := Event{ID: delivery, RepoID: repoID, Type: event, Action: action, Actor: str(m(v["sender"])["login"]), Title: strings.ReplaceAll(event, "_", " ") + " " + action, At: s.timestamp()}
		root := repoPath(r)
		queue := func(kind, path string, page int) error {
			return s.store.queue(c, Task{RepoID: repoID, Kind: kind, Path: path, Page: page, Due: s.now().Unix()})
		}
		switch event {
		case "issues", "issue_comment":
			n := num(m(v["issue"])["number"])
			if n <= 0 {
				return nil
			}
			ev.Title = fmt.Sprintf("#%d · %s", n, ev.Title)
			if m(v["issue"])["pull_request"] != nil {
				ev.ReadAction = "pulls.read"
				e = queue("pulls", fmt.Sprintf("%s/pulls/%d", root, n), 0)
			} else {
				if event == "issues" && (action == "deleted" || action == "transferred") {
					e = c.Exec(`DELETE FROM gh_objects WHERE tenant=? AND repo=? AND kind='issues' AND number=?`, s.store.tenant, repoID, n)
				} else {
					e = queue("issues", fmt.Sprintf("%s/issues/%d", root, n), 0)
				}
			}
		case "pull_request", "pull_request_review", "pull_request_review_comment":
			n := num(m(v["pull_request"])["number"])
			if n == 0 {
				n = num(v["number"])
			}
			if n <= 0 {
				return nil
			}
			ev.Title = fmt.Sprintf("#%d · %s", n, ev.Title)
			e = queue("pulls", fmt.Sprintf("%s/pulls/%d", root, n), 0)
		case "workflow_run":
			id := num(m(v["workflow_run"])["id"])
			if id <= 0 {
				return nil
			}
			e = queue("runs", fmt.Sprintf("%s/actions/runs/%d", root, id), 0)
		case "workflow_job":
			id := num(m(v["workflow_job"])["id"])
			if id <= 0 {
				return nil
			}
			e = queue("jobs", fmt.Sprintf("%s/actions/jobs/%d", root, id), 0)
		case "check_run", "check_suite":
			sha := str(m(v[event])["head_sha"])
			if len(sha) != 40 && len(sha) != 64 || !isHex(sha) {
				return nil
			}
			e = queue("checks", root+"/commits/"+sha+"/check-runs", 1)
		case "status":
			sha := str(v["sha"])
			if len(sha) != 40 && len(sha) != 64 || !isHex(sha) {
				return nil
			}
			e = queue("statuses", root+"/commits/"+sha+"/statuses", 1)
		case "push", "create", "delete":
			if event == "delete" && str(v["ref_type"]) == "branch" {
				if e = c.Exec(`DELETE FROM gh_objects WHERE tenant=? AND repo=? AND kind='branches' AND id=?`, s.store.tenant, repoID, str(v["ref"])); e != nil {
					return e
				}
			}
			commitPath := root + "/commits"
			if event == "push" {
				sha := str(v["after"])
				if (len(sha) == 40 || len(sha) == 64) && isHex(sha) && strings.Trim(sha, "0") != "" {
					commitPath += "?sha=" + url.QueryEscape(sha)
				}
			}
			if event == "create" && str(v["ref_type"]) == "branch" {
				ref := str(v["ref"])
				if len(ref) > 0 && len(ref) <= 255 {
					commitPath += "?sha=" + url.QueryEscape(ref)
				}
			}
			e = queue("commits", commitPath, 1)
			if e == nil {
				e = queue("branches", root+"/branches", 1)
			}
		case "release":
			if action == "deleted" {
				if e = c.Exec(`DELETE FROM gh_objects WHERE tenant=? AND repo=? AND kind='releases' AND id=?`, s.store.tenant, repoID, fmt.Sprint(num(m(v["release"])["id"]))); e != nil {
					return e
				}
			}
			e = queue("releases", root+"/releases", 1)
		case "deployment", "deployment_status":
			e = queue("deployments", root+"/deployments", 1)
			id := num(m(v["deployment"])["id"])
			if e == nil && id > 0 {
				e = queue("deployment-statuses", fmt.Sprintf("%s/deployments/%d/statuses", root, id), 1)
			}
		case "dependabot_alert", "code_scanning_alert":
			if !app.Security {
				return nil
			}
			kind := "dependabot"
			if event == "code_scanning_alert" {
				kind = "code-scanning"
			}
			n := num(m(v["alert"])["number"])
			if n <= 0 {
				return nil
			}
			e = queue(kind, fmt.Sprintf("%s/%s/alerts/%d", root, kind, n), 0)
		case "repository":
			// Authoritative verification requeues using the current canonical name.
		default:
			return nil
		}
		if e != nil {
			return e
		}
		return s.store.event(c, ev)
	})
	if e == nil && !duplicate {
		if event == "installation" || event == "installation_repositories" || event == "repository" {
			s.client.invalidate()
		} else {
			s.client.invalidateData()
		}
		if event == "repository" || event == "installation" {
			select {
			case s.verifyWake <- struct{}{}:
			default:
			}
		}
		s.notify()
	}
	return duplicate, e
}
