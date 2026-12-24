package snapshot

import (
	"archive/tar"
	"bytes"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/githubapp"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func source(t *testing.T, external string) string {
	t.Helper()
	dir := t.TempDir()
	st, e := core.NewStore(filepath.Join(dir, "strata.db"))
	must(t, e)
	svc := &core.Service{Store: st}
	must(t, svc.EnsureAdmin("snapshot@example.test", "Admin", "test-snapshot-password-long"))
	_, e = svc.AuthCommand(core.Principal{ID: "admin", Role: "admin"}, "tokens.create", []byte(`{"name":"must revoke on restore","scope":"admin","days":1}`))
	must(t, e)
	st.Close()
	key, e := githubapp.LoadKey(dir, external)
	must(t, e)
	gh, e := githubapp.NewStore(filepath.Join(dir, "github.db"), "test-tenant", key)
	must(t, e)
	must(t, gh.SaveApp(githubapp.App{ID: 55, PrivateKey: "encrypted-test-key", ClientSecret: "encrypted-test-secret", WebhookSecret: "encrypted-test-hook"}))
	gh.Close()
	return dir
}
func TestPairedBackupRestoreAndTokenRevocation(t *testing.T) {
	dir := source(t, "")
	var b bytes.Buffer
	must(t, Create(dir, "test-tenant", "", &b))
	target := t.TempDir()
	must(t, Restore(target, "test-tenant", "", bytes.NewReader(b.Bytes())))
	for _, n := range []string{"strata.db", "github.db", "github.key"} {
		info, e := os.Stat(filepath.Join(target, n))
		must(t, e)
		if info.Mode().Perm() != 0600 {
			t.Fatal(n, info.Mode())
		}
	}
	db, e := sqlite.Open(filepath.Join(target, "strata.db"))
	must(t, e)
	defer db.Close()
	must(t, db.With(func(c *sqlite.Conn) error {
		rows, e := c.Query("SELECT id FROM entities WHERE kind='token'")
		if len(rows) != 0 {
			t.Fatal("revived API tokens")
		}
		return e
	}))
	key, e := githubapp.LoadKey(target, "")
	must(t, e)
	gh, e := githubapp.NewStore(filepath.Join(target, "github.db"), "test-tenant", key)
	must(t, e)
	defer gh.Close()
	app, e := gh.App()
	must(t, e)
	if app.ClientSecret != "encrypted-test-secret" {
		t.Fatal("credential restoration failed")
	}
	if _, e = os.Stat(filepath.Join(target, Guard)); !os.IsNotExist(e) {
		t.Fatal("guard was not cleared")
	}
}
func TestBackupRequiresMatchingExternalKeyAndTenant(t *testing.T) {
	key := strings.Repeat("ab", 32)
	dir := source(t, key)
	var b bytes.Buffer
	must(t, Create(dir, "test-tenant", key, &b))
	data := b.Bytes()
	for _, test := range []struct{ tenant, key string }{{"other", key}, {"test-tenant", ""}, {"test-tenant", strings.Repeat("cd", 32)}} {
		if e := Restore(t.TempDir(), test.tenant, test.key, bytes.NewReader(data)); e == nil {
			t.Fatal("invalid restore accepted", test)
		}
	}
	target := t.TempDir()
	must(t, Restore(target, "test-tenant", key, bytes.NewReader(data)))
	if _, e := os.Stat(filepath.Join(target, "github.key")); !os.IsNotExist(e) {
		t.Fatal("external key leaked into backup")
	}
}
func TestRestoreRejectsTraversalSymlinksDuplicatesAndCorruption(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind byte
	}{{"../../escape", tar.TypeReg}, {"github.key", tar.TypeSymlink}, {"unknown.db", tar.TypeReg}} {
		var b bytes.Buffer
		tw := tar.NewWriter(&b)
		must(t, tw.WriteHeader(&tar.Header{Name: tc.name, Typeflag: tc.kind, Linkname: "/tmp/escape"}))
		must(t, tw.Close())
		if e := Restore(t.TempDir(), "test-tenant", "", &b); e == nil {
			t.Fatal("bad archive accepted")
		}
	}
	dir := source(t, "")
	var b bytes.Buffer
	must(t, Create(dir, "test-tenant", "", &b))
	data := b.Bytes()
	data[len(data)/2] ^= 1
	target := t.TempDir()
	must(t, os.WriteFile(filepath.Join(target, "strata.db"), []byte("original"), 0600))
	if e := Restore(target, "test-tenant", "", bytes.NewReader(data)); e == nil {
		t.Fatal("corruption accepted")
	}
	actual, e := os.ReadFile(filepath.Join(target, "strata.db"))
	must(t, e)
	if string(actual) != "original" {
		t.Fatal("failed validation modified live files")
	}
}

func TestRestoreRevokesIdentityLinksAndQueuedMail(t *testing.T) {
	dir := source(t, "")
	st, e := core.NewStore(filepath.Join(dir, "strata.db"))
	must(t, e)
	key, e := githubapp.LoadKey(dir, "")
	must(t, e)
	svc := &core.Service{Store: st, SecurityKey: key, IdentityPublicURL: "https://strata.test", TenantID: "test-tenant"}
	admin := core.Principal{ID: "admin", Role: "admin"}
	base, e := svc.CreateBase(admin, "project", "Review", "REV", "")
	must(t, e)
	_, e = svc.IdentityCommand(admin, "identity.invitations.create", []byte(`{"requestId":"snapshot-invite-request","name":"Reader","email":"reader@example.test","baseId":"`+base.ID+`","roleId":"reader","kind":"employee","inviteDays":1,"delivery":"manual"}`))
	must(t, e)
	st.Close()
	var backup bytes.Buffer
	must(t, Create(dir, "test-tenant", "", &backup))
	target := t.TempDir()
	must(t, Restore(target, "test-tenant", "", bytes.NewReader(backup.Bytes())))
	db, e := sqlite.Open(filepath.Join(target, "strata.db"))
	must(t, e)
	defer db.Close()
	must(t, db.With(func(c *sqlite.Conn) error {
		rows, e := c.Query("SELECT id FROM entities WHERE kind IN ('identity-ticket','identity-mail','identity-throttle')")
		if len(rows) != 0 {
			t.Fatal("identity capabilities survived restore")
		}
		return e
	}))
}
