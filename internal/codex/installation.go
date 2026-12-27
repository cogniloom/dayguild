package codex

import (
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// The archive builder reads this same release number, independent of Codex.
//
//go:embed connect.version
var connectVersion string

func ConnectVersion() string { return strings.TrimSpace(connectVersion) }

const ConnectPlatform = runtime.GOOS + "-" + runtime.GOARCH
const installationFile = ".dayguild-installation"

var installationPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)
var errInstallation = errors.New("Cannot read or save the Connect installation ID in the private state directory")

// InstallationID is read-only so a user can identify a running profile without
// acquiring the service lock. Never use a pairing token or a machine identifier.
func InstallationID(state string) (string, error) {
	path := filepath.Join(state, installationFile)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() != 32 {
		return "", errInstallation
	}
	id, err := os.ReadFile(path)
	if err != nil || !installationPattern.Match(id) {
		return "", errInstallation
	}
	return string(id), nil
}

// Only called with the private state directory locked. New and upgraded
// profiles acquire an ID once, without changing their existing pairing marker.
func ensureInstallationID(state string) (string, error) {
	id, err := InstallationID(state)
	if id != "" || err != nil {
		return id, err
	}
	var data [16]byte
	if _, err := rand.Read(data[:]); err != nil {
		return "", errInstallation
	}
	id = hex.EncodeToString(data[:])
	f, err := os.CreateTemp(state, ".installation-*")
	if err != nil {
		return "", errInstallation
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(id)
	if f.Close() != nil || err != nil || os.Rename(f.Name(), filepath.Join(state, installationFile)) != nil {
		return "", errInstallation
	}
	return id, nil
}
