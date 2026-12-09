package mcpd

// From ownmail internal/mail/mcpd/limits.go (67b3447), adapted: counted
// per access and per account of a space instead of per app password and
// mailbox; tool calls run at most Concurrent at once per account.

import (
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
