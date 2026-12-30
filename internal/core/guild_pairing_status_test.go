package core

import (
	"reflect"
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

func TestSecondaryPairingStatus(t *testing.T) {
	for _, mode := range []string{
		"confirmed", "legacy", "no session", "provider failure", "missing limits", "full", "wrong model",
		"wrong host", "shared ID", "revoked", "disconnect", "expired", "denied", "device",
		"generation", "no sibling", "no delegation", "new credential", "another control", "host changed",
	} {
		t.Run(mode, func(t *testing.T) {
			s, first := runnerFixture(t)
			edit := func(change func(*GuildPrivate)) {
				t.Helper()
				if err := s.Store.Write(admin, func(tx *Tx) error {
					a := tx.personal(admin.ID)
					change(a)
					return tx.put(guildPrivate, a)
				}); err != nil {
					t.Fatal(err)
				}
			}
			edit(func(a *GuildPrivate) {
				a.Config.Background, a.Config.Delegated, a.Config.DelegationVersion = true, true, 3
				a.Config.Model, a.Config.LiveSupported = "original", true
				a.Config.Models = []GuildModel{{ID: "original", IsDefault: true, DefaultEffort: "high", Efforts: []string{"high"}}}
				a.Config.RateLimits = mustJSON(codex.Limits{Secondary: &codex.Window{UsedPercent: 100}})
				a.MemoryGeneration = "current"
			})
			runnerClaim(t, s, "one", first, "")
			second := first
			second.Installation.ID = strings.Repeat("b", 32)
			if mode == "shared ID" {
				second = first
			}
			token, err := s.GuildAction(admin, "pair", GuildAction{Mode: "byos", AddRunner: true})
			if err != nil {
				t.Fatal(err)
			}
			login := runnerClaim(t, s, token, second, "login")
			msg := "Codex did not respond in time"
			if mode == "denied" {
				msg = "Device login failed or expired. Reconnect to try again"
			}
			runnerEvent(t, s, token, login, codex.Event{Type: "error", Error: msg})
			signed := readAutonomous(t, s, login["id"].(string))
			if mode == "legacy" || mode == "new credential" || mode == "another control" {
				switch mode {
				case "legacy":
					signed.InstallationID, signed.LoginPair, signed.DelegationVersion = "", "", 0
				case "new credential":
					signed.LoginPair = "previous"
				case "another control":
					signed = newGuildJob(admin.ID, "status")
					signed.State, signed.Runner = "failed", 1
				}
				if err := s.Store.Write(admin, func(tx *Tx) error { return tx.put(guildRun, signed) }); err != nil {
					t.Fatal(err)
				}
			}
			runnerClaim(t, s, "one", first, "")
			switch mode {
			case "wrong host":
				second.Installation.ID = strings.Repeat("c", 32)
			case "device":
				edit(func(a *GuildPrivate) { a.Config.Device = &GuildDevice{Code: "pending"} })
			case "generation":
				edit(func(a *GuildPrivate) { a.MemoryGeneration = "changed" })
			case "no sibling":
				edit(func(a *GuildPrivate) { a.Runners[0].Connected = false })
			case "no delegation":
				edit(func(a *GuildPrivate) { a.Config.Delegated = false })
			}
			switch mode {
			case "wrong host", "device", "generation", "no sibling", "no delegation", "denied", "shared ID", "new credential", "another control":
				runnerClaim(t, s, token, second, "")
				return
			}
			_, before := runnerView(t, s, 2)
			job := runnerClaim(t, s, token, second, "status")
			if job["prompt"] != "" || job["instructions"] != "" {
				t.Fatal("unexpected prompt")
			}
			for _, k := range []string{"interactive", "chatMcpToken", "agentMcp", "executionAllowed", "humanApproval", "personalTools", "apiKey"} {
				if _, ok := job[k]; ok {
					t.Fatalf("status acquired %s", k)
				}
			}
			runnerClaim(t, s, token, second, "")
			runnerEvent(t, s, token, job, codex.Event{Type: "heartbeat"})
			event := codex.Event{Type: "status", Connected: true, Models: []codex.Model{{ID: "original", IsDefault: true, DefaultEffort: "high", Efforts: []string{"high"}}}, RateLimits: &codex.Limits{Primary: &codex.Window{UsedPercent: 1}}}
			switch mode {
			case "no session":
				event.Connected = false
			case "provider failure":
				event = codex.Event{Type: "error", Error: "private failure"}
			case "full":
				event.RateLimits.Primary.UsedPercent = 100
			case "missing limits":
				event.RateLimits = nil
			case "wrong model":
				event.Models[0].ID = "unavailable"
			case "host changed":
				second.Installation.ID = strings.Repeat("c", 32)
				runnerClaim(t, s, token, second, "")
			case "revoked":
				edit(func(a *GuildPrivate) { a.Config.DelegationVersion++ })
			case "expired":
				probe := readAutonomous(t, s, job["id"].(string))
				probe.Until = 0
				if err := s.Store.Write(admin, func(tx *Tx) error { return tx.put(guildRun, probe) }); err != nil {
					t.Fatal(err)
				}
				if err := s.ExpireGuildLeases(); err != nil {
					t.Fatal(err)
				}
			case "disconnect":
				if _, err := s.GuildAction(admin, "control", GuildAction{Action: "disconnect"}); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "expired" || mode == "disconnect" {
				event.ID, event.Lease = job["id"].(string), job["lease"].(string)
				if err := s.GuildEvent(admin.ID, token, event); StatusOf(err) != 409 {
					t.Fatal("late result accepted")
				}
				if mode == "disconnect" {
					runnerEvent(t, s, token, runnerClaim(t, s, token, second, "disconnect"), codex.Event{Type: "status"})
					runnerClaim(t, s, token, second, "")
					return
				}
			} else {
				runnerEvent(t, s, token, job, event)
			}
			runnerClaim(t, s, token, second, "")
			rows, after := runnerView(t, s, 2)
			if !rows[0].Connected || rows[1].Connected != (mode == "confirmed") {
				t.Fatal("changed the wrong connection")
			}
			before.PendingSignIn = after.PendingSignIn
			if mode == "revoked" {
				before.DelegationVersion++
			}
			if !reflect.DeepEqual(before, after) {
				t.Fatal("status changed member settings or rate limits")
			}
			probe := readAutonomous(t, s, job["id"].(string))
			if probe.Turns != 1 || probe.State == "done" && mode != "confirmed" || strings.Contains(probe.Text, "private failure") ||
				mode == "no session" && !strings.Contains(probe.Text, "No active") || mode == "legacy" && !strings.Contains(probe.Text, "could not be verified") {
				t.Fatal("incorrect private status")
			}
		})
	}
}
