package guild

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/cogniloom/dayguild/internal/sqlite"
)

type insights struct {
	http     *http.Server
	wg       sync.WaitGroup
	queue    chan usage
	dropped  atomic.Int64
	snapshot atomic.Pointer[inventory]
}
type usage struct {
	action, user, guild, project string
	status                       int
	at, ms                       int64
}
type usageEvent struct {
	http.ResponseWriter
	usage
}

func (e *usageEvent) WriteHeader(code int) { e.status = code; e.ResponseWriter.WriteHeader(code) }
func (e *usageEvent) ObserveBaseID(id string) {
	if idPattern.MatchString(id) {
		e.project = id
	}
}
func (e *usageEvent) Unwrap() http.ResponseWriter { return e.ResponseWriter }
func usageAction(path string) string {
	switch path {
	case "/guild/live", "/guild/memory-preview", "/guild/memory-skip", "/guild/push",
		"/guild/native", "/guild/profile", "/guild/login", "/guild/join", "/guild/callback", "/guild/create", "/guild/setup", "/guild/invite", "/guild/remove", "/guild/rename", "/guild/switch", "/guild/chat", "/guild/job", "/guild/thread", "/guild/preferences", "/guild/pair", "/guild/config", "/guild/control", "/guild/link/approve", "/guild/memory-save", "/guild/memory-clear", "/guild/ideas/dayguild", "/guild/ideas/rembero", "/api/auth/logout", "/api/v1/bootstrap", "/mcp", "/mcp/":
		return strings.ReplaceAll(strings.Trim(path, "/"), "/", ".")
	}
	if op, ok := strings.CutPrefix(path, "/api/v1/commands/"); ok {
		switch op {
		case "records.save", "records.get", "records.list", "records.import", "records.archive", "records.batch", "records.schedule",
			"bases.save", "bases.list", "views.save", "views.delete", "views.list", "comments.create",
			"jobs.cancel", "jobs.retry", "jobs.runNow", "requests.execute", "requests.get", "requests.list",
			"agentRuns.approve", "agentRuns.reconcile", "agentRuns.reject", "agentRuns.retry", "automations.list", "automations.save",
			"baselines.create", "baselines.list", "dependencies.delete", "dependencies.list", "dependencies.save", "documents.list",
			"documents.save", "pipelines.list", "pipelines.run", "pipelines.save", "resources.list", "resources.save", "runs.approve",
			"runs.get", "runs.list", "schedule.commit", "schedule.preview", "times.list", "times.save", "workspace.get":
			return op
		}
		return "command"
	}
	return ""
}
func (s *Server) recordUsage(e *usageEvent, start time.Time) {
	e.at = time.Now().Unix()
	e.ms = time.Since(start).Milliseconds()
	select {
	case s.insights.queue <- e.usage:
	default:
		s.insights.dropped.Add(1)
	}
}

func (s *Server) startInsights(path string) error {
	if !filepath.IsAbs(path) {
		return errors.New("insights requires absolute socket path")
	}
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return errors.New("insights path occupied")
		}
		c, err := net.DialTimeout("unix", path, time.Second)
		if err == nil {
			c.Close()
			return errors.New("insights already running")
		}
		if !errors.Is(err, syscall.ECONNREFUSED) {
			return err
		}
		if err = os.Remove(path); err != nil {
			return err
		}
	}
	for _, q := range []string{
		"CREATE TABLE IF NOT EXISTS usage_events(seq INTEGER PRIMARY KEY,at INTEGER,user TEXT,guild TEXT,project TEXT,action TEXT,status INTEGER,ms INTEGER)",
		"CREATE INDEX IF NOT EXISTS usage_time ON usage_events(at)",
		"CREATE INDEX IF NOT EXISTS usage_user ON usage_events(user,seq)",
		"CREATE TABLE IF NOT EXISTS usage_samples(at INTEGER PRIMARY KEY,cpu REAL,memory REAL,disk REAL)",
	} {
		if err := s.exec(q); err != nil {
			return err
		}
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	if err = os.Chmod(path, 0600); err != nil {
		listener.Close()
		return err
	}
	i := &insights{http: &http.Server{Handler: http.HandlerFunc(s.serveInsights), ReadTimeout: 5 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192}, queue: make(chan usage, 2048)}
	s.insights = i
	i.wg.Add(3)
	go func() { defer i.wg.Done(); i.http.Serve(listener) }()
	go func() { defer i.wg.Done(); s.collectInventory() }()
	go func() { defer i.wg.Done(); s.collectUsage(s.ctx) }()
	return nil
}

