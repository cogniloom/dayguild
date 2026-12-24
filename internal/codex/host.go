//go:build !windows

package codex

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Host runs in a dedicated container. The host token is used only to claim.
// Events authenticate with the short-lived per-job token returned by the gateway.
type Host struct {
	URL, Token string
	Slots      int
}

var errHost = errors.New("Invalid Dayguild host configuration")
var errClaim = errors.New("Rejected incompatible hosted claim")

func external(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" {
		return false
	}
	if ip.Is6() && !netip.MustParsePrefix("2000::/3").Contains(ip) {
		return false
	}
	for _, prefix := range []string{"100.64.0.0/10", "0.0.0.0/8", "192.0.0.0/24", "198.18.0.0/15", "240.0.0.0/4", "2002::/16", "2001::/32"} {
		if netip.MustParsePrefix(prefix).Contains(ip) {
			return false
		}
	}
	return true
}

func hostClient(origin string) (*http.Client, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || !strings.Contains(u.Hostname(), ".") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" || u.Port() != "" && u.Port() != "443" {
		return nil, errHost
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil && !external(ip) {
		return nil, errHost
	}
	transport := &http.Transport{
		IdleConnTimeout:     60 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil || !strings.EqualFold(host, u.Hostname()) || port != "443" {
				return nil, errHost
			}
			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil || len(ips) == 0 {
				return nil, errGateway
			}
			for _, ip := range ips {
				if !external(ip) {
					return nil, errHost
				}
			}
			for _, ip := range ips {
				dialer := net.Dialer{Timeout: 6 * time.Second}
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if err == nil {
					return conn, nil
				}
			}
			return nil, errGateway
		},
	}
	return &http.Client{Transport: transport, Timeout: 40 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}

func (w *Worker) hostJob(ctx context.Context, j Job, root string, uid uint32) (err error) {
	if j.Mode != "byok" || j.ID == "" || j.Lease == "" || j.WorkerToken == "" || j.WorkerToken == w.Token || j.ThreadID != "" || !slices.Contains([]string{"task", "chat", "login", "status", "disconnect", "discover"}, j.Kind) || j.APIKey == "" && j.Kind != "disconnect" {
		return errClaim
	}
	dir, err := os.MkdirTemp(root, "job-")
	if err != nil {
		return errHost
	}
	defer func() {
		if os.RemoveAll(dir) != nil {
			err = errHost
		}
	}()
	for _, part := range []string{"work", "codex", "scratch"} {
		name := filepath.Join(dir, part)
		if os.Mkdir(name, 0700) != nil || uid != 0 && os.Chown(name, int(uid), int(uid)) != nil {
			return errHost
		}
	}
	if uid != 0 && os.Chown(dir, int(uid), int(uid)) != nil {
		return errHost
	}
	worker := Worker{Mode: "byok", URL: w.URL, Token: j.WorkerToken, Executable: w.Executable, State: dir, uid: uid, client: w.client}
	j.WorkerToken = ""
	worker.handle(ctx, j)
	return nil
}

func (h Host) Serve(parent context.Context) error {
	if os.Geteuid() != 0 || h.Slots < 1 || h.Slots > 4 || h.Token == "" {
		return errHost
	}
	client, err := hostClient(h.URL)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	exe, err := exec.LookPath("codex")
	if err != nil || !filepath.IsAbs(exe) {
		return errHost
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	var wg sync.WaitGroup
	fatal := make(chan error, h.Slots)
	for i := 0; i < h.Slots; i++ {
		wg.Add(1)
		go func(uid uint32) {
			defer wg.Done()
			w := Worker{URL: strings.TrimSuffix(h.URL, "/"), Token: h.Token, Executable: exe, client: client}
			delay := time.Second
			for ctx.Err() == nil {
				var j Job
				err := w.post(ctx, "host/claim", object{}, &j)
				if err == nil && j.ID != "" {
					err = w.hostJob(ctx, j, "/run/dayguild", uid)
					if err == nil {
						delay = time.Second
						continue
					}
				}
				if err == errLease || err == errHost {
					fatal <- err
					cancel()
					return
				}
				if err != nil {
					log.Print("Hosted claim unavailable or incompatible")
					delay = min(delay*2, 30*time.Second)
				} else {
					delay = time.Second
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(delay):
				}
			}
		}(uint32(21000 + i))
	}
	wg.Wait()
	select {
	case err := <-fatal:
		return err
	default:
		return nil
	}
}
