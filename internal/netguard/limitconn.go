package netguard

import (
	"errors"
	"net"
	"sync"
	"time"
)

// From ownmail internal/mail/transfer/remote.go (67b3447), adapted:
// exported, the budget is set by the creator, and an idle time of 0 means
// no deadline.

// ErrTooMuch: the other server sent more than the current step allows.
var ErrTooMuch = errors.New("the other server sent more data than expected")

// LimitConn is a connection to a remote server: every read and write gets
// an idle deadline (so a server that stops answering cannot hold a
// connection forever), and reads stop with ErrTooMuch once the budget of
// the current step (Allow) is used up (so a server cannot make OwnBridge
// hold an endless response in memory; the protocol libraries keep single
// responses whole).
type LimitConn struct {
	net.Conn
	idle time.Duration

	mu       sync.Mutex
	left     int64 // bytes the server may still send; < 0: no limit
	exceeded bool
}

// NewLimitConn wraps c with a budget of budget bytes (< 0: no limit) and
// an idle timeout (0: none).
func NewLimitConn(c net.Conn, budget int64, idle time.Duration) *LimitConn {
	return &LimitConn{Conn: c, idle: idle, left: budget}
}

// Allow starts a step in which the server may send n more bytes (n < 0:
// no limit). It replaces what was left of the previous step.
func (c *LimitConn) Allow(n int64) {
	c.mu.Lock()
	c.left = n
	c.mu.Unlock()
}

// TooMuch tells whether a read stopped because the budget was used up.
func (c *LimitConn) TooMuch() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.exceeded
}

func (c *LimitConn) Read(b []byte) (int, error) {
	c.mu.Lock()
	left := c.left
	if left == 0 {
		c.exceeded = true
		c.mu.Unlock()
		return 0, ErrTooMuch
	}
	c.mu.Unlock()
	if left > 0 && int64(len(b)) > left {
		b = b[:left]
	}
	if c.idle > 0 {
		if err := c.Conn.SetReadDeadline(time.Now().Add(c.idle)); err != nil {
			return 0, err
		}
	}
	n, err := c.Conn.Read(b)
	c.mu.Lock()
	if c.left > 0 {
		c.left = max(c.left-int64(n), 0)
	}
	c.mu.Unlock()
	return n, err
}

func (c *LimitConn) Write(b []byte) (int, error) {
	if c.idle > 0 {
		if err := c.Conn.SetWriteDeadline(time.Now().Add(c.idle)); err != nil {
			return 0, err
		}
	}
	return c.Conn.Write(b)
}