func (s *Server) collectUsage(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	var sampler resourceSampler
	sample := func() {
		now := time.Now().Unix()
		cpu, memory, disk := sampler.sample(s.c.Data)
		if err := s.exec("INSERT OR REPLACE INTO usage_samples VALUES(?,?,?,?)", now, cpu, memory, disk); err != nil {
			s.insights.dropped.Add(1)
		}
		for _, q := range []string{
			"DELETE FROM usage_samples WHERE at<?",
			"DELETE FROM usage_events WHERE at<? OR seq<=(SELECT max(seq)-100000 FROM usage_events)",
		} {
			if err := s.exec(q, now-86400); err != nil {
				s.insights.dropped.Add(1)
			}
		}
	}
	sample()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sample()
		case u := <-s.insights.queue:
			batch := []usage{u}
			for len(batch) < 128 && len(s.insights.queue) > 0 {
				batch = append(batch, <-s.insights.queue)
			}
			err := s.registry.Transaction(func(c *sqlite.Conn) error {
				for _, e := range batch {
					if err := c.Exec("INSERT INTO usage_events(at,user,guild,project,action,status,ms) VALUES(?,?,?,?,?,?,?)", e.at, e.user, e.guild, e.project, e.action, e.status, e.ms); err != nil {
						return err
					}
				}
				return c.Exec("DELETE FROM usage_events WHERE seq<=(SELECT max(seq)-100000 FROM usage_events)")
			})
			if err != nil {
				s.insights.dropped.Add(int64(len(batch)))
			}
		}
	}
}

type inventory struct {
	guilds map[string][]sqlite.Row
	tasks  []sqlite.Row
}

func (s *Server) collectInventory() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		s.refreshInventory()
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (s *Server) refreshInventory() {
	rows, err := s.rows("SELECT id FROM guilds")
	if err != nil {
		return
	}
	inv := &inventory{tasks: []sqlite.Row{}, guilds: map[string][]sqlite.Row{}}
	for _, r := range rows {
		if s.ctx.Err() != nil {
			return
		}
		gid := r["id"].(string)
		if !idPattern.MatchString(gid) {
			continue
		}
		db, err := sqlite.OpenKeyReadOnly(filepath.Join(s.c.Data, gid+".db"), derive(s.c.Key, "database/"+gid))
		if err != nil {
			continue
		}
		err = db.With(func(c *sqlite.Conn) error {
			projects, err := c.Query(`WITH projects AS (
 SELECT id,json_extract(json,'$.name') name,json_extract(json,'$.statuses') statuses FROM entities
 WHERE kind='base' AND json_extract(json,'$.kind')='project' AND NOT coalesce(json_extract(json,'$.archived'),0)
 ), tasks AS (
 SELECT json_extract(json,'$.baseId') base,json_extract(json,'$.status') status FROM entities
 WHERE kind='record' AND json_extract(json,'$.kind')='task' AND NOT coalesce(json_extract(json,'$.archived'),0)
 )
 SELECT p.id,p.name,count(t.base) tasks,
 sum(CASE WHEN EXISTS (SELECT 1 FROM json_each(p.statuses) st WHERE json_extract(st.value,'$.id')=t.status AND json_extract(st.value,'$.category')='done') THEN 1 ELSE 0 END) completed
 FROM projects p LEFT JOIN tasks t ON t.base=p.id GROUP BY p.id ORDER BY p.id`)
			if err != nil {
				return err
			}
			tasks, err := c.Query(`SELECT r.id,b.id project,json_extract(r.json,'$.updatedAt') updated,
 (SELECT json_extract(value,'$.category') FROM json_each(b.json,'$.statuses') WHERE json_extract(value,'$.id')=json_extract(r.json,'$.status') LIMIT 1) status
 FROM entities r JOIN entities b ON b.kind='base' AND b.id=json_extract(r.json,'$.baseId')
 WHERE r.kind='record' AND json_extract(r.json,'$.kind')='task' AND NOT coalesce(json_extract(r.json,'$.archived'),0)
 AND json_extract(b.json,'$.kind')='project' AND NOT coalesce(json_extract(b.json,'$.archived'),0)
 ORDER BY updated DESC LIMIT 500`)
			if err == nil {
				inv.guilds[gid] = projects
				inv.tasks = append(inv.tasks, tasks...)
				sort.SliceStable(inv.tasks, func(i, j int) bool {
					a, _ := inv.tasks[i]["updated"].(string)
					b, _ := inv.tasks[j]["updated"].(string)
					return a > b
				})
				if len(inv.tasks) > 500 {
					inv.tasks = inv.tasks[:500]
				}
			}
			return err
		})
		db.Close()
	}
	s.insights.snapshot.Store(inv)
}

