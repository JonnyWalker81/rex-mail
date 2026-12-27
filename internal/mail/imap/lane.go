package imap

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"sync/atomic"
	"time"

	"github.com/emersion/go-imap/v2/imapclient"

	"rex-mail/internal/mail"
	"rex-mail/internal/stopwatch"
)

// lane is a connection for calls, which take turns on it. It is opened on first
// use and reopened after it drops.
type lane struct {
	turn    chan struct{} // held by the call using session
	session *session      // nil while disconnected
}

func newLane() *lane { return &lane{turn: make(chan struct{}, 1)} }

func (l *lane) drop() {
	if l.session != nil {
		l.session.client.Close()
		l.session = nil
	}
}

// stage tells what a call is waiting for, until end is called, and times it.
func (b *Backend) stage(ctx context.Context, format string, args ...any) (end func()) {
	what := fmt.Sprintf(format, args...)
	mail.Progress(ctx, what)
	return stopwatch.Start("%s: %s", b.account.Name, what)
}

// do runs op on the live main connection, one caller at a time. If the
// connection turns out to be dead, it reconnects and runs op once more.
func (b *Backend) do(ctx context.Context, op func(*imapclient.Client) error) error {
	return b.on(ctx, b.main, b.timing.silence, func(s *session) error { return op(s.client) })
}

// on runs op as do does, on the connection of a lane. The connection counts as
// dead when nothing comes over it for silence, 0 being no limit.
func (b *Backend) on(ctx context.Context, l *lane, silence time.Duration, op func(*session) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	defer context.AfterFunc(b.life, func() { cancel(errClosed) })()

	waited := b.stage(ctx, "an earlier request to this account")
	select {
	case l.turn <- struct{}{}:
		waited()
		defer func() { <-l.turn }()
	case <-ctx.Done():
		return fmt.Errorf("imap: %w", context.Cause(ctx))
	}
	if b.life.Err() != nil {
		return errClosed
	}
	// Going on would close a healthy connection to abandon the first command.
	if ctx.Err() != nil {
		return fmt.Errorf("imap: %w", context.Cause(ctx))
	}

	for retried := false; ; retried = true {
		if l.session == nil {
			s, err := b.connect(ctx, nil)
			switch {
			case err != nil && ctx.Err() != nil:
				return fmt.Errorf("imap: %w", context.Cause(ctx))
			case errors.Is(err, errSlow) && !retried:
				continue
			case err != nil:
				return err
			}
			l.session = s
		}
		conn := l.session.conn
		stop := context.AfterFunc(ctx, func() { conn.Close() })
		first := silence
		if time.Since(conn.lastHeard()) > b.timing.idle {
			// It may have died without a word, as after sleep. This has any live
			// one say something at once, whatever op asks.
			l.session.client.Noop()
			first = b.timing.wake
		}
		answered := conn.expect(first, silence)
		err := op(l.session)
		if silent := answered(); silent && lost(err) {
			err = fmt.Errorf("%s stopped answering", b.account.Host)
		}
		if !stop() || lost(err) {
			l.drop()
		}
		switch {
		case err == nil:
			return nil
		case ctx.Err() != nil:
			return fmt.Errorf("imap: %w", context.Cause(ctx))
		case !lost(err):
			return fmt.Errorf("imap: %w", err)
		case retried || errors.As(err, new(unrepeatable)):
			return fmt.Errorf("%w: %w", mail.ErrOffline, err)
		}
	}
}

// aside runs a call on the lane that holds up nothing the user waits for, or on
// the main one if the server allows no more connections.
func (b *Backend) aside(call func(*lane) error) error {
	err := call(b.counts)
	if errors.Is(err, errFull) && b.counts != b.main {
		return call(b.main)
	}
	return err
}

// heardConn is a connection that knows when something last came over it, and
// when something was last sent.
type heardConn struct {
	net.Conn
	heard, sent atomic.Int64 // in Unix nanoseconds
}

// unsent is how much of a long message the system may hold back, so that what
// Write has taken has gone out within a few seconds on a slow line.
const unsent = 256 << 10

func newHeardConn(conn net.Conn) *heardConn {
	if tcp, ok := conn.(*net.TCPConn); ok {
		tcp.SetWriteBuffer(unsent)
	}
	c := &heardConn{Conn: conn}
	c.heard.Store(time.Now().UnixNano())
	return c
}

func (c *heardConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.heard.Store(time.Now().UnixNano())
	}
	return n, err
}

// Write notes, bit by bit, that the server is taking what is sent: a dead
// connection stops doing so once its buffers are full.
func (c *heardConn) Write(p []byte) (written int, err error) {
	for bit := range slices.Chunk(p, 32<<10) {
		n, err := c.Conn.Write(bit)
		written += n
		if err != nil {
			return written, err
		}
		c.sent.Store(time.Now().UnixNano())
	}
	return written, nil
}

func (c *heardConn) lastHeard() time.Time { return time.Unix(0, c.heard.Load()) }
func (c *heardConn) lastSent() time.Time  { return time.Unix(0, c.sent.Load()) }

// expect closes the connection when nothing comes over it for silence, or for
// first to begin with, until answered is called. Then answered reports whether
// it did. 0 is no limit. While a long message is being sent the server has
// nothing to say, so the time counts from the last that went out.
func (c *heardConn) expect(first, silence time.Duration) (answered func() (silent bool)) {
	began, over, closed := time.Now(), make(chan struct{}), make(chan bool, 1)
	go func() {
		for {
			since, limit := began, first
			if heard := c.lastHeard(); heard.After(began) {
				since, limit = heard, silence
			}
			if sent := c.lastSent(); sent.After(since) {
				since = sent
			}
			var late <-chan time.Time
			if limit > 0 {
				late = time.After(time.Until(since.Add(limit)))
			}
			select {
			case <-over:
				closed <- false
				return
			case <-late:
				if c.lastHeard().After(since) || c.lastSent().After(since) {
					continue
				}
				c.Close()
				closed <- true
				return
			}
		}
	}()
	return func() bool {
		close(over)
		return <-closed
	}
}
