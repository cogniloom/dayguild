package guild

import (
	"log"
	"time"

	"github.com/cogniloom/dayguild/internal/core"
)

// The registry stores a wake time and scan offset, never a record or member.
// Register before arming in the separate tenant database. A crash or
// rejected edit can then cause a harmless extra scan but never a lost rule.
func (s *Server) inactivityRule(i *instance, p core.Principal, x core.InactivityInput) (map[string]any, error) {
	if !p.IsAdmin() || p.SessionID == "" || p.TokenID != "" || p.TokenScope != "" {
		return nil, core.Forbidden()
	}
	i.inactivity.Lock()
	defer i.inactivity.Unlock()
	if x.Action == "arm" {
		if err := s.exec("INSERT INTO inactivity_watch(guild,due) VALUES(?,0) ON CONFLICT(guild) DO UPDATE SET due=0", i.svc.TenantID); err != nil {
			return nil, err
		}
	}
	return i.svc.GuildInactivity(p, x)
}

func (s *Server) watchInactivity() {
	defer s.timerWG.Done()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		if err := s.checkInactivity(time.Now().UTC()); err != nil {
			log.Print("Dayguild inactivity checks deferred. Retrying on the next timer pass.")
		}
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Due timers must continue to work after a restart or tenant cache
// eviction. Bound each scan and let busy instances retry on the next tick.
func (s *Server) checkInactivity(now time.Time) error {
	rows, err := s.rows("SELECT guild,skipped FROM inactivity_watch WHERE due<=? ORDER BY due,guild LIMIT 16", now.Unix())
	if err != nil {
		return err
	}
	for _, row := range rows {
		if s.ctx.Err() != nil {
			break
		}
		id := row["guild"].(string)
		i, release, e := s.acquire(id)
		if e == nil {
			e = s.tickInactivity(i, now, row["skipped"].(int64))
			release()
		}
		if e != nil {
			err = e
			// A failing tenant must not monopolize the front of the queue.
			_ = s.exec("UPDATE inactivity_watch SET due=? WHERE guild=? AND due<=?", now.Unix()+5, id, now.Unix())
		}
	}
	return err
}

func (s *Server) tickInactivity(i *instance, now time.Time, skipped int64) error {
	i.inactivity.Lock()
	defer i.inactivity.Unlock()
	next, offset, err := i.svc.ExpireInactivity(now, skipped)
	if next.IsZero() {
		if err != nil {
			return err
		}
		return s.exec("DELETE FROM inactivity_watch WHERE guild=?", i.svc.TenantID)
	}
	if e := s.exec("UPDATE inactivity_watch SET due=?,skipped=? WHERE guild=?", max(next.Unix(), now.Unix()+5), offset, i.svc.TenantID); e != nil {
		return e
	}
	return err
}