func (s *Server) serveInsights(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == "GET" && r.URL.Path == "/activity" {
		q := r.URL.Query()
		user := q.Get("user")
		before, err := strconv.ParseInt(q.Get("before"), 10, 64)
		if err != nil || before < 0 || (user != "" && !idPattern.MatchString(user)) {
			w.WriteHeader(400)
			return
		}
		report, err := s.activity(user, before)
		if err != nil {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(report)
		return
	}
	if r.Method != "GET" || r.URL.Path != "/insights" {
		http.NotFound(w, r)
		return
	}
	data, err := s.insightsData()
	if err != nil {
		w.WriteHeader(503)
		return
	}
	for {
		raw, err := json.Marshal(data)
		if err != nil {
			w.WriteHeader(500)
			return
		}
		if len(raw) <= 4<<20 {
			w.Header().Set("Content-Type", "application/json")
			w.Write(raw)
			return
		}
		if len(data["projects"].([]sqlite.Row))+len(data["users"].([]sqlite.Row)) == 0 {
			w.WriteHeader(503)
			return
		}
		for _, key := range []string{"projects", "users"} {
			rows := data[key].([]sqlite.Row)
			data[key] = rows[:len(rows)/2]
		}
		data["scope"] = data["scope"].(string) + " Lists shortened."
	}
}

// Page through the retained window without shifting rows as new events arrive.
func (s *Server) activity(user string, before int64) (map[string]any, error) {
	const limit = 500
	if before == 0 {
		before = 1<<63 - 1
	}
	query := "SELECT seq,at time,user,project,action,status,ms FROM usage_events WHERE seq<? AND at>=?"
	args := []any{before, time.Now().Unix() - 86400}
	if user != "" {
		query += " AND user=?"
		args = append(args, user)
	}
	rows, err := s.rows(query+" ORDER BY seq DESC LIMIT ?", append(args, limit+1)...)
	if err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []sqlite.Row{}
	}
	var next int64
	if len(rows) > limit {
		rows = rows[:limit]
		next = rows[limit-1]["seq"].(int64)
	}
	return map[string]any{"product": "dayguild", "events": rows, "next": next}, nil
}

