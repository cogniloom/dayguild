package sqlite

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestParametersRollbackAndBackup(t *testing.T) {
	db, e := Open(filepath.Join(t.TempDir(), "test.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	payload := "O'Reilly 日本語\x00; DROP TABLE items;--"
	e = db.With(func(c *Conn) error {
		if e := c.Exec("CREATE TABLE items(id INTEGER PRIMARY KEY, value TEXT, other TEXT)"); e != nil {
			return e
		}
		return c.Exec("INSERT INTO items VALUES(?,?,?)", 1, payload, nil)
	})
	if e != nil {
		t.Fatal(e)
	}
	e = db.Transaction(func(c *Conn) error {
		if e := c.Exec("INSERT INTO items VALUES(?,?,?)", 2, "rolled back", nil); e != nil {
			return e
		}
		return errors.New("abort")
	})
	if e == nil {
		t.Fatal("rollback failed")
	}
	e = db.With(func(c *Conn) error {
		rows, e := c.Query("SELECT * FROM items")
		if e != nil {
			return e
		}
		if len(rows) != 1 || rows[0]["value"] != payload || rows[0]["other"] != nil {
			t.Fatal(rows)
		}
		if e = c.Exec("SELECT ?", 1, 2); e == nil {
			t.Fatal("parameter mismatch accepted")
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(t.TempDir(), "backup.db")
	if e = db.Backup(p); e != nil {
		t.Fatal(e)
	}
	other, e := Open(p)
	if e != nil {
		t.Fatal(e)
	}
	defer other.Close()
	e = other.With(func(c *Conn) error {
		r, e := c.Query("SELECT value FROM items")
		if len(r) != 1 || r[0]["value"] != payload {
			t.Fatal(r)
		}
		return e
	})
	if e != nil {
		t.Fatal(e)
	}
}

func TestRejectAmbiguousSQLBeforeExecution(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "guard.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	err = db.With(func(c *Conn) error {
		if e := c.Exec("CREATE TABLE items(value TEXT)"); e != nil {
			return e
		}
		for _, q := range []string{"", "-- just a comment", "INSERT INTO items VALUES('bad'); INSERT INTO items VALUES('bad2')", "INSERT INTO items VALUES('bad'); garbage", "INSERT INTO items VALUES('bad')\x00"} {
			if e := c.Exec(q); e == nil {
				t.Errorf("accepted ambiguous SQL %q", q)
			}
		}
		if e := c.Exec("INSERT INTO items VALUES(?); -- harmless trailing comment", "valid"); e != nil {
			return e
		}
		rows, e := c.Query("SELECT value FROM items")
		if e == nil && (len(rows) != 1 || rows[0]["value"] != "valid") {
			t.Fatal("partially executed rejected SQL", rows)
		}
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	if other, e := Open("invalid\x00suffix"); e == nil {
		other.Close()
		t.Fatal("NUL path accepted")
	}
	if e := db.Backup("invalid\x00suffix"); e == nil {
		t.Fatal("NUL backup path accepted")
	}
}

func TestTransactionPanicRollsBack(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "panic.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.With(func(c *Conn) error { return c.Exec("CREATE TABLE items(value INTEGER)") }); err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("expected test panic")
			}
		}()
		_ = db.Transaction(func(c *Conn) error {
			if e := c.Exec("INSERT INTO items VALUES(1)"); e != nil {
				t.Fatal(e)
			}
			panic("test rollback")
		})
	}()
	if err = db.With(func(c *Conn) error {
		rows, e := c.Query("SELECT value FROM items")
		if len(rows) != 0 {
			t.Error("panic committed data")
		}
		return e
	}); err != nil {
		t.Fatal(err)
	}
}
