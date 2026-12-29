package codex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAccountMatch(t *testing.T) {
	makeAccount := func(id, workspace string) codexAccount {
		return codexAccount{Account: &struct{ Type string }{"chatgpt"}, UserID: id, WorkspaceRouting: &struct{ ChatGPTAccountID string }{workspace}}
	}
	a := makeAccount("a", "one")
	if !a.matches(a) {
		t.Fatal("same signed-in profile should work")
	}
	for _, b := range []codexAccount{{}, makeAccount("a", "two"), makeAccount("b", "one"), makeAccount("", "one"), makeAccount("a", "")} {
		if a.matches(b) || b.matches(a) {
			t.Fatal("switched or missing account accepted")
		}
	}
}

func TestAgentProfileBoundaries(t *testing.T) {
	w := Worker{Mode: "byos", UseCodexProfile: true, State: t.TempDir()}
	j := Job{Kind: "task", AgentMCP: true, ChatMCPToken: "capability", PersonalTools: true}
	for _, kind := range []string{"task", "chat", "discover"} {
		j.Kind = kind
		if !w.useProfile(j) {
			t.Fatal(kind)
		}
	}
	for _, kind := range []string{"status", "login", "disconnect", "thread", "unknown"} {
		j.Kind = kind
		if w.useProfile(j) {
			t.Fatal(kind)
		}
	}
	j.Kind = "task"
	j.ReviewOnly = true
	if !w.useProfile(j) {
		t.Fatal("QA lost tools")
	}
	j.PersonalTools = false
	if w.useProfile(j) {
		t.Fatal("scoped job got desktop")
	}
	j.PersonalTools = true
	for _, profile := range []Worker{{Mode: "byok", UseCodexProfile: true}, {Mode: "byos", uid: 1001, UseCodexProfile: true}, {Mode: "byos"}} {
		if profile.useProfile(j) {
			t.Fatal("wrong worker got tools")
		}
	}
	id := "12345678-1234-1234-1234-123456789abc"
	j.Kind, j.ThreadID = "thread", id
	if w.useProfile(j) || w.recordProfileThread("../../x") == nil {
		t.Fatal("unrelated desktop thread allowed")
	}
	if err := w.recordProfileThread(id); err != nil || !w.useProfile(j) {
		t.Fatal("registered conversation missing", err)
	}
}

func TestAgentLaunchOptions(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	w := Worker{Mode: "byos", State: canonicalTempDir(t), URL: "https://example.test", Token: "pairing", Executable: exe, Execution: Execution{Root: canonicalTempDir(t), Mode: "auto_review"}}
	if err = os.Mkdir(filepath.Join(w.State, "work"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"chat", "task"} {
		j := Job{AgentMCP: true, Kind: kind, PersonalTools: true, ExecutionAllowed: true, ProjectID: "p", ChatMCPToken: "scoped-secret"}
		s, e := w.startForJob(j)
		if e != nil {
			t.Fatal(e)
		}
		s.close()
		args, env := strings.Join(s.cmd.Args, " "), strings.Join(s.cmd.Env, "\n")
		for _, disabled := range []string{"apps", "plugins", "hooks", "multi_agent", "shell_tool", "in_app_browser"} {
			if strings.Contains(args, "--disable "+disabled) {
				t.Fatal(disabled)
			}
		}
		if s.workspace == "" || strings.Contains(args, j.ChatMCPToken) || strings.Contains(env, j.ChatMCPToken) || !strings.Contains(args, "dayguild_call") {
			t.Fatal("missing or misplaced tools")
		}
		if !strings.Contains(args, `web_search="live"`) {
			t.Fatal("missing web search")
		}
	}
}

func TestSessionToolsWithoutLocalExecution(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	w := Worker{Mode: "byos", State: canonicalTempDir(t), URL: "https://example.test", Executable: exe}
	if err := os.Mkdir(filepath.Join(w.State, "work"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, j := range []Job{
		{Kind: "chat"}, {Kind: "task"}, {Kind: "discover"}, {Kind: "thread"},
		{Kind: "chat", ChatMCPToken: "legacy"},
		{Kind: "chat", AgentMCP: true, PersonalTools: true, ReviewOnly: true, ChatMCPToken: "brief"},
		{Kind: "task", AgentMCP: true, ChatMCPToken: "scoped"},
	} {
		s, err := w.startForJob(j)
		if err != nil {
			t.Fatal(err)
		}
		s.close()
		args := strings.Join(s.cmd.Args, " ")
		if s.workspace != "" || !strings.Contains(args, "--disable shell_tool") || !strings.Contains(args, "--disable unified_exec") {
			t.Fatal(j.Kind, "acquired execution")
		}
		if strings.Count(args, "--disable ") != 2 || strings.Contains(args, "--enable hooks") || strings.Contains(args, `web_search="disabled"`) {
			t.Fatal(j.Kind, "overrode the selected profile's tool settings")
		}
	}
}