func (s *Server) insightsData() (map[string]any, error) {
	now := time.Now().Unix()
	since := now - 86400
	inv := s.insights.snapshot.Load()
	if inv == nil {
		return nil, errors.New("inventory warming up")
	}
	out, err := s.activity("", 0)
	if err != nil {
		return nil, err
	}
	out["generated"], out["tasks"] = now, inv.tasks
	scope := "Dayguild • 24h, up to 100,000 actions. Latest 500 tasks. Owned active projects and unarchived tasks, refreshed each minute. Project activity covers attributed commands. " + resourceScope
	if s.insights.dropped.Load() > 0 {
		scope += " Some telemetry was lost."
	}
	samples, err := s.rows("SELECT at time,cpu,memory,disk FROM usage_samples WHERE at>=? ORDER BY at", since)
	if err != nil {
		return nil, err
	}
	if samples == nil {
		samples = []sqlite.Row{}
	}
	out["samples"] = samples
	total, err := s.rows(`SELECT (SELECT count(*) FROM accounts) users,(SELECT count(*) FROM guilds) guilds,
 count(distinct nullif(user,'')) active24h,count(*) events24h,count(*) FILTER(WHERE status>=400) errors24h FROM usage_events WHERE at>=?`, since)
	if err != nil {
		return nil, err
	}
	totals := total[0]
	out["totals"] = totals
	if totals["events24h"].(int64) >= 100000 {
		scope += " Event history capped."
	}
	users, err := s.rows(`SELECT a.id,a.name,a.email,coalesce(u.events,0) events,u.lastSeen
 FROM accounts a LEFT JOIN (SELECT user,count(*) events,max(at) lastSeen FROM usage_events WHERE at>=? GROUP BY user) u ON a.id=u.user
 ORDER BY u.lastSeen DESC,a.id LIMIT 2000`, since)
	if err != nil {
		return nil, err
	}
	if users == nil {
		users = []sqlite.Row{}
	}
	if int64(len(users)) < totals["users"].(int64) {
		scope += " Latest 2,000 users."
	}
	out["users"] = users
	byID := map[any]sqlite.Row{}
	for _, u := range users {
		byID[u["id"]] = u
		u["projects"] = 0
		u["tasks"] = int64(0)
	}
	activity, err := s.rows("SELECT guild,project,count(*) events,max(at) lastSeen FROM usage_events WHERE at>=? AND project<>'' GROUP BY guild,project", since)
	if err != nil {
		return nil, err
	}
	stats := map[[2]any]sqlite.Row{}
	for _, a := range activity {
		stats[[2]any{a["guild"], a["project"]}] = a
	}
	guilds, err := s.rows("SELECT id,name,owner FROM guilds ORDER BY id")
	if err != nil {
		return nil, err
	}
	projects := []sqlite.Row{}
	var count, tasks, completed int64
	missing := false
	for _, g := range guilds {
		gid := g["id"].(string)
		rows, ok := inv.guilds[gid]
		if !ok {
			missing = true
			continue
		}
		for _, p := range rows {
			count++
			n := p["tasks"].(int64)
			tasks += n
			completed += p["completed"].(int64)
			if u := byID[g["owner"]]; u != nil {
				u["projects"] = u["projects"].(int) + 1
				u["tasks"] = u["tasks"].(int64) + n
			}
			if len(projects) >= 3000 {
				continue
			}
			item := sqlite.Row{"id": p["id"], "name": p["name"], "tasks": n, "completed": p["completed"], "owner": g["owner"], "guild": g["name"], "events": 0}
			if a := stats[[2]any{gid, p["id"]}]; a != nil {
				item["events"] = a["events"]
				item["lastSeen"] = a["lastSeen"]
			}
			projects = append(projects, item)
		}
	}
	if missing {
		scope += " Partial inventory, some guilds pending or unavailable."
	}
	if count > 3000 {
		scope += " First 3,000 projects."
	}
	totals["projects"], totals["tasks"], totals["completed"] = count, tasks, completed
	out["projects"] = projects
	out["scope"] = scope
	return out, nil
}
