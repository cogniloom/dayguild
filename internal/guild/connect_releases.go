package guild

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

var connectVersionPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})(\.(0|[1-9][0-9]{0,8})){2}$`)

func validConnectVersion(version string) bool {
	return connectVersionPattern.MatchString(version)
}

type connectReleaseCache struct {
	mu       sync.Mutex
	archives map[string]connectArchiveDigest
}

type connectArchiveDigest struct {
	file os.FileInfo
	sum  string
}

func sameArchive(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// Each bundle includes the full Codex runtime. Hash it once on startup and
// again only after replacement. Concurrent Guild reads share the same check.
func (c *connectReleaseCache) digest(path string) connectArchiveDigest {
	c.mu.Lock()
	defer c.mu.Unlock()
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || before.Size() == 0 {
		return connectArchiveDigest{}
	}
	if cached, ok := c.archives[path]; ok && sameArchive(cached.file, before) {
		return cached
	}
	f, err := os.Open(path)
	if err != nil {
		return connectArchiveDigest{}
	}
	defer f.Close()
	hash := sha256.New()
	if n, err := io.Copy(hash, f); err != nil || n != before.Size() {
		return connectArchiveDigest{}
	}
	after, err := os.Lstat(path)
	if err != nil || !sameArchive(before, after) {
		return connectArchiveDigest{}
	}
	if c.archives == nil {
		c.archives = make(map[string]connectArchiveDigest)
	}
	sum := hex.EncodeToString(hash.Sum(nil))
	c.archives[path] = connectArchiveDigest{after, sum}
	return c.archives[path]
}

func connectMetadata(path string) string {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 128 {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 129))
	if err != nil || len(b) > 128 {
		return ""
	}
	// package.py writes text in the build machine's native newline style.
	return strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
}

// A legacy bundle can still be downloaded. Only advertise a version when
// both publisher sidecars and the actual bytes agree, including during rollout.
func (s *Server) connectReleases(available []string) map[string]string {
	versions := make(map[string]string)
	for _, name := range available {
		if version, _ := s.connectRelease(name); version != "" {
			versions[name] = version
		}
	}
	return versions
}

func (s *Server) connectRelease(name string) (string, os.FileInfo) {
	if s.c.Downloads == "" || downloads[name] == "" || !(strings.HasSuffix(name, ".zip") || strings.HasSuffix(name, ".tar.gz")) {
		return "", nil
	}
	path := filepath.Join(s.c.Downloads, name)
	version, sum, ok := strings.Cut(connectMetadata(path+".version"), " ")
	if !ok || !validConnectVersion(version) || len(sum) != sha256.Size*2 || connectMetadata(path+".sha256") != sum+"  "+name {
		return "", nil
	}
	archive := s.connectCache.digest(path)
	if archive.sum != sum {
		return "", nil
	}
	return version, archive.file
}

// Serve the verified file handle even if a publisher atomically replaces
// the archive while the user has the update dialog open.
func (s *Server) openConnectRelease(name, version string) (*os.File, os.FileInfo) {
	current, info := s.connectRelease(name)
	if current == "" || current != version {
		return nil, nil
	}
	file, err := os.Open(filepath.Join(s.c.Downloads, name))
	if err != nil {
		return nil, nil
	}
	if st, err := file.Stat(); err != nil || !sameArchive(st, info) {
		file.Close()
		return nil, nil
	}
	return file, info
}
