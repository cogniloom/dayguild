package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

func TestBatchSourceCopies(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("requires git")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	// Use a local test remote only. The same validated OWNER/REPO arguments
	// are used on every OS, including paths containing spaces.
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = home
		if out, e := cmd.CombinedOutput(); e != nil {
			t.Fatal(string(out), e)
		}
	}
	git("config", "--global", "url."+filepath.ToSlash(home)+"/.insteadOf", "https://github.com/")
	for _, label := range []string{"one", "two"} {
		path := filepath.Join(home, "owner", label+".git")
		git("init", "-q", path)
		if e := os.WriteFile(filepath.Join(path, "README"), []byte(label), 0600); e != nil {
			t.Fatal(e)
		}
		git("-C", path, "add", "README")
		git("-C", path, "-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "-qm", "fixture")
	}
	x := codex.Execution{Root: filepath.Join(home, "working copies"), Sources: map[string]string{}}
	if e := cloneSources(&x, []string{"owner/one", "owner/two"}); e != nil {
		t.Fatal(e)
	}
	for _, label := range []string{"one", "two"} {
		dir := x.Sources["owner/"+label]
		if b, e := os.ReadFile(filepath.Join(dir, "README")); e != nil || string(b) != label {
			t.Fatal("missing source", label, e)
		}
	}
	if cloneSources(&x, []string{"owner/ONE"}) == nil {
		t.Fatal("replaced existing working copy")
	}
}
