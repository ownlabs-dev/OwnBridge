package imap

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

// Pool defaults.
const (
	DefaultPoolSize = 2               // connections per account at most
	DefaultPoolIdle = 5 * time.Minute // an unused connection is closed after this
)

// ErrPoolClosed: the pool was shut down.
var ErrPoolClosed = errors.New("the connection pool is closed")

// Pool keeps signed-in connections per account (key: the account id),
// only in memory. Providers limit parallel connections per account (often
// to 10–20 for all clients together), so at most Size are open per key;
// further callers wait.
type Pool struct {
	Dialer Dialer
	Size   int           // 0: DefaultPoolSize
	Idle   time.Duration // 0: DefaultPoolIdle

	mu      sync.Mutex
	entries map[string]*entry
	closed  bool
}

type entry struct {
	idle []*idleConn
	open int           // connections of this key, idle or in use (or being made)
	gen  int           // raised by Forget; connections of an older one are not reused
	wake chan struct{} // closed (and replaced) whenever a slot or connection frees
}

type idleConn struct {
	conn  *Conn
	gen   int
	timer *time.Timer
}

// NewPool returns a pool that connects with d.
func NewPool(d Dialer) *Pool { return &Pool{Dialer: d} }

func (p *Pool) size() int {
	if p.Size > 0 {
		return p.Size
	}
	return DefaultPoolSize
}

func (p *Pool) idleTime() time.Duration {
	if p.Idle > 0 {
		return p.Idle
	}
	return DefaultPoolIdle
}

func (p *Pool) entry(key string) *entry {
	if p.entries == nil {
		p.entries = make(map[string]*entry)
	}
	e := p.entries[key]
	if e == nil {
		e = &entry{wake: make(chan struct{})}
		p.entries[key] = e
	}
	return e
}

// signal wakes waiters of e; p.mu is held.
func (e *entry) signal() {
	close(e.wake)
	e.wake = make(chan struct{})
}

// drop removes e when nothing of it is left; p.mu is held.
func (p *Pool) drop(key string, e *entry) {
	if e.open == 0 && len(e.idle) == 0 && p.entries[key] == e {
		delete(p.entries, key)
	}
}

// Get returns a signed-in connection for key and the function to give it
// back: release(false) keeps it for the next caller, release(true) closes
// it (after a failed command or when Conn.TooMuch). release must be called
// exactly once. creds is called only when a new connection is made, so
// the password is opened only to sign in.
func (p *Pool) Get(ctx context.Context, key string, creds func(ctx context.Context) (remote.Creds, error)) (*Conn, func(broken bool), error) {
	for {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return nil, nil, ErrPoolClosed
		}
		e := p.entry(key)
		for len(e.idle) > 0 {
			ic := e.idle[len(e.idle)-1]
			e.idle = e.idle[:len(e.idle)-1]
			ic.timer.Stop()
			if ic.conn.Closed() || ic.conn.TooMuch() {
				e.open--
				ic.conn.abort()
				continue
			}
			p.mu.Unlock()
			return ic.conn, p.releaser(key, e, ic.conn, ic.gen), nil
		}
		if e.open < p.size() {
			e.open++
			gen := e.gen
			p.mu.Unlock()
			conn, err := p.connect(ctx, creds)
			if err != nil {
				p.mu.Lock()
				e.open--
				e.signal()
				p.drop(key, e)
				p.mu.Unlock()
				return nil, nil, err
			}
			return conn, p.releaser(key, e, conn, gen), nil
		}
		wake := e.wake
		p.mu.Unlock()
		select {
		case <-wake:
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}
}

func (p *Pool) connect(ctx context.Context, creds func(ctx context.Context) (remote.Creds, error)) (*Conn, error) {
	c, err := creds(ctx)
	if err != nil {
		return nil, err
	}
	return p.Dialer.Connect(ctx, c)
}

func (p *Pool) releaser(key string, e *entry, conn *Conn, gen int) func(bool) {
	var once sync.Once
	return func(broken bool) {
		once.Do(func() { p.release(key, e, conn, gen, broken) })
	}
}

func (p *Pool) release(key string, e *entry, conn *Conn, gen int, broken bool) {
	p.mu.Lock()
	if broken || p.closed || gen != e.gen || conn.Closed() || conn.TooMuch() {
		e.open--
		e.signal()
		p.drop(key, e)
		p.mu.Unlock()
		if broken || conn.TooMuch() {
			conn.abort()
		} else {
			go conn.Close()
		}
		return
	}
	ic := &idleConn{conn: conn, gen: gen}
	ic.timer = time.AfterFunc(p.idleTime(), func() { p.expire(key, e, ic) })
	e.idle = append(e.idle, ic)
	e.signal()
	p.mu.Unlock()
}

// expire closes a connection that stayed unused for the idle time.
func (p *Pool) expire(key string, e *entry, ic *idleConn) {
	p.mu.Lock()
	found := false
	for i, x := range e.idle {
		if x == ic {
			e.idle = append(e.idle[:i], e.idle[i+1:]...)
			found = true
			break
		}
	}
	if found {
		e.open--
		e.signal()
		p.drop(key, e)
	}
	p.mu.Unlock()
	if found {
		ic.conn.Close()
	}
}

// Forget closes the unused connections of key and makes the ones in use
// close when they are given back (after a password or server change, so
// nothing keeps working with the old settings).
func (p *Pool) Forget(key string) {
	p.mu.Lock()
	e := p.entries[key]
	if e == nil {
		p.mu.Unlock()
		return
	}
	e.gen++
	idle := e.idle
	e.idle = nil
	for _, ic := range idle {
		ic.timer.Stop()
		e.open--
	}
	e.signal()
	p.drop(key, e)
	p.mu.Unlock()
	for _, ic := range idle {
		go ic.conn.Close()
	}
}

// Close shuts the pool down: unused connections are closed now (LOGOUT
// in parallel, each waiting at most LogoutTimeout), the ones in use when
// given back; Get fails from now on.
func (p *Pool) Close() {
	p.mu.Lock()
	p.closed = true
	var idle []*idleConn
	for key, e := range p.entries {
		for _, ic := range e.idle {
			ic.timer.Stop()
			e.open--
		}
		idle = append(idle, e.idle...)
		e.idle = nil
		e.signal()
		p.drop(key, e)
	}
	p.mu.Unlock()
	var wg sync.WaitGroup
	for _, ic := range idle {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ic.conn.Close()
		}()
	}
	wg.Wait()
}
