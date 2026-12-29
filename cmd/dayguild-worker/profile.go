package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/cogniloom/dayguild/internal/codex"
)

func profileChoice(w *codex.Worker, args []string) error {
	path := filepath.Join(filepath.Dir(w.State), "tools")
	if len(args) != 0 && args[0] == "tools" {
		if len(args) != 2 {
			return usage
		}
		switch args[1] {
		case "profile", "paired":
			if err := writePrivate(path, []byte(args[1])); err != nil {
				return err
			}
		case "status":
		default:
			return usage
		}
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		w.UseCodexProfile = true
		return nil
	}
	invalid := errors.New("Check the pairing's local tools setting")
	if err != nil || !info.Mode().IsRegular() || !privatePath(path, info) || info.Size() > 16 {
		return invalid
	}
	value, err := os.ReadFile(path)
	if err != nil || string(value) != "paired" && string(value) != "profile" {
		return invalid
	}
	w.UseCodexProfile = string(value) == "profile"
	return nil
}

func showTools(ctx context.Context, w codex.Worker) error {
	f, err := w.DiscoverLocal(ctx)
	if err != nil {
		return err
	}
	fmt.Println(f.Version)
	fmt.Println(toolSummary(f))
	if w.UseCodexProfile {
		fmt.Println("Use the local Codex profile when the signed-in user and workspace match.")
	} else {
		fmt.Println("Use only the paired Connect profile.")
	}
	for _, msg := range f.Warnings {
		fmt.Println(msg)
	}
	return nil
}

func toolSummary(f *codex.Features) string {
	return fmt.Sprintf("Reported by Codex · MCP servers %d · callable apps %d · enabled plugins %d · enabled skills %d · enabled trusted or managed hooks %d",
		len(f.MCP), f.CallableApps, f.EnabledPlugins, f.EnabledSkills, f.EnabledHooks)
}
