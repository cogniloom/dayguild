package guild

import (
	"bytes"
	"crypto/subtle"
	_ "embed"
	"html/template"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/sqlite"
)

var ideaProducts = map[string]string{"dayguild": "Dayguild", "rembero": "Rembero"}

//go:embed ideas.html
var ideaHTML string
var ideaPage = template.Must(template.New("ideas").Parse(ideaHTML))

type ideaView struct {
	Product, Name, Path, CSRF, Filter, Query, Previous, Next, Back, Message, Title, Detail string
	Items                                                                                  []sqlite.Row
}

const ideaPageSize = 20

func ideaText(value string, min, max int) bool {
	n := utf8.RuneCountInString(value)
	return utf8.ValidString(value) && n >= min && n <= max && !strings.ContainsFunc(value, func(r rune) bool {
		return unicode.IsControl(r) && r != '\n' || unicode.Is(unicode.Bidi_Control, r)
	})
}

// This is an opt-in, cross-Guild forum. Only explicitly published text and
// aggregate counts are returned. The browser never supplies an account ID.
func (s *Server) ideas(w http.ResponseWriter, r *http.Request, product string) {
	if ideaProducts[product] == "" {
		http.NotFound(w, r)
		return
	}
	if r.Method != "GET" && r.Method != "POST" {
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(405)
		return
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; img-src 'self'; font-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'")
	w.Header().Set("Referrer-Policy", "strict-origin")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	v := ideaView{Product: product, Name: ideaProducts[product], Path: "/guild/ideas/" + product}
	_, p, b, release, err := s.browser(r)
	if err != nil {
		if r.Method == "GET" && core.StatusOf(err) == 401 {
			renderIdeas(w, 200, v)
			return
		}
		fail(w, err)
		return
	}
	defer release()
	if p.Role == "reviewer" {
		fail(w, core.Forbidden())
		return
	}
	if !s.limit("ideas/"+p.ID, 60) {
		fail(w, busy())
		return
	}
	v.CSRF = b.CSRF
	if event, ok := w.(*usageEvent); ok {
		event.user = p.ID
	}
	if r.Method == "POST" {
		kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if kind != "application/x-www-form-urlencoded" || r.Header.Get("Origin") != s.c.Origin || r.URL.RawQuery != "" {
			fail(w, core.Forbidden())
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		if r.ParseForm() != nil || subtle.ConstantTimeCompare([]byte(b.CSRF), []byte(r.PostForm.Get("csrf"))) != 1 {
			fail(w, core.Forbidden())
			return
		}
		if !s.limit("idea-changes/"+p.ID, 30) {
			fail(w, busy())
			return
		}
		if event, ok := w.(*usageEvent); ok {
			switch action := r.PostForm.Get("action"); action {
			case "create", "vote", "unvote", "withdraw":
				event.action += "." + action
			}
		}
		err = s.changeIdea(&v, p.ID, r.PostForm)
		if err == nil {
			target := v.Path
			if r.PostForm.Get("action") == "create" {
				target += "?filter=new"
			}
			if back := r.PostForm.Get("back"); back != "" && len(back) < 1100 && r.PostForm.Get("action") != "create" {
				// Reconstruct from known fields. Never use a caller-provided redirect.
				if q, e := url.ParseQuery(back); e == nil {
					target += ideaQuery(q).EncodePath()
				}
			}
			http.Redirect(w, r, target, 303)
			return
		}
		if core.StatusOf(err) != 400 {
			fail(w, err)
			return
		}
		v.Message = err.Error()
	}
	q := ideaQuery(r.URL.Query())
	if err = s.readIdeas(&v, p.ID, q); err != nil {
		fail(w, err)
		return
	}
	status := 200
	if v.Message != "" {
		status = 400
	}
	renderIdeas(w, status, v)
}

func renderIdeas(w http.ResponseWriter, status int, v ideaView) {
	var out bytes.Buffer
	if err := ideaPage.Execute(&out, v); err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = out.WriteTo(w)
}

type ideaParams struct {
	filter, query string
	page          int
}

func ideaQuery(q url.Values) ideaParams {
	x := ideaParams{filter: q.Get("filter"), query: strings.TrimSpace(q.Get("q"))}
	switch x.filter {
	case "mine", "voted", "new":
	default:
		x.filter = "top"
	}
	if !ideaText(x.query, 0, 90) {
		x.query = ""
	}
	if page, e := strconv.Atoi(q.Get("page")); e == nil && page > 0 && page < 100000 {
		x.page = page
	}
	return x
}
func (q ideaParams) EncodePath() string {
	u := url.Values{"filter": {q.filter}}
	if q.query != "" {
		u.Set("q", q.query)
	}
	if q.page > 0 {
		u.Set("page", strconv.Itoa(q.page))
	}
	return "?" + u.Encode()
}
func (s *Server) readIdeas(v *ideaView, uid string, q ideaParams) error {
	v.Filter, v.Query, v.Back = q.filter, q.query, strings.TrimPrefix(q.EncodePath(), "?")
	query := `SELECT i.id, i.title, i.detail, date(i.created,'unixepoch') as posted, i.author=? AS own,
 (SELECT count(*) FROM idea_votes x WHERE x.idea=i.id) AS votes,
 EXISTS(SELECT 1 FROM idea_votes y WHERE y.idea=i.id AND y.voter=?) AS voted
 FROM ideas i WHERE i.product=?`
	args := []any{uid, uid, v.Product}
	if q.query != "" {
		query += " AND instr(lower(i.title || ' ' || i.detail),lower(?))>0"
		args = append(args, q.query)
	}
	if q.filter == "mine" {
		query += " AND i.author=?"
		args = append(args, uid)
	}
	if q.filter == "voted" {
		query += " AND voted=1"
	}
	if q.filter == "top" {
		query += " ORDER BY votes DESC, i.created DESC, i.rowid DESC"
	} else {
		query += " ORDER BY i.created DESC, i.rowid DESC"
	}
	items, err := s.rows(query+" LIMIT ? OFFSET ?", append(args, ideaPageSize+1, q.page*ideaPageSize)...)
	if err != nil {
		return err
	}
	if len(items) > ideaPageSize {
		items = items[:ideaPageSize]
		next := q
		next.page++
		v.Next = v.Path + next.EncodePath()
	}
	if q.page > 0 {
		q.page--
		v.Previous = v.Path + q.EncodePath()
	}
	v.Items = items
	return nil
}

func (s *Server) changeIdea(v *ideaView, uid string, form url.Values) error {
	action := form.Get("action")
	if action == "create" {
		v.Title = strings.Join(strings.Fields(form.Get("title")), " ")
		v.Detail = strings.TrimSpace(strings.ReplaceAll(form.Get("detail"), "\r\n", "\n"))
		if form.Get("share") != "yes" || !ideaText(v.Title, 5, 100) || !ideaText(v.Detail, 15, 1200) {
			return core.Bad("Use 5–100 characters for the title and 15–1,200 for the description. Confirm you want to share it.")
		}
		if !s.exempt[uid] && !s.limit("new-ideas/"+uid, 4) {
			return busy()
		}
		return s.registry.Transaction(func(c *sqlite.Conn) error {
			rows, e := c.Query("SELECT id FROM ideas WHERE product=? AND title=? COLLATE NOCASE", v.Product, v.Title)
			if e != nil {
				return e
			}
			if len(rows) > 0 {
				return core.Bad("There’s already a suggestion with that title. Search for it below and add your vote.")
			}
			now := time.Now().Unix()
			n, e := c.Query("SELECT count(*) AS n FROM ideas WHERE author=? AND created>?", uid, now-86400)
			if e != nil {
				return e
			}
			if !s.exempt[uid] && n[0]["n"].(int64) >= 10 {
				return &core.Problem{Status: 429, Message: "You’ve reached the daily suggestion limit. Try again tomorrow."}
			}
			id := core.ID()
			if e = c.Exec("INSERT INTO ideas(id,product,author,title,detail,created) VALUES(?,?,?,?,?,?)", id, v.Product, uid, v.Title, v.Detail, now); e != nil {
				return e
			}
			return c.Exec("INSERT INTO idea_votes(idea,voter) VALUES(?,?)", id, uid)
		})
	}
	id := form.Get("id")
	if !idPattern.MatchString(id) {
		return core.Bad("Select a suggestion on this board.")
	}
	return s.registry.Transaction(func(c *sqlite.Conn) error {
		rows, e := c.Query("SELECT author FROM ideas WHERE id=? AND product=?", id, v.Product)
		if e != nil {
			return e
		}
		if len(rows) != 1 {
			return core.Missing()
		}
		switch action {
		case "vote":
			return c.Exec("INSERT INTO idea_votes(idea,voter) VALUES(?,?) ON CONFLICT(idea,voter) DO NOTHING", id, uid)
		case "unvote":
			return c.Exec("DELETE FROM idea_votes WHERE idea=? AND voter=?", id, uid)
		case "withdraw":
			if rows[0]["author"] != uid {
				return core.Forbidden()
			}
			return c.Exec("DELETE FROM ideas WHERE id=? AND author=?", id, uid)
		}
		return core.Bad("Select a valid action.")
	})
}
