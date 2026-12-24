package guild

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestConnectDownloads(t *testing.T) {
	dir := t.TempDir()
	server := Server{c: Config{Downloads: dir}}
	for _, name := range []string{"windows-amd64.zip", "windows-arm64.zip", "windows-amd64", "windows-arm64", "windows-x86.zip", "darwin-arm64.zip", "linux-amd64.tar.gz", "darwin-arm64", "linux-amd64"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	got := server.availableDownloads()
	slices.Sort(got)
	if !slices.Equal(got, []string{"darwin-arm64", "darwin-arm64.zip", "linux-amd64", "linux-amd64.tar.gz", "windows-amd64.zip", "windows-arm64.zip"}) {
		t.Fatal(got)
	}
	if downloads["windows-amd64.zip"] != "Dayguild-Connect-Windows-x64.zip" || downloads["windows-arm64.zip"] != "Dayguild-Connect-Windows-ARM64.zip" {
		t.Fatal("Windows attachment names")
	}
	if err := os.Truncate(filepath.Join(dir, "windows-amd64.zip"), 0); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(server.availableDownloads(), "windows-amd64.zip") {
		t.Fatal("empty bundle advertised")
	}
}
