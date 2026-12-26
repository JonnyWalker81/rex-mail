package rexplugin

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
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

// readFrames hands each resize and input frame to its function until the
// stream fails.
func readFrames(r io.Reader, resize func(Size), input func([]byte)) error {
	for {
		var head [5]byte
		if _, err := io.ReadFull(r, head[:]); err != nil {
			return err
		}
		length := binary.BigEndian.Uint32(head[1:])
		if length > maxFrame {
			return fmt.Errorf("terminal frame of %d bytes is too large", length)
		}
		payload := make([]byte, length)
		if _, err := io.ReadFull(r, payload); err != nil {
			return err
		}
		switch head[0] {
		case frameResize:
			if length != 16 {
				return fmt.Errorf("resize frame has %d bytes, want 16", length)
			}
			field := func(i int) int { return int(binary.BigEndian.Uint32(payload[4*i:])) }
			resize(Size{Columns: field(0), Rows: field(1), CellWidth: field(2), CellHeight: field(3)})
		case frameInput:
			input(payload)
		case frameWatched:
			// Nothing reacts to this yet.
		}
	}
}
