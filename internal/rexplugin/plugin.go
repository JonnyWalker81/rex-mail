package rexplugin

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
)

// Screen is what a block's terminal has to show.
type Screen struct {
	BlockID string
	Flavor  string
	Size    Size
}

// Plugin is a block plugin whose blocks each show a terminal.
type Plugin struct {
	Version  string
	Creators []Creator
	// Draw returns the VT bytes that repaint a whole screen. It is called from
	// one goroutine per terminal.
	Draw func(Screen) []byte
	Log  *log.Logger
}

// blockState is where a block is in its life. A closed block has no state,
// because it leaves the table.
type blockState interface{ blockState() }

// created is a block with no terminal stream.
type created struct{ flavor string }

// attached is a block whose terminal stream is being served.
type attached struct {
	flavor   string
	streamID uint64
	conn     net.Conn
}

func (created) blockState()  {}
func (attached) blockState() {}

// session is one run of the control loop. Only that loop touches it.
type session struct {
	*Plugin
	out      io.Writer
	endpoint string
	blocks   map[string]blockState
	ended    chan streamEnd
	done     chan struct{}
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
		Plugin: p,
		out:    out,
		blocks: map[string]blockState{},
		ended:  make(chan streamEnd),
		done:   make(chan struct{}),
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
		s.endpoint = m.DataEndpoint
		return false, s.send(welcome{Type: "welcome", APIRevision: APIRevision, Version: s.Version, Creators: s.Creators})
	case BlockCreate:
		if _, ok := s.blocks[m.BlockID]; ok {
			return false, s.fail(m.ID, codeConflict, "block exists already")
		}
		s.blocks[m.BlockID] = created{flavor: m.Flavor}
		return false, s.succeed(m.ID)
	case TerminalOpen:
		return false, s.open(m)
	case DataCancel:
		if a, ok := s.blocks[m.BlockID].(attached); ok && a.streamID == m.StreamID {
			a.conn.Close()
			s.blocks[m.BlockID] = created{flavor: a.flavor}
		}
		return false, nil
	case BlockClose:
		// Closing a block that is gone succeeds, so a repeated close is harmless.
		if a, ok := s.blocks[m.BlockID].(attached); ok {
			a.conn.Close()
		}
		delete(s.blocks, m.BlockID)
		return false, s.succeed(m.ID)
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
	var flavor string
	switch b := s.blocks[m.BlockID].(type) {
	case created:
		flavor = b.flavor
	case attached:
		b.conn.Close()
		flavor = b.flavor
	default:
		return s.fail(m.ID, codeNotFound, "no such block")
	}
	conn, err := dialTerminal(s.endpoint, m.Token)
	if err != nil {
		s.blocks[m.BlockID] = created{flavor: flavor}
		s.Log.Printf("block %s: %v", m.BlockID, err)
		return s.fail(m.ID, codeInternal, err.Error())
	}
	s.blocks[m.BlockID] = attached{flavor: flavor, streamID: m.StreamID, conn: conn}
	screen := Screen{BlockID: m.BlockID, Flavor: flavor, Size: m.Size}
	go func() {
		err := serveTerminal(conn, screen, s.Draw, s.Log)
		select {
		case s.ended <- streamEnd{blockID: screen.BlockID, conn: conn, err: err}:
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
	s.blocks[end.blockID] = created{flavor: a.flavor}
	if !errors.Is(end.err, io.EOF) {
		s.Log.Printf("block %s: terminal stream: %v", end.blockID, end.err)
	}
}

func (s *session) close() {
	close(s.done)
	for _, b := range s.blocks {
		if a, ok := b.(attached); ok {
			a.conn.Close()
		}
	}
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
