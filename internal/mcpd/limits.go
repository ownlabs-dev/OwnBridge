package mcpd

// From ownmail internal/mail/mcpd/limits.go (67b3447), adapted: counted
// per access and per account of a space instead of per app password and
// mailbox; tool calls run at most Concurrent at once per account.

import (
	"net"
	"net/http"
	"sync"
	"time"
)

// Limits of the endpoint (docs/Architecture.md, "Limits").
const (
	// AccessLimit requests per access and AccountLimit per account in
	// Window.
	AccessLimit  = 600
	AccountLimit = 1200
	Window       = 5 * time.Minute
	// Concurrent tool calls per account.
	Concurrent = 4
	// MaxInFlight requests are served at once on the MCP endpoints, at
	// most MaxInFlightPerIP of them from one client address; both are
	// counted before authentication.
	MaxInFlight      = 64
	MaxInFlightPerIP = 8
	// maxEntries bounds the table; a new key beyond it is refused until
	// old windows expire (fail closed).
	maxEntries = 100_000
)

type window struct {
	start time.Time
	n     int
}

// limiter counts requests in fixed windows and tool calls in flight.
type limiter struct {
	now func() time.Time
	max int
	// accessLimit and accountLimit are AccessLimit and AccountLimit
	// unless tests lower them.
	accessLimit, accountLimit int

	mu     sync.Mutex
	counts map[string]*window // "a:" access, "m:" account
	tools  map[string]int     // tool calls running, by account
	swept  time.Time
}

func newLimiter(now func() time.Time) *limiter {
	return &limiter{now: now, max: maxEntries, accessLimit: AccessLimit, accountLimit: AccountLimit,
		counts: map[string]*window{}, tools: map[string]int{}}
}

// acquire counts a request of access and, when it is a tool call on an
// account (account != ""), against that account too and takes one of the
// account's slots for running it. ok false: over a limit; retry is when to
// try again. release must be called once the request is done (only when
// ok).
func (l *limiter) acquire(access, account string) (release func(), retry time.Duration, ok bool) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweepLocked(now)
	type key struct {
		key   string
		limit int
	}
	keys := []key{{"a:" + access, l.accessLimit}}
	if account != "" {
		keys = append(keys, key{"m:" + account, l.accountLimit})
	}
	for _, k := range keys {
		w := l.counts[k.key]
		if w != nil && now.Sub(w.start) < Window && w.n >= k.limit {
			return nil, w.start.Add(Window).Sub(now), false
		}
		if w == nil && len(l.counts) >= l.max {
			return nil, Window, false
		}
	}
	if account != "" && l.tools[account] >= Concurrent {
		return nil, time.Second, false
	}
	for _, k := range keys {
		w := l.counts[k.key]
		if w == nil || now.Sub(w.start) >= Window {
			w = &window{start: now}
			l.counts[k.key] = w
		}
		w.n++
	}
	if account == "" {
		return func() {}, 0, true
	}
	l.tools[account]++
	done := false
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if done {
			return
		}
		done = true
		if l.tools[account]--; l.tools[account] <= 0 {
			delete(l.tools, account)
		}
	}, 0, true
}

// sweepLocked drops expired windows, at most once a minute.
func (l *limiter) sweepLocked(now time.Time) {
	if now.Sub(l.swept) < time.Minute {
		return
	}
	l.swept = now
	for k, w := range l.counts {
		if now.Sub(w.start) >= Window {
			delete(l.counts, k)
		}
	}
}

// inFlight counts the requests being served, overall and per client
// address.
type inFlight struct {
	max, maxPerIP int

	mu    sync.Mutex
	total int
	perIP map[string]int
}

func newInFlight(max, maxPerIP int) *inFlight {
	return &inFlight{max: max, maxPerIP: maxPerIP, perIP: map[string]int{}}
}

// acquire takes a place for a request from ip; ok false when there is
// none. done gives it back.
func (f *inFlight) acquire(ip string) (done func(), ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.total >= f.max || f.perIP[ip] >= f.maxPerIP {
		return nil, false
	}
	f.total++
	f.perIP[ip]++
	var once sync.Once
	return func() {
		once.Do(func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.total--
			if f.perIP[ip]--; f.perIP[ip] <= 0 {
				delete(f.perIP, ip)
			}
		})
	}, true
}

// peerIP is the address of a request's direct peer.
func peerIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
