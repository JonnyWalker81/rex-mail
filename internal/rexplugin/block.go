package rexplugin

import (
	"encoding/json"
	"io"
	"net"
	"sync"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"rex-mail/internal/term"
)

// App is what one block shows and does. The plugin calls all its methods from
// one goroutine, so an app needs no locks.
type App interface {
	// Resize gives the terminal's size. It comes first on each new terminal
	// stream and after each change, and the terminal's content is then unknown.
	Resize(Size)
	// Input is what the user or the terminal did, as term.Decoder tells it.
	Input(tea.Msg)
	// Render returns the bytes to write to the terminal, or nil. It is called
	// after Resize, Input and posted functions, while a terminal is attached.
	Render() []byte
	// Shown says that the terminal has been sent all that Render returned. It is
	// not called for a frame that could not be written.
	Shown()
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

	// Used by run only.
	conn  net.Conn     // the attached terminal, or nil
	input term.Decoder // of what conn sends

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

// run is the block's life: a Bubble Tea program whose model is the block. The
// block reads its own input and writes its own frames. Bubble Tea's reader takes
// half of a key's sequence for keys, and its renderer takes one cell for
// characters that Rex gives two.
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
	program := tea.NewProgram(b, tea.WithInput(nil), tea.WithoutRenderer(), tea.WithOutput(io.Discard),
		tea.WithEnvironment([]string{}), tea.WithColorProfile(colorprofile.TrueColor),
		tea.WithoutSignalHandler(),
		tea.WithoutCatchPanics()) // the plugin ends, and Rex starts it again
	if _, err := program.Run(); err != nil {
		b.session.Log.Printf("block %s: %v", b.id, err)
	}
}

// turn is the message that there is work in the queue.
type turn struct{}

// Init is part of tea.Model.
func (b *block) Init() tea.Cmd { return b.next }

// next waits for the next turn, or for the end.
func (b *block) next() tea.Msg {
	select {
	case <-b.stop:
		return tea.Quit()
	case <-b.wake:
		return turn{}
	}
}

// Update does all that is queued, and then draws one frame for it.
func (b *block) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(turn); !ok {
		return b, nil
	}
	b.mu.Lock()
	queue := b.queue
	b.queue = nil
	b.mu.Unlock()
	for _, f := range queue {
		f()
	}
	b.flush()
	return b, b.next
}

// View is part of tea.Model. flush draws.
func (b *block) View() tea.View { return tea.View{} }

func (b *block) flush() {
	if b.conn == nil {
		return
	}
	if out := b.app.Render(); out != nil {
		if _, err := b.conn.Write(out); err != nil {
			b.session.Log.Printf("block %s: write terminal: %v", b.id, err)
			b.conn.Close() // ends serve, which detaches the block
			b.conn = nil
			return
		}
	}
	b.app.Shown()
}

// attach makes conn the block's terminal.
func (b *block) attach(conn net.Conn, size Size) {
	b.post(func() {
		// What the last stream left unfinished ends with it.
		b.conn, b.input = conn, term.Decoder{}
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
		func(input []byte) {
			deliver(func() {
				for _, msg := range b.input.Feed(input) {
					b.app.Input(msg)
				}
			})
		})
	deliver(func() { b.conn = nil })
	return err
}
