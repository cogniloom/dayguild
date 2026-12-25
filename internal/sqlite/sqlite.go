// Package sqlite is a small, parameterized binding to the system SQLite library.
// It intentionally exposes no string interpolation API for user values.
package sqlite

/*
#cgo LDFLAGS: -lsqlite3
#include <stdlib.h>
#include <sqlite3.h>
static int bind_text(sqlite3_stmt *s, int i, const char *v, int n) {
  return sqlite3_bind_text(s, i, v, n, SQLITE_TRANSIENT);
}
*/
import "C"

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unsafe"
)

type DB struct {
	mu        sync.Mutex
	ptr       *C.sqlite3
	protected bool
}
type Conn struct{ ptr *C.sqlite3 }
type Row map[string]any

func Open(path string) (*DB, error) {
	return OpenKey(path, nil)
}

// OpenKey refuses a non-SQLCipher library before the first database page
// is accessed. Only legacy callers may open an unkeyed database.
func OpenKey(path string, key []byte) (*DB, error) {
	return openKey(path, key, false)
}

// OpenKeyReadOnly opens an existing encrypted database without migrating it.
func OpenKeyReadOnly(path string, key []byte) (*DB, error) {
	if key == nil {
		return nil, errors.New("missing database key")
	}
	return openKey(path, key, true)
}
func openKey(path string, key []byte, readOnly bool) (*DB, error) {
	if key != nil && len(key) != 32 {
		return nil, errors.New("expected a 256-bit database key")
	}
	if strings.ContainsRune(path, 0) {
		return nil, errors.New("SQLite path contains NUL")
	}
	p := C.CString(path)
	defer C.free(unsafe.Pointer(p))
	d := &DB{}
	flags := C.int(C.SQLITE_OPEN_READWRITE | C.SQLITE_OPEN_CREATE)
	if readOnly {
		flags = C.SQLITE_OPEN_READONLY
	}
	if C.sqlite3_open_v2(p, &d.ptr, flags|C.SQLITE_OPEN_FULLMUTEX, nil) != C.SQLITE_OK {
		err := fmt.Errorf("open SQLite: %s", C.GoString(C.sqlite3_errmsg(d.ptr)))
		C.sqlite3_close_v2(d.ptr)
		return nil, err
	}
	C.sqlite3_busy_timeout(d.ptr, 5000)
	err := d.With(func(c *Conn) error {
		if key != nil {
			if e := c.Exec("PRAGMA key = \"x'" + hex.EncodeToString(key) + "'\""); e != nil {
				return errors.New("database key unavailable")
			}
			if versions, e := c.Query("PRAGMA cipher_version"); e != nil || len(versions) != 1 {
				return errors.New("encrypted storage requires SQLCipher")
			}
			if _, e := c.Query("SELECT count(*) FROM sqlite_master"); e != nil {
				return errors.New("could not open encrypted database")
			}
			d.protected = true
		}
		if readOnly {
			return c.Exec("PRAGMA trusted_schema=OFF")
		}
		for _, q := range []string{"PRAGMA journal_mode=WAL", "PRAGMA synchronous=FULL", "PRAGMA foreign_keys=ON", "PRAGMA trusted_schema=OFF"} {
			if _, e := c.Query(q); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}
func (d *DB) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ptr == nil {
		return nil
	}
	if C.sqlite3_close_v2(d.ptr) != C.SQLITE_OK {
		return errors.New("close SQLite failed")
	}
	d.ptr = nil
	return nil
}
func (d *DB) With(fn func(*Conn) error) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ptr == nil {
		return errors.New("database closed")
	}
	return fn(&Conn{d.ptr})
}
func (d *DB) Transaction(fn func(*Conn) error) error {
	return d.With(func(c *Conn) error {
		if e := c.Exec("BEGIN IMMEDIATE"); e != nil {
			return e
		}
		committed := false
		defer func() {
			if !committed {
				_ = c.Exec("ROLLBACK")
			}
		}()
		if e := fn(c); e != nil {
			return e
		}
		if e := c.Exec("COMMIT"); e != nil {
			return e
		}
		committed = true
		return nil
	})
}
func (c *Conn) prepare(q string, args []any) (*C.sqlite3_stmt, error) {
	if strings.ContainsRune(q, 0) {
		return nil, errors.New("SQL contains NUL")
	}
	qs := C.CString(q)
	defer C.free(unsafe.Pointer(qs))
	var s *C.sqlite3_stmt
	var tail *C.char
	if C.sqlite3_prepare_v2(c.ptr, qs, -1, &s, &tail) != C.SQLITE_OK {
		return nil, fmt.Errorf("prepare: %s", C.GoString(C.sqlite3_errmsg(c.ptr)))
	}
	if s == nil {
		return nil, errors.New("SQL must contain one statement")
	}
	// SQLite otherwise silently executes only the first statement. Parse the
	// remainder before executing anything; trailing whitespace/comments are fine.
	if tail != nil && C.GoString(tail) != "" {
		var extra *C.sqlite3_stmt
		rc := C.sqlite3_prepare_v2(c.ptr, tail, -1, &extra, nil)
		if extra != nil {
			C.sqlite3_finalize(extra)
		}
		if rc != C.SQLITE_OK || extra != nil {
			C.sqlite3_finalize(s)
			return nil, errors.New("SQL must contain exactly one statement")
		}
	}
	if int(C.sqlite3_bind_parameter_count(s)) != len(args) {
		C.sqlite3_finalize(s)
		return nil, errors.New("SQL parameter count mismatch")
	}
	for i, v := range args {
		var rc C.int
		switch x := v.(type) {
		case nil:
			rc = C.sqlite3_bind_null(s, C.int(i+1))
		case string:
			p := C.CString(x)
			rc = C.bind_text(s, C.int(i+1), p, C.int(len(x)))
			C.free(unsafe.Pointer(p))
		case []byte:
			p := C.CString(string(x))
			rc = C.bind_text(s, C.int(i+1), p, C.int(len(x)))
			C.free(unsafe.Pointer(p))
		case int:
			rc = C.sqlite3_bind_int64(s, C.int(i+1), C.sqlite3_int64(x))
		case int64:
			rc = C.sqlite3_bind_int64(s, C.int(i+1), C.sqlite3_int64(x))
		case float64:
			rc = C.sqlite3_bind_double(s, C.int(i+1), C.double(x))
		case bool:
			var n int
			if x {
				n = 1
			}
			rc = C.sqlite3_bind_int(s, C.int(i+1), C.int(n))
		default:
			C.sqlite3_finalize(s)
			return nil, fmt.Errorf("unsupported SQL argument %T", v)
		}
		if rc != C.SQLITE_OK {
			C.sqlite3_finalize(s)
			return nil, errors.New("SQLite bind failed")
		}
	}
	return s, nil
}
func (c *Conn) Exec(q string, args ...any) error {
	s, e := c.prepare(q, args)
	if e != nil {
		return e
	}
	defer C.sqlite3_finalize(s)
	rc := C.sqlite3_step(s)
	if rc != C.SQLITE_DONE && rc != C.SQLITE_ROW {
		return fmt.Errorf("execute: %s", C.GoString(C.sqlite3_errmsg(c.ptr)))
	}
	return nil
}
func (c *Conn) Query(q string, args ...any) ([]Row, error) {
	s, e := c.prepare(q, args)
	if e != nil {
		return nil, e
	}
	defer C.sqlite3_finalize(s)
	rows := []Row{}
	for {
		rc := C.sqlite3_step(s)
		if rc == C.SQLITE_DONE {
			break
		}
		if rc != C.SQLITE_ROW {
			return nil, fmt.Errorf("query: %s", C.GoString(C.sqlite3_errmsg(c.ptr)))
		}
		r := Row{}
		for i := C.int(0); i < C.sqlite3_column_count(s); i++ {
			k := C.GoString(C.sqlite3_column_name(s, i))
			switch C.sqlite3_column_type(s, i) {
			case C.SQLITE_INTEGER:
				r[k] = int64(C.sqlite3_column_int64(s, i))
			case C.SQLITE_FLOAT:
				r[k] = float64(C.sqlite3_column_double(s, i))
			case C.SQLITE_NULL:
				r[k] = nil
			default:
				r[k] = C.GoStringN((*C.char)(unsafe.Pointer(C.sqlite3_column_text(s, i))), C.int(C.sqlite3_column_bytes(s, i)))
			}
		}
		rows = append(rows, r)
	}
	return rows, nil
}

// Backup uses the online backup API, so committed WAL transactions are included.
func (d *DB) Backup(path string) error {
	if d.protected {
		return errors.New("use an encrypted volume snapshot for this database")
	}
	if strings.ContainsRune(path, 0) {
		return errors.New("SQLite backup path contains NUL")
	}
	return d.With(func(c *Conn) error {
		p := C.CString(path)
		defer C.free(unsafe.Pointer(p))
		var dst *C.sqlite3
		if C.sqlite3_open(p, &dst) != C.SQLITE_OK {
			if dst != nil {
				C.sqlite3_close_v2(dst)
			}
			return errors.New("open backup destination failed")
		}
		defer C.sqlite3_close_v2(dst)
		main := C.CString("main")
		defer C.free(unsafe.Pointer(main))
		b := C.sqlite3_backup_init(dst, main, c.ptr, main)
		if b == nil {
			return errors.New("initialize backup failed")
		}
		rc := C.sqlite3_backup_step(b, -1)
		end := C.sqlite3_backup_finish(b)
		if rc != C.SQLITE_DONE || end != C.SQLITE_OK {
			return fmt.Errorf("backup failed: %d/%d", rc, end)
		}
		return nil
	})
}
