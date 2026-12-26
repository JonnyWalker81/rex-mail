package rexplugin

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"strings"
	"time"
)

// A terminal stream is asymmetric. The plugin first sends 0x01 and the 16-byte
// token. The host then sends [type u8][length u32 big-endian][payload] frames,
// and the plugin sends plain VT bytes with no framing.
const (
	streamHello = 0x01

	frameInput   = 0x01
	frameResize  = 0x02
	frameWatched = 0x03

	maxFrame = 4 << 20
)

func dialTerminal(endpoint, token string) (net.Conn, error) {
	secret, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(token, "="))
	if err != nil || len(secret) != 16 {
		return nil, errors.New("terminal token is not 16 base64url bytes")
	}
	conn, err := net.DialTimeout("unix", endpoint, 2*time.Second)
	if err != nil {
		return nil, fmt.Errorf("connect to data endpoint: %w", err)
	}
	if _, err := conn.Write(append([]byte{streamHello}, secret...)); err != nil {
		conn.Close()
		return nil, fmt.Errorf("send stream hello: %w", err)
	}
	return conn, nil
}

// serveTerminal draws on conn at the given size, then again after each resize.
// It returns when the stream ends.
func serveTerminal(conn io.ReadWriter, screen Screen, draw func(Screen) []byte, logger *log.Logger) error {
	for {
		if _, err := conn.Write(draw(screen)); err != nil {
			return fmt.Errorf("write terminal: %w", err)
		}
		size, err := readResize(conn, func(input []byte) {
			// The terminal answers graphics commands on the input, which is the
			// only way to learn that it rejected an image. Keys are not logged.
			if reply, ok := bytes.CutPrefix(input, []byte("\x1b_G")); ok {
				logger.Printf("block %s: graphics reply %q", screen.BlockID, reply)
			}
		})
		if err != nil {
			return err
		}
		screen.Size = size
	}
}

// readResize reads frames until a resize. It hands input to onInput and drops
// the other frames.
func readResize(r io.Reader, onInput func([]byte)) (Size, error) {
	for {
		var head [5]byte
		if _, err := io.ReadFull(r, head[:]); err != nil {
			return Size{}, err
		}
		length := binary.BigEndian.Uint32(head[1:])
		if length > maxFrame {
			return Size{}, fmt.Errorf("terminal frame of %d bytes is too large", length)
		}
		payload := make([]byte, length)
		if _, err := io.ReadFull(r, payload); err != nil {
			return Size{}, err
		}
		switch head[0] {
		case frameResize:
			if length != 16 {
				return Size{}, fmt.Errorf("resize frame has %d bytes, want 16", length)
			}
			field := func(i int) int { return int(binary.BigEndian.Uint32(payload[4*i:])) }
			return Size{Columns: field(0), Rows: field(1), CellWidth: field(2), CellHeight: field(3)}, nil
		case frameInput:
			onInput(payload)
		case frameWatched:
			// Nothing reacts to this yet.
		}
	}
}
