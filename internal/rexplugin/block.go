package rexplugin

import (
	"encoding/json"
	"net"
	"sync"
)

// App is what one block shows and does. The plugin calls all its methods from
// one goroutine, so an app needs no locks.
type App interface {
	// Resize gives the terminal's size. It comes first on each new terminal
	// stream and after each change, and the terminal's content is then unknown.
	Resize(Size)
	// Input is bytes that the terminal sent. A sequence may be split between
	// two calls.
	Input([]byte)
	// Render returns the bytes to write to the terminal, or nil. It is called
	// after Resize, Input and posted functions, while a terminal is attached.
	Render() []byte
	// Close is the last call.
	Close()
}

// Caller is an App whose flavor lists methods. Call runs on the app's
// goroutine, and result is encoded as a JSON object.
type Caller interface {
	Call(method string, args json.RawMessage) (result any, err error)
}

// Discarder is an App that keeps something for its block. Discard is called
// before Close when the block is gone for good, and not when the plugin stops.
type Discarder interface {
	Discard()
}

// BlockInfo is what an app learns about its block.
type BlockInfo struct {
	ID        string
	SessionID string // of the session that held it when it was created
	Flavor    string // short name, without the creator
	// Settings is what the configuration gave the plugin and Options what the
	// block was created with. Either is nil when there was none.
	Settings, Options json.RawMessage
	// Restored says that the block existed before, in this plugin or an earlier
	// run of it.
	Restored bool
	// StateDir outlasts the server and the plugin. ScratchDir does not. Either
	// is "" if the host named none.
	StateDir, ScratchDir string
	// Post runs f on the app's goroutine and then renders. It is safe from any
	// goroutine and never blocks. After Close, f does not run.
	Post func(f func())
}

// block runs one app. Everything that touches the app goes through its queue.
type block struct {
	session *session
	id      string
	app     App
	conn    net.Conn // the attached terminal, or nil; used by run only

	mu      sync.Mutex
	queue   []func()
	discard bool          // the host closed the block
	wake    chan struct{} // holds a signal while the queue may have work
	stop    chan struct{}
}

func (s *session) startBlock(m BlockCreate) *block {
	b := &block{session: s, id: m.BlockID, wake: make(chan struct{}, 1), stop: make(chan struct{})}
	b.app = s.NewBlock(BlockInfo{ID: m.BlockID, SessionID: m.SessionID, Flavor: m.Flavor, Settings: s.settings, Options: m.Options, Post: b.post,
		Restored: m.Type == "block.restore", StateDir: s.stateDir, ScratchDir: s.scratchDir})
	s.running.Go(b.run)
	return b
}

func (b *block) post(f func()) {
	b.mu.Lock()
	b.queue = append(b.queue, f)
	b.mu.Unlock()
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

func (b *block) run() {
	defer func() {
		b.mu.Lock()
		discard := b.discard
		b.mu.Unlock()
		if d, ok := b.app.(Discarder); ok && discard {
			d.Discard()
		}
		b.app.Close()
	}()
	for {
		select {
		case <-b.stop:
			return
		case <-b.wake:
		}
		b.mu.Lock()
		queue := b.queue
		b.queue = nil
		b.mu.Unlock()
		for _, f := range queue {
			f()
		}
		b.flush()
	}
}

func (b *block) flush() {
	if b.conn == nil {
		return
	}
	out := b.app.Render()
	if out == nil {
		return
	}
	if _, err := b.conn.Write(out); err != nil {
		b.session.Log.Printf("block %s: write terminal: %v", b.id, err)
		b.conn.Close() // ends serve, which detaches the block
		b.conn = nil
	}
}

// attach makes conn the block's terminal.
func (b *block) attach(conn net.Conn, size Size) {
	b.post(func() {
		b.conn = conn
		b.app.Resize(size)
	})
}

// serve passes conn's frames to the app until the stream ends. Frames of a
// stream that the block has left are dropped.
func (b *block) serve(conn net.Conn) error {
	deliver := func(f func()) {
		b.post(func() {
			if b.conn == conn {
				f()
			}
		})
	}
	err := readFrames(conn,
		func(size Size) { deliver(func() { b.app.Resize(size) }) },
		func(input []byte) { deliver(func() { b.app.Input(input) }) })
	deliver(func() { b.conn = nil })
	return err
}
