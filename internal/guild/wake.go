package guild

import (
	"log"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/cogniloom/dayguild/internal/codex"
	"github.com/cogniloom/dayguild/internal/core"
)

// Never hold a database, transaction, or API request slot while the user
// waits. Each listener belongs to a verified Guild/member pairing.
type wakeHub struct {
	sync.Mutex
	listeners map[string]map[int]chan struct{}
}

func (h *wakeHub) listen(key string, slot int) (chan struct{}, func()) {
	h.Lock()
	defer h.Unlock()
	if h.listeners == nil {
		h.listeners = make(map[string]map[int]chan struct{})
	}
	if h.listeners[key] == nil {
		h.listeners[key] = make(map[int]chan struct{})
	}
	if h.listeners[key][slot] != nil {
		return nil, func() {}
	}
	ch := make(chan struct{}, 1)
	h.listeners[key][slot] = ch
	return ch, func() {
		h.Lock()
		delete(h.listeners[key], slot)
		if len(h.listeners[key]) == 0 {
			delete(h.listeners, key)
		}
		h.Unlock()
	}
}
func (h *wakeHub) signal(key string) {
	h.Lock()
	defer h.Unlock()
	for _, ch := range h.listeners[key] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

var installationID = regexp.MustCompile(`^[a-f0-9]{32}$`)
var connectPlatform = regexp.MustCompile(`^[a-z0-9]{1,12}-[a-z0-9]{1,12}$`)

func claimInstallation(h http.Header) core.GuildInstallation {
	var report core.GuildInstallation
	if ids := h.Values("X-Dayguild-Installation"); len(ids) == 1 && installationID.MatchString(ids[0]) {
		report.ID = ids[0]
		if versions := h.Values("X-Dayguild-Connect-Version"); len(versions) == 1 && validConnectVersion(versions[0]) {
			report.Version = versions[0]
		}
		if platforms := h.Values("X-Dayguild-Platform"); len(platforms) == 1 && connectPlatform.MatchString(platforms[0]) {
			report.Platform = platforms[0]
		}
	}
	return report
}

func workerMCPOptions(r *http.Request) core.GuildClaimOptions {
	supported := func(name string) bool {
		return len(r.Header.Values(name)) == 1 && r.Header.Get(name) == "1"
	}
	return core.GuildClaimOptions{ChatMCP: supported("X-Dayguild-Chat-MCP"), AgentMCP: supported("X-Dayguild-Agent-MCP")}
}

func claimOptions(r *http.Request, mode string) core.GuildClaimOptions {
	options := workerMCPOptions(r)
	if mode == "byos" {
		options.Installation = claimInstallation(r.Header)
		if versions := r.Header.Values("X-Dayguild-Codex-Version"); options.Installation.ID != "" && len(versions) == 1 && validConnectVersion(versions[0]) {
			options.CodexVersion = versions[0]
		}
	}
	if mode == "byos" && len(r.Header.Values("X-Dayguild-Parallelism")) == 1 {
		value := r.Header.Get("X-Dayguild-Parallelism")
		if n, err := strconv.Atoi(value); err == nil && n >= 1 && n <= codex.MaxParallelism && value == strconv.Itoa(n) {
			options.Parallelism = n
			options.Autonomy = len(r.Header.Values("X-Dayguild-Autonomy")) == 1 && r.Header.Get("X-Dayguild-Autonomy") == "1"
			if options.Autonomy && len(r.Header.Values("X-Dayguild-Recovery")) == 1 {
				options.Recovery = r.Header.Get("X-Dayguild-Recovery")
			}
		}
	}
	options.Workspaces = options.Parallelism > 0 && len(r.Header.Values("X-Dayguild-Workspaces")) == 1 && r.Header.Get("X-Dayguild-Workspaces") == "1"
	options.Isolation = options.Workspaces && len(r.Header.Values("X-Dayguild-Isolation")) == 1 && r.Header.Get("X-Dayguild-Isolation") == "1"
	if values := r.Header.Values("X-Dayguild-Checkout-Correction"); options.Isolation && options.Autonomy && options.Recovery == "ready" && options.Installation.ID != "" && len(values) == 1 && values[0] == "1" {
		options.CheckoutCorrection = true
	}
	if values := r.Header.Values("X-Dayguild-Checkout-Proofs"); options.Isolation && options.Autonomy && len(values) == 1 && len(values[0]) < 32*193 {
		options.CheckoutProofs = values[0]
	}
	return options
}

func (s *Server) waitForWork(w http.ResponseWriter, r *http.Request, guild, id, token, mode string) {
	options := claimOptions(r, mode)
	wait := r.Header.Get("Prefer") == "wait=25"
	i, release, err := s.acquire(guild)
	if err != nil {
		fail(w, err)
		return
	}
	var wake chan struct{}
	if wait {
		slot, err := i.svc.GuildWorkerSlot(id, token, mode)
		if err != nil {
			release()
			fail(w, err)
			return
		}
		var unsubscribe func()
		wake, unsubscribe = s.wake.listen(guild+"/"+id, slot)
		if wake == nil {
			if options.Installation.ID != "" {
				err = i.svc.ObserveGuildHost(id, token, options.Installation)
			}
			release()
			if err != nil {
				fail(w, err)
				return
			}
			fail(w, busy())
			return
		}
		defer unsubscribe()
	}
	// Register before checking for work, so a concurrent commit cannot
	// fall between an empty claim and the start of the wait.
	if s.coordination != nil && mode == "byos" {
		if err := i.svc.ApplyCoordinationRollout(s.coordination, id, token, options); err != nil {
			// A stale rollout must not interrupt normal worker claims.
			log.Print("Dayguild coordination rollout declined. Check assignment versions and owner settings.")
		}
	}
	job, err := i.svc.GuildClaimWithOptions(id, token, mode, options)
	release()
	if err != nil {
		fail(w, err)
		return
	}
	if job == nil && wait {
		timer := time.NewTimer(25 * time.Second)
		defer timer.Stop()
		select {
		case <-s.ctx.Done():
			return
		case <-r.Context().Done():
			return
		case <-timer.C:
		case <-wake:
			if r.Context().Err() != nil {
				return
			}
			i, done, e := s.acquire(guild)
			if e != nil {
				fail(w, e)
				return
			}
			job, err = i.svc.GuildClaimWithOptions(id, token, mode, options)
			done()
			if err != nil {
				fail(w, err)
				return
			}
		}
	}
	if job == nil {
		output(w, 204, nil)
		return
	}
	output(w, 200, job)
}
