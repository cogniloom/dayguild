package studio

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsConsoleRejectsPipes(t *testing.T) {
	r, w, e := os.Pipe()
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	defer w.Close()
	if terminal(r) || terminal(w) {
		t.Fatal("pipe accepted as console")
	}
}

func TestWindowsProjectPaths(t *testing.T) {
	s, _, _ := mock(t)
	s.edit = true
	for _, path := range []string{"dir\\.ssh\\config", "dir\\AUTH.JSON", "dir\\.env.local", "dir\\secret.pem", "file:stream", "CON.txt", "C:relative", "\\rooted", "\\\\host\\share", "\\\\?\\C:\\work", "dir.\\file", "dir \\file", "..\\other", strings.ToUpper(s.dir)} {
		if _, e := s.path(path, true); e == nil {
			t.Errorf("accepted %q", path)
		}
	}
	for _, path := range []string{"src/main.go", filepath.Join(strings.ToUpper(s.dir), "file name.txt")} {
		if _, e := s.path(path, true); e != nil {
			t.Errorf("%q: %v", path, e)
		}
	}
}
