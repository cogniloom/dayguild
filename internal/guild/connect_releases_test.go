package guild

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestConnectReleaseVersions(t *testing.T) {
	for _, v := range []string{"0.0.0", "2.1.0", "2.100.12", "10.0.2"} {
		if !validConnectVersion(v) {
			t.Errorf("rejected %q", v)
		}
	}
	for _, v := range []string{"", "2", "2.1", "2.1.0.1", "02.1.0", "2.01.0", "2.1.00", "2.1.0-beta", "2.1.0\n", "2.1.1000000000", "<b>2.1.0"} {
		if validConnectVersion(v) {
			t.Errorf("accepted %q", v)
		}
	}
}

func releaseFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestConnectReleases(t *testing.T) {
	dir := t.TempDir()
	s := Server{c: Config{Downloads: dir}}
	expected := map[string]string{
		"linux-amd64.tar.gz": "2.1.1", "darwin-arm64.zip": "2.0.0",
		"windows-amd64.zip": "2.1.0", "windows-arm64.zip": "2.1.0",
	}
	fixtures := maps.Clone(expected)
	fixtures["linux-amd64"] = "2.1.0"
	fixtures["unlisted.zip"] = "2.1.0"
	var names []string
	for name, version := range fixtures {
		names = append(names, name)
		path := filepath.Join(dir, name)
		sum := fmt.Sprintf("%x", sha256.Sum256([]byte(name)))
		releaseFile(t, path, name)
		releaseFile(t, path+".version", version+" "+sum+"\n")
		releaseFile(t, path+".sha256", sum+"  "+name+"\n")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := s.connectReleases(names); !maps.Equal(got, expected) {
				t.Errorf("releases %v, want %v", got, expected)
			}
		}()
	}
	wg.Wait()
	if got := s.connectReleases(nil); len(got) != 0 {
		t.Errorf("advertised unavailable archives %v", got)
	}
}

func TestConnectReleaseRotation(t *testing.T) {
	dir := t.TempDir()
	s := Server{c: Config{Downloads: dir}}
	const name = "linux-amd64.tar.gz"
	path := filepath.Join(dir, name)
	check := func(want string) {
		t.Helper()
		if got := s.connectReleases([]string{name})[name]; got != want {
			t.Fatalf("release %q, want %q", got, want)
		}
	}
	old := fmt.Sprintf("%x", sha256.Sum256([]byte("old")))
	newSum := fmt.Sprintf("%x", sha256.Sum256([]byte("new")))
	releaseFile(t, path, "old")
	releaseFile(t, path+".sha256", old+"  "+name+"\n")
	check("") // No version sidecar on older distributions.
	for _, invalid := range []string{"2.1 " + old, "2.1.0 " + newSum, "2.1.0 " + old + "\nextra", strings.Repeat("x", 256)} {
		releaseFile(t, path+".version", invalid)
		check("")
	}
	releaseFile(t, path+".version", "2.1.0 "+old+"\n")
	check("2.1.0")

	// A replacement can have the same size and preserved modification time.
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	releaseFile(t, path+".next", "new")
	if err := os.Chtimes(path+".next", st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".next", path); err != nil {
		t.Fatal(err)
	}
	check("")
	releaseFile(t, path+".version", "2.2.0 "+newSum+"\r\n")
	check("")
	releaseFile(t, path+".sha256", newSum+"  "+name+"\r\n")
	check("2.2.0")
	if err := os.Truncate(path, 0); err != nil {
		t.Fatal(err)
	}
	check("")
}

func TestGatewayVersionedConnectDownload(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	s.c.Downloads = t.TempDir()
	a := memberFixture(t, s, "a", "")
	const name = "windows-arm64.zip"
	path := filepath.Join(s.c.Downloads, name)
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte("package")))
	releaseFile(t, path, "package")
	releaseFile(t, path+".version", "2.1.0 "+sum+"\n")
	releaseFile(t, path+".sha256", sum+"  "+name+"\n")
	get := func(version string, status int) {
		t.Helper()
		w := a.req("/guild/download/"+name+"?version="+version, "", "", false)
		if w.Code != status || (w.Body.String() == "package") != (status == 200) {
			t.Fatalf("unexpected download response for %q: %d", version, w.Code)
		}
	}
	get("2.1.0", 200)
	get("2.0.0", 409)
	releaseFile(t, path, "changed package")
	get("2.1.0", 409)
}
