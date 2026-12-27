package rexplugin

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"sync"
)

// Plugin is a block plugin whose blocks each show a terminal.
type Plugin struct {
	Version  string
	Creators []Creator
	// NewBlock returns the app of a block that the host has just created.
	NewBlock func(BlockInfo) App
	Log      *log.Logger
}

// blockState is where a block is in its life. A closed block has no state,
// because it leaves the table.
type blockState interface{ blockState() }

// created is a block with no terminal stream.
type created struct{ block *block }

// attached is a block whose terminal stream is being served.
type attached struct {
	block    *block
	streamID uint64
	conn     net.Conn
}

func (created) blockState()  {}
func (attached) blockState() {}

// session is one run of the control loop. Only that loop touches it.
type session struct {
	*Plugin
	out                  io.Writer
	endpoint             string
	settings             json.RawMessage
	stateDir, scratchDir string
	blocks               map[string]blockState
	ended                chan streamEnd
	answers              chan reply // of the block calls
	done                 chan struct{}
	running              sync.WaitGroup // the blocks' goroutines
}

// streamEnd names a stream that stopped on its own.
type streamEnd struct {
	blockID string
	conn    net.Conn
	err     error
}

// Run speaks the control protocol until the host says shutdown or closes in.
func (p *Plugin) Run(in io.Reader, out io.Writer) error {
	s := &session{
		Plugin:  p,
		out:     out,
		blocks:  map[string]blockState{},
		ended:   make(chan streamEnd),
		answers: make(chan reply),
		done:    make(chan struct{}),
	}
	lines := make(chan []byte)
	readErr := make(chan error, 1)
	go func() {
		r := bufio.NewReader(in)
		for {
			line, err := r.ReadBytes('\n')
			if err != nil {
				readErr <- err
				return
			}
			select {
			case lines <- line:
			case <-s.done:
				return
			}
		}
	}()
	defer s.close()

	for {
		select {
		case line := <-lines:
			stop, err := s.handle(line)
			if stop || err != nil {
				return err
			}
		case end := <-s.ended:
			s.streamEnded(end)
		case answer := <-s.answers:
			if err := s.send(answer); err != nil {
				return err
			}
		case err := <-readErr:
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("read control pipe: %w", err)
		}
	}
}

// handle acts on one control line. An error means the control pipe is unusable.
func (s *session) handle(line []byte) (stop bool, err error) {
	msg, err := Decode(line)
	if err != nil {
		s.Log.Print(err)
		return false, nil
	}
	if _, isHello := msg.(Hello); !isHello && s.endpoint == "" {
		return false, fmt.Errorf("host sent %T before hello", msg)
	}
	switch m := msg.(type) {
	case Hello:
		s.endpoint, s.settings = m.DataEndpoint, m.Settings
		s.stateDir, s.scratchDir = m.StateDir, m.ScratchDir
		return false, s.send(welcome{Type: "welcome", APIRevision: APIRevision, Version: s.Version, Creators: s.Creators})
	case BlockCreate:
		if _, ok := s.blocks[m.BlockID]; ok {
			return false, s.fail(m.ID, codeConflict, "block exists already")
		}
		s.blocks[m.BlockID] = created{block: s.startBlock(m)}
		return false, s.succeed(m.ID)
	case TerminalOpen:
		return false, s.open(m)
	case DataCancel:
		if a, ok := s.blocks[m.BlockID].(attached); ok && a.streamID == m.StreamID {
			a.conn.Close()
			s.blocks[m.BlockID] = created{block: a.block}
		}
		return false, nil
	case BlockClose:
		// Closing a block that is gone succeeds, so a repeated close is harmless.
		s.discard(m.BlockID)
		s.stopBlock(m.BlockID)
		return false, s.succeed(m.ID)
	case BlockCall:
		var b *block
		switch state := s.blocks[m.BlockID].(type) {
		case created:
			b = state.block
		case attached:
			b = state.block
		default:
			return false, s.fail(m.ID, codeNotFound, "no such block")
		}
		caller, ok := b.app.(Caller)
		if !ok {
			return false, s.fail(m.ID, codeUnsupported, "the block has no methods")
		}
		b.post(func() {
			answer := reply{Type: "reply", ID: m.ID}
			if result, err := caller.Call(m.Method, m.Args); err != nil {
				answer.Error = &replyError{Code: codeInternal, Message: err.Error()}
			} else {
				answer.Result = result
			}
			select {
			case s.answers <- answer:
			case <-s.done:
			}
		})
		return false, nil
	case BlockSnapshot:
		return false, s.succeed(m.ID)
	case BlockEvent:
		return false, s.send(ack{Type: "ack", BlockID: m.BlockID, Seq: m.Seq})
	case Ping:
		return false, s.succeed(m.ID)
	case Stopping:
		return false, nil
	case Shutdown:
		return true, s.send(bye{Type: "bye"})
	case Unsupported:
		s.Log.Printf("ignoring %q message", m.Type)
		if m.ID != 0 {
			return false, s.fail(m.ID, codeUnsupported, "rex-mail does not handle "+m.Type)
		}
		return false, nil
	default:
		return false, fmt.Errorf("no handler for %T", m)
	}
}

