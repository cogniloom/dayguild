// Package agents provides bounded remote provider execution.
package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Config struct{ Kind, Endpoint, Model, Token string }
type Request struct {
	RunID, AttemptID, Instructions, Input string
	// Progress receives bounded untrusted provider status, never executable commands.
	// Returning an error stops polling and requests advertised remote cancellation.
	Progress func(string) error `json:"-"`
}

// CostMicros is -1 when the provider does not report monetary cost.
type Result struct {
	Output     string `json:"output"`
	CostMicros int64  `json:"costMicros"`
}

const maxBody = 5 << 20

// Apply the same default to interactive and scheduled runs. Keep the approved
// input byte-for-byte intact and avoid provider-specific generation settings.
const outputDefault = "Be concise. Preserve requested detail and format."

// Execute performs one request without retries. A transport failure after dispatch
// may be uncertain; callers must not blindly resend it. Tool calls are never run.
func Execute(ctx context.Context, cfg Config, req Request) (Result, error) {
	if req.Instructions == "" {
		req.Instructions = outputDefault
	} else {
		req.Instructions = outputDefault + "\n" + req.Instructions
	}
	switch cfg.Kind {
	case "openai":
		return executeOpenAI(ctx, cfg, req)
	case "http":
		return executeHTTP(ctx, cfg, req)
	default:
		return Result{}, errors.New("unsupported agent adapter")
	}
}
func post(ctx context.Context, cfg Config, payload any, dst any) error {
	_, err := postStatus(ctx, cfg, payload, dst)
	return err
}
func postStatus(ctx context.Context, cfg Config, payload any, dst any) (int, error) {
	u, err := url.Parse(cfg.Endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return 0, errors.New("invalid provider endpoint")
	}
	loopback := u.Hostname() == "localhost" || (net.ParseIP(u.Hostname()) != nil && net.ParseIP(u.Hostname()).IsLoopback())
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
		return 0, errors.New("provider endpoint requires HTTPS")
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	if len(body) > maxBody {
		return 0, errors.New("provider request too large")
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	tr := &http.Transport{Proxy: nil, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		for _, ip := range ips {
			if !loopback && (ip.IP.IsPrivate() || ip.IP.IsLoopback() || ip.IP.IsLinkLocalUnicast() || ip.IP.IsLinkLocalMulticast() || ip.IP.IsUnspecified() || ip.IP.IsMulticast()) {
				return nil, errors.New("provider address is not public")
			}
		}
		if len(ips) == 0 {
			return nil, errors.New("provider has no address")
		}
		return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
	}, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 30 * time.Second}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("provider redirects disabled") }}
	r, err := http.NewRequestWithContext(ctx, "POST", u.String(), bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	r.Header.Set("Content-Type", "application/json")
	if cfg.Token != "" {
		r.Header.Set("Authorization", "Bearer "+cfg.Token)
	}
	resp, err := client.Do(r)
	if err != nil {
		return 0, errors.New("provider request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("provider HTTP status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return 0, errors.New("provider response read failed")
	}
	if len(data) > maxBody {
		return 0, errors.New("provider response too large")
	}
	if strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		return 0, errors.New("streaming provider responses unsupported")
	}
	if err = json.Unmarshal(data, dst); err != nil {
		return 0, errors.New("invalid provider JSON response")
	}
	return resp.StatusCode, nil
}
