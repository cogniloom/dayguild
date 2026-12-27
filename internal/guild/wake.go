package guild

import (
	"net/http"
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
	listeners map[string]chan struct{}
}

func (h *wakeHub) listen(key string) (chan struct{}, func()) {
	h.Lock()
	defer h.Unlock()
	if h.listeners == nil {
		h.listeners = make(map[string]chan struct{})
	}
	if h.listeners[key] != nil {
		return nil, func() {}
	}
	ch := make(chan struct{}, 1)
	h.listeners[key] = ch
	return ch, func() { h.Lock(); delete(h.listeners, key); h.Unlock() }
}
func (h *wakeHub) signal(key string) {
	h.Lock()
	defer h.Unlock()
	select {
	case h.listeners[key] <- struct{}{}:
	default:
	}
}

func workerMCPOptions(r *http.Request) core.GuildClaimOptions {
	supported := func(name string) bool {
		return len(r.Header.Values(name)) == 1 && r.Header.Get(name) == "1"
	}
	return core.GuildClaimOptions{ChatMCP: supported("X-Dayguild-Chat-MCP"), AgentMCP: supported("X-Dayguild-Agent-MCP")}
}

func (s *Server) waitForWork(w http.ResponseWriter, r *http.Request, guild, id, token, mode string) {
	options := workerMCPOptions(r)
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
	wait := r.Header.Get("Prefer") == "wait=25"
	i, release, err := s.acquire(guild)
	if err != nil {
		fail(w, err)
		return
	}
	var wake chan struct{}
	if wait {
		if err = i.svc.VerifyGuildWorker(id, token, mode); err != nil {
			release()
			fail(w, err)
			return
		}
		var unsubscribe func()
		wake, unsubscribe = s.wake.listen(guild + "/" + id)
		if wake == nil {
			release()
			fail(w, busy())
			return
		}
		defer unsubscribe()
	}
	// Register before checking for work, so a concurrent commit cannot
	// fall between an empty claim and the start of the wait.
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
