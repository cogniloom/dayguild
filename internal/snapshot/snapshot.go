// Package snapshot provides offline, paired database/key backup and guarded restore.
// Stop all Strata processes before either operation; SQLite snapshots of separate
// databases are not a cross-database transaction while writers are running.
package snapshot

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/githubapp"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"io"
	"os"
	"path/filepath"
)

const Guard = ".restore-in-progress"

type manifest struct {
	Version     int               `json:"version"`
	Tenant      string            `json:"tenant"`
	ExternalKey bool              `json:"externalKey"`
	Files       map[string]string `json:"files"`
}

func allowed(name string) bool {
	return name == "strata.db" || name == "github.db" || name == "github.key" || name == "manifest.json"
}
func hash(path string) (string, error) {
	f, e := os.Open(path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	h := sha256.New()
	_, e = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), e
}
func Create(data, tenant, externalKey string, out io.Writer) error {
	if _, e := os.Stat(filepath.Join(data, Guard)); e == nil {
		return errors.New("restore is incomplete; do not snapshot this directory")
	}
	tmp, e := os.MkdirTemp("", "strata-snapshot-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(tmp)
	m := manifest{Version: 1, Tenant: tenant, ExternalKey: externalKey != "", Files: map[string]string{}}
	for _, name := range []string{"strata.db", "github.db"} {
		path := filepath.Join(data, name)
		if _, e = os.Stat(path); os.IsNotExist(e) && name == "github.db" {
			continue
		} else if e != nil {
			return e
		}
		db, e := sqlite.Open(path)
		if e != nil {
			return e
		}
		e = db.Backup(filepath.Join(tmp, name))
		db.Close()
		if e != nil {
			return e
		}
		m.Files[name], e = hash(filepath.Join(tmp, name))
		if e != nil {
			return e
		}
	}
	if _, ok := m.Files["github.db"]; ok {
		key, e := githubapp.LoadKey(data, externalKey)
		if e != nil {
			return e
		}
		if !m.ExternalKey {
			if e = os.WriteFile(filepath.Join(tmp, "github.key"), key, 0600); e != nil {
				return e
			}
			m.Files["github.key"], e = hash(filepath.Join(tmp, "github.key"))
			if e != nil {
				return e
			}
		}
	}
	b, e := json.Marshal(m)
	if e != nil {
		return e
	}
	if e = os.WriteFile(filepath.Join(tmp, "manifest.json"), b, 0600); e != nil {
		return e
	}
	tw := tar.NewWriter(out)
	for _, name := range []string{"manifest.json", "strata.db", "github.db", "github.key"} {
		f, e := os.Open(filepath.Join(tmp, name))
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return e
		}
		info, e := f.Stat()
		if e != nil {
			f.Close()
			return e
		}
		e = tw.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: info.Size(), Typeflag: tar.TypeReg})
		if e == nil {
			_, e = io.Copy(tw, f)
		}
		f.Close()
		if e != nil {
			return e
		}
	}
	return tw.Close()
}

