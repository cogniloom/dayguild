package core

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/cogniloom/dayguild/internal/codex"
)

func TestResultMetadataLimits(t *testing.T) {
	file := codex.ResultFile{Name: "scene.png", Kind: "image", Size: 1, SHA256: HashToken("scene")}
	m := codex.ResultManifest{Title: "Scene", Files: []codex.ResultFile{file}}
	if !validManifest(m) {
		t.Fatal("valid manifest rejected")
	}
	for _, name := range []string{"../scene.png", "file:/scene.png", "here\\scene.png", "page.html", "script.svg", "scene.png\r\n"} {
		m.Files[0].Name = name
		if validManifest(m) {
			t.Fatalf("invalid name %q accepted", name)
		}
	}
	m.Files[0] = file
	m.Files[0].Size = 16<<30 + 1
	if validManifest(m) {
		t.Fatal("oversized file accepted")
	}
	m.Files = []codex.ResultFile{file, file}
	m.Files[1].Name = "SCENE.PNG"
	if validManifest(m) {
		t.Fatal("duplicate accepted")
	}
	m.Files = []codex.ResultFile{file}
	m.Changes = []codex.ResultChange{{Status: "added", Path: "../../private"}}
	if validManifest(m) {
		t.Fatal("out-of-scope change")
	}
	m.Changes = nil
	m.Files[0].Name = "build.zip"
	m.Files[0].Kind = "build"
	m.Snapshot, m.Tests, m.Platform, m.Engine = HashToken("snapshot"), "Launched", "Linux", "Unreal"
	if validManifest(m) {
		t.Fatal("unverified build")
	}
	m.Files[0].Verified = true
	if !validManifest(m) {
		t.Fatal("verified build")
	}
}

func TestHostedResultBoundary(t *testing.T) {
	s, r := queueFixture(t, true)
	s.SecurityKey = make([]byte, 32)
	for _, content := range []string{"data:image/png;base64,ZW1wdHk=", "  DATA:audio/wav;base64,YQ==", strings.Repeat("x", 100001)} {
		_, e := s.SharedCommand(admin, "assets.revise", mustJSON(map[string]string{"content": content, "baseId": r.BaseID}))
		if e == nil || !strings.Contains(e.Error(), "text only") {
			t.Fatal("hosted binary restriction", e)
		}
	}
	for _, p := range []Principal{admin, {ID: admin.ID, SessionID: "session", TokenID: "agent"}, {ID: admin.ID, SessionID: "session", guildMCP: &guildMCPLease{}}} {
		if _, e := s.GuildResults(p, "list", ResultAction{ProjectID: r.BaseID}); e == nil {
			t.Fatal("agent or missing browser session accepted")
		}
	}
}

func TestResultRetentionVerifiedAndPinned(t *testing.T) {
	s, record := queueFixture(t, true)
	s.TenantID = ID()
	s.SecurityKey = make([]byte, 32)
	secret := Secret()
	const endpoint = "https://project.owner.workers.dev"
	now := time.Now().UTC()
	old := now.AddDate(0, 0, -45).Format(time.RFC3339Nano)
	r := &resultRevision{Meta: Meta{ID: ID()}, Project: record.BaseID, Record: record.ID, Endpoint: endpoint, Published: old, State: "ready",
		Objects: []string{ID()}, Versions: []string{"v1"}, Manifest: codex.ResultManifest{Files: []codex.ResultFile{{Kind: "image", Name: "scene.png"}}}}
	for _, state := range []string{"approved", "accepted", "failed", "uploading", "reserved"} {
		r.State = state
		if eligibleToExpire(r, r.Objects[0], "v1", now, 30) {
			t.Fatal("unsafe cleanup", state)
		}
	}
	r.State = "revoked"
	r.AcceptedAt = old
	if eligibleToExpire(r, r.Objects[0], "v1", now, 30) {
		t.Fatal("previously accepted build lost pin")
	}
	r.State, r.AcceptedAt = "ready", ""
	if err := s.Store.Write(admin, func(tx *Tx) error {
		if e := s.configureResults(tx, admin, ResultAction{ProjectID: r.Project, Endpoint: endpoint, Secret: secret}); e != nil {
			return e
		}
		return tx.put(resultKind, r)
	}); err != nil {
		t.Fatal(err)
	}
	l := s.resultLink(r, 0, "expire", now.Add(time.Minute).Unix())
	check := func(days int64, version, domain string, want bool) {
		t.Helper()
		l.Days, l.Version = days, version
		payload := base64.RawURLEncoding.EncodeToString(mustJSON(l))
		token := payload + "." + macResult(secret, domain+"\n"+payload)
		if s.VerifyResult(token) != want {
			t.Fatalf("unexpected retention authorization for %d/%s/%s", days, version, domain)
		}
	}
	check(30, "v1", "link", false)
	check(1, "v1", "expire", false)
	check(60, "v1", "expire", false)
	check(30, "v2", "expire", false)
	check(30, "v1", "expire", true)
	check(30, "v1", "expire", true)
	if e := s.Store.Read(func(tx *Tx) error {
		saved, e := get[resultRevision](tx, resultKind, r.ID)
		if e == nil && (saved.State != "revoked" || saved.ExpiredAt == "") {
			t.Fatal("cleanup precedes withdrawal")
		}
		return e
	}); e != nil {
		t.Fatal(e)
	}
}
