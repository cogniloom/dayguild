package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"time"

	"github.com/cogniloom/dayguild/internal/codex"
)

const productionOrigin = "https://app.dayguild.com"

var defaultOrigin = productionOrigin
var bundledDigest string
var errExpired = errors.New("Connection expired or already used. Reopen Dayguild Connect")
var errLink = errors.New("Dayguild could not link this device. Check the site address and try again")
var linkID = regexp.MustCompile("^[0-9a-f]{32}$")
var linkSecret = regexp.MustCompile("^[0-9a-f]{64}$")
var linkCode = regexp.MustCompile("^[0-9]{8}$")

func executable() (string, error) {
	if bundledDigest == "" {
		return findCodex()
	}
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	self, err = filepath.EvalSymlinks(self)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(self)
	if runtime.GOOS == "windows" {
		dir = filepath.Join(dir, "engine", "bin")
	}
	return bundledExecutable(dir, bundledDigest)
}

func bundledExecutable(dir, digest string) (string, error) {
	path := filepath.Join(dir, codexName)
	f, err := os.Open(path)
	if err != nil {
		return "", errors.New("Keep the bundled Codex executable beside Dayguild Connect")
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil || fmt.Sprintf("%x", h.Sum(nil)) != digest {
		return "", errors.New("Bundled Codex failed its integrity check. Reinstall Dayguild Connect")
	}
	return path, nil
}

type linker struct {
	client  *http.Client
	display func(string, string)
	delay   time.Duration
}

func newLinker(headless bool) linker {
	return linker{client: &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, delay: 3 * time.Second, display: func(link, code string) {
		fmt.Println("Open", link)
		fmt.Println("Only approve your own connection if this code matches:", code)
		if !headless {
			go openBrowser(link)
			go dialog("Compare this code in your browser before approving your own connection.\n\n" + code + "\n\n" + link)
		}
	}}
}

func (l linker) post(ctx context.Context, address, secret string, params any, dst any) (bool, error) {
	body, _ := json.Marshal(params)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return false, errLink
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	res, err := l.client.Do(req)
	if err != nil {
		return false, nil
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == 410:
		return false, errExpired
	case res.StatusCode == 204 || res.StatusCode == 429 || res.StatusCode >= 500:
		return false, nil
	case res.StatusCode != 200:
		return false, errLink
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 32768))
	if err != nil {
		return false, nil
	}
	if len(data) >= 32768 || json.Unmarshal(data, dst) != nil {
		return false, errLink
	}
	return true, nil
}

func (l linker) connect(ctx context.Context, root, origin string) (codex.Worker, error) {
	var empty codex.Worker
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" {
		return empty, usage
	}
	origin = "https://" + u.Host
	var start struct {
		ID, Secret, Code string
		ExpiresIn        int
	}
	delay := l.delay
	for {
		ok, err := l.post(ctx, origin+"/guild/link/start", "", struct{}{}, &start)
		if err != nil {
			return empty, err
		}
		if ok {
			break
		}
		fmt.Fprintln(os.Stderr, "Waiting for Dayguild. Retrying when the network is available.")
		select {
		case <-ctx.Done():
			return empty, ctx.Err()
		case <-time.After(delay):
		}
		delay = min(delay*2, 30*time.Second)
	}
	if !linkID.MatchString(start.ID) || !linkSecret.MatchString(start.Secret) || !linkCode.MatchString(start.Code) || start.ExpiresIn != 600 {
		return empty, errLink
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(start.ExpiresIn)*time.Second)
	defer cancel()
	l.display(origin+"/#connect="+start.ID, start.Code)
	for {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.Canceled) {
				return empty, ctx.Err()
			}
			return empty, errExpired
		case <-time.After(l.delay):
		}
		var result struct{ Token string }
		ok, err := l.post(ctx, origin+"/guild/link/poll", start.Secret, map[string]string{"id": start.ID}, &result)
		if err != nil {
			return empty, err
		}
		if !ok {
			continue
		}
		id, err := store(root, origin, result.Token)
		if err != nil {
			return empty, err
		}
		fmt.Printf("Dayguild linked. Return to Dayguild for your temporary device code and approve it at OpenAI. Restart with %s resume.\n", workerCommand)
		return load(root, id)
	}
}
