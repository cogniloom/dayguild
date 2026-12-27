package main

import (
	"path/filepath"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

func TestDefaultProfileAndLocalChoice(t *testing.T) {
	pair := filepath.Join(t.TempDir(), "pair-1")
	if err := privateDirectory(pair); err != nil {
		t.Fatal(err)
	}
	w := codex.Worker{State: filepath.Join(pair, "state")}
	for _, tc := range []struct {
		args []string
		want bool
	}{
		{[]string{"background"}, true}, {[]string{"tools", "paired"}, false}, {[]string{"resume"}, false}, {[]string{"tools", "profile"}, true}, {[]string{"background"}, true},
	} {
		if err := profileChoice(&w, tc.args); err != nil || w.UseCodexProfile != tc.want {
			t.Fatal(tc.args, err)
		}
	}
	if err := profileChoice(&w, []string{"tools", "/tmp/untrusted"}); err == nil {
		t.Fatal("caller supplied home")
	}
}
