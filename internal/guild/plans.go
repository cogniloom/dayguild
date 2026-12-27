package guild

import (
	"errors"
	"github.com/cogniloom/dayguild/internal/sqlite"
)

// Plan exemptions are operator-managed registry entries. Load them before
// serving requests. They never confer membership, a role or a token scope.
func (s *Server) loadPlans() error {
	if err := s.exec("CREATE TABLE IF NOT EXISTS plan_exemptions (account TEXT PRIMARY KEY NOT NULL REFERENCES accounts(id))"); err != nil {
		return err
	}
	rows, err := s.rows("SELECT account FROM plan_exemptions")
	if err != nil {
		return err
	}
	s.exempt = make(map[string]bool, len(rows))
	for _, r := range rows {
		s.exempt[r["account"].(string)] = true
	}
	if len(rows) == 0 {
		return nil
	}
	// The original registry enforced one Guild per account with a UNIQUE
	// constraint. Keep the oldest row as the default after a new sign-in.
	idx, err := s.rows("SELECT name FROM pragma_index_list('guilds') WHERE origin='u'")
	if err != nil || len(idx) == 0 {
		return err
	}
	if err = s.exec("PRAGMA foreign_keys=OFF"); err != nil {
		return err
	}
	err = s.registry.Transaction(func(c *sqlite.Conn) error {
		for _, q := range []string{
			"CREATE TABLE guilds_next (id TEXT PRIMARY KEY, owner TEXT NOT NULL REFERENCES accounts(id), name TEXT NOT NULL)",
			"INSERT INTO guilds_next(rowid,id,owner,name) SELECT rowid,id,owner,name FROM guilds",
			"DROP TABLE guilds",
			"ALTER TABLE guilds_next RENAME TO guilds",
			"CREATE INDEX guilds_by_owner ON guilds(owner)",
		} {
			if e := c.Exec(q); e != nil {
				return e
			}
		}
		bad, e := c.Query("PRAGMA foreign_key_check")
		if e != nil {
			return e
		}
		if len(bad) != 0 {
			return errors.New("guild registry reference check failed")
		}
		return nil
	})
	if e := s.exec("PRAGMA foreign_keys=ON"); e != nil {
		return e
	}
	return err
}
