package githubapp

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// LoadKey accepts an operator-supplied hex key or creates a persistent 0600 key.
// Losing this key makes App credentials unreadable; it must be backed up with DB.
func LoadKey(dataDir, configured string) ([]byte, error) {
	if configured != "" {
		b, e := hex.DecodeString(configured)
		if e != nil || len(b) != 32 {
			return nil, fmt.Errorf("STRATA_INTEGRATION_KEY must be 64 hex characters")
		}
		return b, nil
	}
	path := filepath.Join(dataDir, "github.key")
	if b, e := os.ReadFile(path); e == nil {
		if len(b) != 32 {
			return nil, fmt.Errorf("invalid integration key file")
		}
		return b, nil
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	if info, e := os.Stat(filepath.Join(dataDir, "github.db")); e == nil && info.Size() > 0 {
		return nil, fmt.Errorf("github.db exists but github.key is missing; restore the original key, do not generate a replacement")
	}
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		return nil, e
	}
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(e, os.ErrExist) {
		return LoadKey(dataDir, configured)
	}
	if e != nil {
		return nil, e
	}
	if _, e = f.Write(b); e != nil {
		f.Close()
		os.Remove(path)
		return nil, e
	}
	if e = f.Sync(); e != nil {
		f.Close()
		return nil, e
	}
	if e = f.Close(); e != nil {
		return nil, e
	}
	return b, nil
}
