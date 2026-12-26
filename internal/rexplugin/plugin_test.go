package rexplugin

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const timeout = 5 * time.Second

func fixtures(t *testing.T) [][]byte {
	t.Helper()
	data, err := os.ReadFile("testdata/host-1.1.0-preview.2.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Split(bytes.TrimSpace(data), []byte("\n"))
}

// fixture returns the captured message of a type, as fields that a test can change.
func fixture(t *testing.T, typ string) map[string]any {
	t.Helper()
	for _, line := range fixtures(t) {
		var m map[string]any
		if err := json.Unmarshal(line, &m); err != nil {
			t.Fatal(err)
		}
		if m["type"] == typ {
			return m
		}
	}
	t.Fatalf("no fixture of type %q", typ)
	return nil
}

// fakeHost plays the server's side of both the control pipe and the data socket.
type fakeHost struct {
	t        *testing.T
	in       *io.PipeWriter
	replies  chan string
	streams  *net.UnixListener
	finished chan error
}

// startPlugin runs a plugin that has had the captured hello.
func startPlugin(t *testing.T) *fakeHost {
	t.Helper()
	return startLoggingPlugin(t, io.Discard)
}

func startLoggingPlugin(t *testing.T, logs io.Writer) *fakeHost {
	t.Helper()
	// A Unix socket path is short, so do not use t.TempDir.
	dir, err := os.MkdirTemp("/tmp", "rm")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	endpoint := filepath.Join(dir, "data.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: endpoint, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	host := &fakeHost{t: t, in: inW, replies: make(chan string, 16), streams: listener, finished: make(chan error, 1)}
	plugin := Plugin{
		Version:  "test",
		Creators: []Creator{{Name: "dev.rexmail", Flavors: []Flavor{{Name: "inbox", UI: []string{"terminal"}}}}},
		Draw: func(s Screen) []byte {
			return fmt.Appendf(nil, "<%s %dx%d>", s.Flavor, s.Size.Columns, s.Size.Rows)
		},
		Log: log.New(logs, "", 0),
	}
	go func() {
		host.finished <- plugin.Run(inR, outW)
		outW.Close()
	}()
	go func() {
		scanner := bufio.NewScanner(outR)
		for scanner.Scan() {
			host.replies <- scanner.Text()
		}
		close(host.replies)
	}()
	t.Cleanup(func() { inW.Close() })

	hello := fixture(t, "hello")
	hello["data_endpoint"] = endpoint
	host.send(hello)
	welcome := host.receive()
	for _, part := range []string{`"type":"welcome"`, `"api_revision":64`, `"name":"dev.rexmail"`, `"name":"inbox"`, `"ui":["terminal"]`} {
		if !strings.Contains(welcome, part) {
			t.Fatalf("welcome %s lacks %s", welcome, part)
		}
	}
	return host
}

func (h *fakeHost) send(msg any) {
	h.t.Helper()
	line, err := json.Marshal(msg)
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.in.Write(append(line, '\n')); err != nil {
		h.t.Fatal(err)
	}
}

func (h *fakeHost) receive() string {
	h.t.Helper()
	select {
	case line, ok := <-h.replies:
		if !ok {
			h.t.Fatal("the plugin closed its pipe")
		}
		return line
	case <-time.After(timeout):
		h.t.Fatal("no message from the plugin")
		return ""
	}
}

func (h *fakeHost) exchange(msg any, want string) {
	h.t.Helper()
	h.send(msg)
	if got := h.receive(); got != want {
		h.t.Fatalf("sent %v\n got %s\nwant %s", msg, got, want)
	}
}

// openTerminal sends the captured terminal.open and checks the stream's hello.
func (h *fakeHost) openTerminal() net.Conn {
	h.t.Helper()
	open := fixture(h.t, "terminal.open")
	h.exchange(open, `{"type":"reply","id":2,"result":{}}`)
	h.streams.SetDeadline(time.Now().Add(timeout))
	conn, err := h.streams.Accept()
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(timeout))
	token, err := base64.RawURLEncoding.DecodeString(open["token"].(string))
	if err != nil {
		h.t.Fatal(err)
	}
	expect(h.t, conn, string(append([]byte{0x01}, token...)))
	return conn
}

func expect(t *testing.T, r io.Reader, want string) {
	t.Helper()
	got := make([]byte, len(want))
	if _, err := io.ReadFull(r, got); err != nil {
		t.Fatalf("waiting for %q: %v", want, err)
	}
	if string(got) != want {
		t.Fatalf("stream sent %q, want %q", got, want)
	}
}

func expectClosed(t *testing.T, r io.Reader) {
	t.Helper()
	if n, err := r.Read(make([]byte, 64)); err != io.EOF {
		t.Fatalf("stream is still open: read %d bytes, err %v", n, err)
	}
}

func frame(kind byte, payload []byte) []byte {
	out := binary.BigEndian.AppendUint32([]byte{kind}, uint32(len(payload)))
	return append(out, payload...)
}

func resizeFrame(columns, rows uint32) []byte {
	var payload []byte
	for _, v := range []uint32{columns, rows, 8, 16} {
		payload = binary.BigEndian.AppendUint32(payload, v)
	}
	return frame(frameResize, payload)
}

func TestBlockLifecycle(t *testing.T) {
	host := startPlugin(t)
	create := fixture(t, "block.create")
	host.exchange(create, `{"type":"reply","id":1,"result":{}}`)
	event := fixture(t, "block.event")
	host.exchange(event, fmt.Sprintf(`{"type":"ack","block_id":%q,"seq":1}`, event["block_id"]))

	conn := host.openTerminal()
	expect(t, conn, "<inbox 80x24>")

	// Input and watched frames do not repaint, a resize does, even when the
	// frames arrive split.
	input := append(frame(frameInput, []byte("jk")), frame(frameWatched, []byte{1})...)
	all := append(input, resizeFrame(100, 30)...)
	for _, part := range [][]byte{all[:3], all[3:12], all[12:]} {
		if _, err := conn.Write(part); err != nil {
			t.Fatal(err)
		}
	}
	expect(t, conn, "<inbox 100x30>")

	host.send(fixture(t, "data.cancel"))
	expectClosed(t, conn)

	// A cancelled block can take a new stream.
	conn = host.openTerminal()
	expect(t, conn, "<inbox 80x24>")

	host.exchange(fixture(t, "block.close"), `{"type":"reply","id":3,"result":{}}`)
	expectClosed(t, conn)
	host.exchange(fixture(t, "block.close"), `{"type":"reply","id":3,"result":{}}`)
	host.exchange(fixture(t, "terminal.open"),
		`{"type":"reply","id":2,"error":{"code":"not_found","message":"no such block"}}`)
}

func TestStreamThatTheHostDropsCanBeReopened(t *testing.T) {
	host := startPlugin(t)
	host.exchange(fixture(t, "block.create"), `{"type":"reply","id":1,"result":{}}`)
	first := host.openTerminal()
	expect(t, first, "<inbox 80x24>")
	first.Close()

	second := host.openTerminal()
	expect(t, second, "<inbox 80x24>")
	// The first stream's end must not detach the second.
	if _, err := second.Write(resizeFrame(10, 5)); err != nil {
		t.Fatal(err)
	}
	expect(t, second, "<inbox 10x5>")
}

func TestOnlyGraphicsRepliesAreLogged(t *testing.T) {
	var logs bytes.Buffer
	host := startLoggingPlugin(t, &logs)
	host.exchange(fixture(t, "block.create"), `{"type":"reply","id":1,"result":{}}`)
	conn := host.openTerminal()
	expect(t, conn, "<inbox 80x24>")

	var sent []byte
	sent = append(sent, frame(frameInput, []byte("typed secret"))...)
	sent = append(sent, frame(frameInput, []byte("\x1b_Gi=1;EINVAL: invalid data\x1b\\"))...)
	sent = append(sent, resizeFrame(10, 5)...)
	if _, err := conn.Write(sent); err != nil {
		t.Fatal(err)
	}
	expect(t, conn, "<inbox 10x5>") // the frames before the resize are handled

	if got := logs.String(); !strings.Contains(got, "i=1;EINVAL") || strings.Contains(got, "secret") {
		t.Errorf("log is %q", got)
	}
}

func TestPingUnknownAndShutdown(t *testing.T) {
	host := startPlugin(t)
	host.exchange(map[string]any{"type": "ping", "id": 7}, `{"type":"reply","id":7,"result":{}}`)
	host.exchange(map[string]any{"type": "block.call", "id": 8},
		`{"type":"reply","id":8,"error":{"code":"unsupported","message":"rex-mail does not handle block.call"}}`)
	// No reply is owed for a message without an id, so the next reply is the ping's.
	host.send(map[string]any{"type": "someday"})
	host.exchange(map[string]any{"type": "ping", "id": 9}, `{"type":"reply","id":9,"result":{}}`)

	host.exchange(fixture(t, "block.create"), `{"type":"reply","id":1,"result":{}}`)
	conn := host.openTerminal()
	expect(t, conn, "<inbox 80x24>")

	host.send(fixture(t, "stopping"))
	host.exchange(fixture(t, "shutdown"), `{"type":"bye"}`)
	select {
	case err := <-host.finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(timeout):
		t.Fatal("Run did not return after shutdown")
	}
	expectClosed(t, conn)
}
