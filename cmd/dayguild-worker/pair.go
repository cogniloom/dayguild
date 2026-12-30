package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/cogniloom/dayguild/internal/codex"
)

var profileID = regexp.MustCompile(`^pair-[0-9]{1,20}$`)
var usage = errors.New("Usage: " + workerCommand + " version | connect [https://origin] [--headless] | pair https://origin | resume [pair-ID] | autostart enable|disable | execution approve-for-me [1-4] | execution source LABEL FOLDER | execution sources OWNER/REPO ... | execution isolation on|off | execution verify KEY VERSION MANIFEST.json | execution supply KEY VERSION MANIFEST.json | execution publish PROJECT_ID HTTPS_ORIGIN [ABSOLUTE_PACKAGER] [--source] | execution unpublish PROJECT_ID | execution status|off | tools profile|paired|status")

func readLine(ctx context.Context, in io.Reader) (string, error) {
	result := make(chan string, 1)
	go func() {
		value, err := bufio.NewReader(io.LimitReader(in, 16385)).ReadString('\n')
		if err != nil {
			value = ""
		}
		result <- strings.TrimSpace(value)
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case value := <-result:
		if value == "" {
			return "", errors.New("Missing response")
		}
		return value, nil
	}
}

func store(root, origin, token string) (string, error) {
	if !strings.HasPrefix(token, "worker.") || len(token) > 16384 || strings.ContainsAny(token, " \r\n\t") {
		return "", errors.New("Invalid pairing token")
	}
	if err := privateDirectory(root); err != nil {
		return "", err
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || !privatePath(root, info) {
		return "", errors.New("Dayguild profile directory must be private")
	}
	dir, err := os.MkdirTemp(root, "pair-")
	if err != nil {
		return "", err
	}
	id := filepath.Base(dir)
	for name, value := range map[string]string{"token": token, "origin": origin} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
			return "", err
		}
	}
	return id, writePrivate(filepath.Join(root, "current"), []byte(id))
}

func writePrivate(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".dayguild-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func load(root, id string) (codex.Worker, error) {
	var w codex.Worker
	if id == "" {
		data, err := os.ReadFile(filepath.Join(root, "current"))
		if err != nil {
			return w, errors.New("No current pairing. Run " + workerCommand + " connect first")
		}
		id = string(data)
	}
	if !profileID.MatchString(id) {
		return w, usage
	}
	dir := filepath.Join(root, id)
	for _, path := range []string{root, dir, filepath.Join(dir, "origin"), filepath.Join(dir, "token")} {
		st, err := os.Lstat(path)
		if err != nil || st.Mode()&os.ModeSymlink != 0 || !privatePath(path, st) {
			return w, errors.New("Missing or insecure worker profile")
		}
	}
	origin, err := os.ReadFile(filepath.Join(dir, "origin"))
	if err != nil {
		return w, err
	}
	token, err := os.ReadFile(filepath.Join(dir, "token"))
	if err != nil {
		return w, err
	}
	return codex.Worker{URL: string(origin), Token: string(token), Mode: "byos", State: filepath.Join(dir, "state")}, nil
}

func interactive(ctx context.Context, args []string) (codex.Worker, error) {
	var empty codex.Worker
	root, err := profileRoot()
	if err != nil {
		return empty, err
	}

	id := ""
	switch {
	case len(args) == 2 && args[0] == "pair":
		u, err := url.Parse(args[1])
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" {
			return empty, usage
		}
		if _, err := executable(); err != nil {
			return empty, errors.New("Install the Codex CLI before pairing")
		}
		fmt.Printf("Pair a personal Codex worker with https://%s?\n", u.Host)
		fmt.Println("Only continue for your own account on a machine you control. Dayguild can queue work using your ChatGPT allowance while this worker runs. Agents use the apps, MCP servers, plugins and skills in your matching Codex profile by default. Enabled hooks trusted by Codex can run automatically during background assignments. Use tools paired to limit agents to the Connect profile. Task data and prompts go to OpenAI. Dayguild receives replies and temporary login codes. This machine retains the pairing secret, login and threads. Pairing starts a service that stays running after logout and reboot. Use autostart disable to stop it and revoke access in Dayguild.")
		fmt.Print("Type yes to consent: ")
		answer, err := readLine(ctx, os.Stdin)
		if err != nil || answer != "yes" {
			return empty, errors.New("Pairing cancelled")
		}
		token, err := pairingToken(ctx)
		if err != nil {
			return empty, err
		}
		id, err = store(root, "https://"+u.Host, token)
		if err != nil {
			return empty, err
		}
		fmt.Printf("Saved private profile %s. Return to Dayguild to finish Codex sign-in. Restart with %s resume %s.\n", id, workerCommand, id)
	case len(args) <= 2 && args[0] == "resume":
		if len(args) == 2 {
			id = args[1]
		}
	default:
		return empty, usage
	}
	return load(root, id)
}