// Restore validates into a private staging directory before touching live data.
// The guard prevents startup after interrupted multi-file replacement. Recovery
// requires re-running restore from a known complete backup, not removing the guard.
func Restore(data, tenant, externalKey string, in io.Reader) error {
	if e := os.MkdirAll(data, 0700); e != nil {
		return e
	}
	tmp, e := os.MkdirTemp(data, ".restore-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(tmp)
	seen := map[string]bool{}
	tr := tar.NewReader(in)
	for {
		h, e := tr.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
		if !allowed(h.Name) || seen[h.Name] || h.Typeflag != tar.TypeReg || h.Size < 0 || h.Size > 64<<30 {
			return errors.New("invalid, duplicate or oversized backup member")
		}
		if h.Name == "manifest.json" && h.Size > 8192 || h.Name == "github.key" && h.Size != 32 {
			return errors.New("invalid manifest/key size")
		}
		seen[h.Name] = true
		f, e := os.OpenFile(filepath.Join(tmp, h.Name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		_, e = io.CopyN(f, tr, h.Size)
		if e == nil {
			e = f.Sync()
		}
		closeErr := f.Close()
		if e != nil {
			return e
		}
		if closeErr != nil {
			return closeErr
		}
	}
	if !seen["strata.db"] || !seen["manifest.json"] {
		return errors.New("a complete .tar backup is required; this is not a legacy core-only .db restore")
	}
	b, e := os.ReadFile(filepath.Join(tmp, "manifest.json"))
	if e != nil {
		return e
	}
	var m manifest
	if e = json.Unmarshal(b, &m); e != nil {
		return e
	}
	if m.Version != 1 || m.Tenant != tenant {
		return errors.New("unsupported snapshot format or mismatched STRATA_TENANT_ID")
	}
	if len(m.Files) != len(seen)-1 {
		return errors.New("manifest membership mismatch")
	}
	for name, expected := range m.Files {
		if !seen[name] || name == "manifest.json" {
			return errors.New("invalid manifest file")
		}
		actual, e := hash(filepath.Join(tmp, name))
		if e != nil {
			return e
		}
		if actual != expected {
			return fmt.Errorf("checksum mismatch: %s", name)
		}
	}
	if e = validateDB(filepath.Join(tmp, "strata.db"), false, tenant); e != nil {
		return e
	}
	if seen["github.db"] {
		if m.ExternalKey && externalKey == "" {
			return errors.New("backup requires its original external STRATA_INTEGRATION_KEY")
		}
		if !m.ExternalKey && externalKey != "" {
			return errors.New("this backup uses github.key; unset STRATA_INTEGRATION_KEY before restore")
		}
		key, e := githubapp.LoadKey(tmp, externalKey)
		if e != nil {
			return e
		}
		if e = validateDB(filepath.Join(tmp, "github.db"), true, tenant); e != nil {
			return e
		}
		st, e := githubapp.NewStore(filepath.Join(tmp, "github.db"), tenant, key)
		if e != nil {
			return e
		}
		_, e = st.App()
		st.Close()
		if e != nil && core.StatusOf(e) != 404 {
			return errors.New("GitHub credentials cannot be decrypted with the backup key")
		}
	}
	if e = os.WriteFile(filepath.Join(data, Guard), []byte("Restore in progress. Re-run a complete restore if interrupted.\n"), 0600); e != nil {
		return e
	}
	if e = syncDir(data); e != nil {
		return e
	}
	// Validate and prepare every file before entering this replacement phase.
	for _, name := range []string{"strata.db", "github.db", "github.key"} {
		for _, suffix := range []string{"-wal", "-shm"} {
			if e = os.Remove(filepath.Join(data, name+suffix)); e != nil && !os.IsNotExist(e) {
				return e
			}
		}
		path := filepath.Join(data, name)
		if seen[name] {
			if e = os.Rename(filepath.Join(tmp, name), path); e != nil {
				return e
			}
		} else if e = os.Remove(path); e != nil && !os.IsNotExist(e) {
			return e
		}
	}
	if e = syncDir(data); e != nil {
		return e
	}
	if e = os.Remove(filepath.Join(data, Guard)); e != nil {
		return e
	}
	return syncDir(data)
}
func syncDir(path string) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}
func validateDB(path string, github bool, tenant string) error {
	db, e := sqlite.Open(path)
	if e != nil {
		return e
	}
	defer db.Close()
	e = db.Transaction(func(c *sqlite.Conn) error {
		rows, e := c.Query("PRAGMA integrity_check")
		if e != nil {
			return e
		}
		if len(rows) != 1 {
			return errors.New("database integrity check failed")
		}
		for _, v := range rows[0] {
			if v != "ok" {
				return errors.New("database integrity check failed")
			}
		}
		table := "metadata"
		if github {
			table = "gh_meta"
		}
		rows, e = c.Query("SELECT value FROM " + table + " WHERE key='schema'")
		if e != nil {
			return e
		}
		if len(rows) != 1 || (rows[0]["value"] != "1" && (github || (rows[0]["value"] != "2" && rows[0]["value"] != "3" && rows[0]["value"] != "4" && rows[0]["value"] != "5" && rows[0]["value"] != "6" && rows[0]["value"] != core.SchemaVersion))) {
			return errors.New("unsupported database schema")
		}
		queries := []string{`UPDATE entities SET json=json_set(json,'$.status','cancelled','$.cancelRequested',json('true'),'$.message','Cancelled on restore to prevent side-effect replay.') WHERE kind='run' AND json_extract(json,'$.status') NOT IN ('passed','failed','cancelled')`, `DELETE FROM entities WHERE kind IN ('token','browser-session','identity-ticket','identity-mail','identity-throttle')`, `UPDATE metadata SET value=CAST(value AS INTEGER)+1 WHERE key='revision'`}
		if github {
			rows, e = c.Query(`SELECT DISTINCT tenant FROM gh_documents`)
			if e != nil {
				return e
			}
			for _, r := range rows {
				if r["tenant"] != tenant {
					return errors.New("snapshot contains another tenant")
				}
			}
			queries = []string{`DELETE FROM gh_documents WHERE kind IN ('flow','consent')`, `UPDATE gh_documents SET json=json_set(json,'$.checkedAt',0) WHERE kind IN ('repo','installation')`, `UPDATE gh_requests SET state='uncertain' WHERE state='started'`}
		}
		if !github {
			if e = core.QuarantineJobsOnRestore(c); e != nil {
				return e
			}
		}
		for _, q := range queries {
			if e = c.Exec(q); e != nil {
				return e
			}
		}
		return nil
	})
	if e != nil {
		return e
	}
	return db.With(func(c *sqlite.Conn) error { _, e := c.Query("PRAGMA wal_checkpoint(TRUNCATE)"); return e })
}
