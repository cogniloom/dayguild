package core

import (
	"reflect"
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

func TestRunnerLoginSelection(t *testing.T) {
	s, first := runnerFixture(t)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		a := tx.personal(admin.ID)
		a.Config.Background, a.Config.Delegated, a.Config.DelegationVersion = true, true, 3
		a.BackgroundPreference = new(bool)
		a.Config.Model, a.Config.Effort, a.Config.LiveSupported = "original", "high", true
		a.Config.Models = []GuildModel{{ID: "original", Efforts: []string{"high"}}}
		a.Config.RateLimits = mustJSON(codex.Limits{Secondary: &codex.Window{UsedPercent: 100}})
		return tx.put(guildPrivate, a)
	}); err != nil {
		t.Fatal(err)
	}
	runnerClaim(t, s, "one", first, "")
	second, third := first, first
	second.Installation.ID = strings.Repeat("b", 32)
	third.Installation.ID = strings.Repeat("c", 32)
	two := appendRunner(t, s, second, false)
	three := appendRunner(t, s, third, false)
	rows, before := runnerView(t, s, 3)
	target := rows[1].LoginTarget
	if rows[0].LoginTarget != "" || target == "" || target == rows[2].LoginTarget || strings.Contains(target, second.Installation.ID) {
		t.Fatal("expected a private, distinct selector for each signed-out runner")
	}
	selectRunner := func(p Principal, id string) error {
		_, err := s.GuildAction(p, "control", GuildAction{Action: "login", LoginTarget: &id})
		return err
	}
	token := admin
	token.TokenID = "scoped"
	if selectRunner(token, target) == nil || selectRunner(admin, "") == nil || selectRunner(admin, "wrong") == nil {
		t.Fatal("invalid selector or principal accepted")
	}
	if err := selectRunner(admin, target); err != nil {
		t.Fatal(err)
	}
	if selectRunner(admin, rows[2].LoginTarget) == nil {
		t.Fatal("another device login was allowed to overlap")
	}
	runnerClaim(t, s, "one", first, "")
	runnerClaim(t, s, three, third, "")
	login := runnerClaim(t, s, two, second, "login")
	runnerEvent(t, s, two, login, codex.Event{Type: "device", UserCode: "fixture-code", VerificationURL: "https://auth.openai.com/codex/device"})
	rows, during := runnerView(t, s, 3)
	if !rows[1].SigningIn || rows[0].SigningIn || rows[2].SigningIn || during.Device == nil || during.Device.Code != "fixture-code" {
		t.Fatal("device challenge did not match selected runner")
	}
	runnerEvent(t, s, two, login, codex.Event{Type: "status", Connected: true, Models: []codex.Model{{ID: "different"}}, RateLimits: &codex.Limits{Primary: &codex.Window{UsedPercent: 2}}})
	rows, after := runnerView(t, s, 3)
	if !rows[0].Connected || !rows[1].Connected || rows[2].Connected || rows[1].SigningIn || rows[1].LoginTarget != "" ||
		!reflect.DeepEqual(before, after) || selectRunner(admin, target) == nil {
		t.Fatal("signing in one runner changed another runner, member settings or allowed a stale click")
	}
	runnerClaim(t, s, three, third, "")
}

func TestRunnerLoginInstallationChanged(t *testing.T) {
	for _, step := range []string{"before click", "before claim", "after challenge"} {
		t.Run(step, func(t *testing.T) {
			s, first := runnerFixture(t)
			runnerClaim(t, s, "one", first, "")
			second := first
			second.Installation.ID = strings.Repeat("b", 32)
			key := appendRunner(t, s, second, false)
			rows, before := runnerView(t, s, 2)
			replacement := second
			replacement.Installation.ID = strings.Repeat("c", 32)
			if step == "before click" {
				runnerClaim(t, s, key, replacement, "")
			}
			_, err := s.GuildAction(admin, "control", GuildAction{Action: "login", LoginTarget: &rows[1].LoginTarget})
			if step == "before click" {
				if StatusOf(err) != 409 {
					t.Fatal("stale click accepted")
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if step == "after challenge" {
				login := runnerClaim(t, s, key, second, "login")
				runnerEvent(t, s, key, login, codex.Event{Type: "device", UserCode: "fixture", VerificationURL: "https://auth.openai.com/codex/device"})
				runnerClaim(t, s, key, replacement, "")
				runnerEvent(t, s, key, login, codex.Event{Type: "status", Connected: true})
			}
			runnerClaim(t, s, key, replacement, "")
			rows, after := runnerView(t, s, 2)
			if !rows[0].Connected || rows[1].Connected || !reflect.DeepEqual(before, after) {
				t.Fatal("login transferred to a different installation")
			}
		})
	}
}