func (s *session) open(m TerminalOpen) error {
	var b *block
	switch state := s.blocks[m.BlockID].(type) {
	case created:
		b = state.block
	case attached:
		state.conn.Close()
		b = state.block
	default:
		return s.fail(m.ID, codeNotFound, "no such block")
	}
	conn, err := dialTerminal(s.endpoint, m.Token)
	if err != nil {
		s.blocks[m.BlockID] = created{block: b}
		s.Log.Printf("block %s: %v", m.BlockID, err)
		return s.fail(m.ID, codeInternal, err.Error())
	}
	s.blocks[m.BlockID] = attached{block: b, streamID: m.StreamID, conn: conn}
	b.attach(conn, m.Size)
	go func() {
		err := b.serve(conn)
		select {
		case s.ended <- streamEnd{blockID: m.BlockID, conn: conn, err: err}:
		case <-s.done:
		}
	}()
	return s.succeed(m.ID)
}

// streamEnded returns a block to created, unless the block has since closed or
// taken a newer stream.
func (s *session) streamEnded(end streamEnd) {
	a, ok := s.blocks[end.blockID].(attached)
	if !ok || a.conn != end.conn {
		return
	}
	a.conn.Close()
	s.blocks[end.blockID] = created{block: a.block}
	if !errors.Is(end.err, io.EOF) {
		s.Log.Printf("block %s: terminal stream: %v", end.blockID, end.err)
	}
}

// discard marks a block as one that will not come back.
func (s *session) discard(id string) {
	var b *block
	switch state := s.blocks[id].(type) {
	case created:
		b = state.block
	case attached:
		b = state.block
	default:
		return
	}
	b.mu.Lock()
	b.discard = true
	b.mu.Unlock()
}

// stopBlock removes a block, if there is one with this ID. Its app closes on
// the block's own goroutine.
func (s *session) stopBlock(id string) {
	switch state := s.blocks[id].(type) {
	case created:
		close(state.block.stop)
	case attached:
		state.conn.Close()
		close(state.block.stop)
	}
	delete(s.blocks, id)
}

// close stops every block and returns once their apps have closed.
func (s *session) close() {
	close(s.done)
	for id := range s.blocks {
		s.stopBlock(id)
	}
	s.running.Wait()
}

func (s *session) succeed(id uint64) error {
	return s.send(reply{Type: "reply", ID: id, Result: &struct{}{}})
}

func (s *session) fail(id uint64, code, message string) error {
	return s.send(reply{Type: "reply", ID: id, Error: &replyError{Code: code, Message: message}})
}

func (s *session) send(msg any) error {
	line, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("encode %T: %w", msg, err)
	}
	if _, err := s.out.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("write control pipe: %w", err)
	}
	return nil
}
