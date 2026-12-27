package rexplugin

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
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

// fakeApp shows its flavor, its size and everything it was told.
type fakeApp struct {
	info  BlockInfo
	size  Size
	told  string
	dirty bool

	discarded bool // read after closed
	shown     int  // frames

	closed chan struct{}
}

func (a *fakeApp) Resize(size Size) { a.size, a.dirty = size, true }

func (a *fakeApp) Input(msg tea.Msg) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		a.told += msg.String()
	case tea.PasteMsg:
		a.told += "paste " + msg.Content
	}
	a.dirty = true
}

func (a *fakeApp) Shown() { a.shown++ }

func (a *fakeApp) Render() []byte {
	if !a.dirty {
		return nil
	}
	a.dirty = false
	return fmt.Appendf(nil, "<%s %dx%d %s>", a.info.Flavor, a.size.Columns, a.size.Rows, a.told)
}

func (a *fakeApp) Close() { close(a.closed) }

func (a *fakeApp) Discard() { a.discarded = true }

// Call echoes what was asked, and refuses a method named "refuse".
func (a *fakeApp) Call(method string, args json.RawMessage) (any, error) {
	if method == "refuse" {
		return nil, errors.New("not that")
	}
	a.told += method + string(args)
	a.dirty = true
	return map[string]string{"did": method}, nil
}

// fakeHost plays the server's side of both the control pipe and the data socket.
type fakeHost struct {
	t        *testing.T
	in       *io.PipeWriter
	replies  chan string
	apps     chan *fakeApp // one per created block
	streams  *net.UnixListener
	finished chan error
}

// startPlugin runs a plugin that has had the captured hello.
func startPlugin(t *testing.T) *fakeHost {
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
	host := &fakeHost{t: t, in: inW, replies: make(chan string, 16), apps: make(chan *fakeApp, 16), streams: listener, finished: make(chan error, 1)}
	plugin := Plugin{
		Version:  "test",
		Creators: []Creator{{Name: "dev.rexmail", Flavors: []Flavor{{Name: "inbox", UI: []string{"terminal"}}}}},
		NewBlock: func(info BlockInfo) App {
			app := &fakeApp{info: info, closed: make(chan struct{})}
			host.apps <- app
			return app
		},
		Log: log.New(io.Discard, "", 0),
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
	hello["settings"] = map[string]any{"config": "/etc/mail.toml"}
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

// createBlock sends the captured block.create and returns the block's app.
func (h *fakeHost) createBlock() *fakeApp {
	h.t.Helper()
	h.exchange(fixture(h.t, "block.create"), `{"type":"reply","id":1,"result":{}}`)
	select {
	case app := <-h.apps:
		return app
	default:
		h.t.Fatal("no app for the block")
		return nil
	}
}

func TestABlockGetsThePluginSettingsAndItsOptions(t *testing.T) {
	host := startPlugin(t)
	create := fixture(t, "block.create")
	create["options"] = map[string]any{"account": "work"}
	host.exchange(create, `{"type":"reply","id":1,"result":{}}`)
	info := (<-host.apps).info
	if string(info.Settings) != `{"config":"/etc/mail.toml"}` || string(info.Options) != `{"account":"work"}` {
		t.Errorf("settings %s, options %s", info.Settings, info.Options)
	}
}

func expectAppClosed(t *testing.T, app *fakeApp) {
	t.Helper()
	select {
	case <-app.closed:
	case <-time.After(timeout):
		t.Fatal("the app was not closed")
	}
}

func TestBlockLifecycle(t *testing.T) {
	host := startPlugin(t)
	app := host.createBlock()
	event := fixture(t, "block.event")
	host.exchange(event, fmt.Sprintf(`{"type":"ack","block_id":%q,"seq":1}`, event["block_id"]))

	conn := host.openTerminal()
	expect(t, conn, "<inbox 80x24 >")

	// Input and resize frames reach the app, also when they arrive split. A
	// watched frame does nothing.
	write := func(data []byte) {
		t.Helper()
		if _, err := conn.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	input := append(frame(frameWatched, []byte{1}), frame(frameInput, []byte("jk"))...)
	write(input[:3])
	write(input[3:8])
	write(input[8:])
	expect(t, conn, "<inbox 80x24 jk>")
	write(resizeFrame(100, 30))
	expect(t, conn, "<inbox 100x30 jk>")

	host.send(fixture(t, "data.cancel"))
	expectClosed(t, conn)

	// A cancelled block can take a new stream, and it is the same app.
	conn = host.openTerminal()
	expect(t, conn, "<inbox 80x24 jk>")

	host.exchange(fixture(t, "block.close"), `{"type":"reply","id":3,"result":{}}`)
	expectClosed(t, conn)
	expectAppClosed(t, app)
	app.info.Post(func() { t.Error("ran after the block closed") })
	host.exchange(fixture(t, "block.close"), `{"type":"reply","id":3,"result":{}}`)
	host.exchange(fixture(t, "terminal.open"),
		`{"type":"reply","id":2,"error":{"code":"not_found","message":"no such block"}}`)
}

func TestABlockMethodIsAnsweredWithItsResult(t *testing.T) {
	host := startPlugin(t)
	host.createBlock()
	call := fixture(t, "block.call")
	host.exchange(call, `{"type":"reply","id":2,"result":{"did":"goto"}}`)
	call["method"] = "refuse"
	host.exchange(call, `{"type":"reply","id":2,"error":{"code":"internal","message":"not that"}}`)
	call["block_id"] = "block:gone"
	host.exchange(call, `{"type":"reply","id":2,"error":{"code":"not_found","message":"no such block"}}`)
}

func TestARestoredBlockIsToldSoAndAClosedOneIsDiscarded(t *testing.T) {
	host := startPlugin(t)
	restore := fixture(t, "block.create")
	restore["type"] = "block.restore"
	host.exchange(restore, `{"type":"reply","id":1,"result":{}}`)
	app := <-host.apps
	if !app.info.Restored || app.info.StateDir == "" || app.info.ScratchDir == "" {
		t.Errorf("info %+v", app.info)
	}
	host.exchange(fixture(t, "block.close"), `{"type":"reply","id":3,"result":{}}`)
	expectAppClosed(t, app)
	if !app.discarded {
		t.Error("a closed block was not discarded")
	}

	kept := host.createBlock()
	host.exchange(fixture(t, "shutdown"), `{"type":"bye"}`)
	expectAppClosed(t, kept)
	if kept.discarded || kept.info.Restored {
		t.Error("stopping the plugin discarded a block")
	}
}

func TestAppCanRedrawAtAnyTime(t *testing.T) {
	host := startPlugin(t)
	app := host.createBlock()
	conn := host.openTerminal()
	expect(t, conn, "<inbox 80x24 >")

	app.info.Post(func() {
		app.told, app.dirty = "new mail", true
		// Posting from the app's own goroutine must not deadlock.
		app.info.Post(func() { app.told, app.dirty = app.told+", twice", true })
	})
	expect(t, conn, "<inbox 80x24 new mail>")
	expect(t, conn, "<inbox 80x24 new mail, twice>")

	// Without a terminal the app still runs, and the next stream shows it.
	host.send(fixture(t, "data.cancel"))
	expectClosed(t, conn)
	done := make(chan struct{})
	app.info.Post(func() {
		app.told, app.dirty = "unseen", true
		close(done)
	})
	select {
	case <-done:
	case <-time.After(timeout):
		t.Fatal("a detached block did not run the posted function")
	}
	expect(t, host.openTerminal(), "<inbox 80x24 unseen>")
}

func TestStreamThatTheHostDropsCanBeReopened(t *testing.T) {
	host := startPlugin(t)
	host.createBlock()
	first := host.openTerminal()
	expect(t, first, "<inbox 80x24 >")
	first.Close()

	second := host.openTerminal()
	expect(t, second, "<inbox 80x24 >")
	// The first stream's end must not detach the second.
	if _, err := second.Write(resizeFrame(10, 5)); err != nil {
		t.Fatal(err)
	}
	expect(t, second, "<inbox 10x5 >")
}

func TestPingUnknownAndShutdown(t *testing.T) {
	host := startPlugin(t)
	host.exchange(map[string]any{"type": "ping", "id": 7}, `{"type":"reply","id":7,"result":{}}`)
	host.exchange(map[string]any{"type": "block.teleport", "id": 8},
		`{"type":"reply","id":8,"error":{"code":"unsupported","message":"rex-mail does not handle block.teleport"}}`)
	// No reply is owed for a message without an id, so the next reply is the ping's.
	host.send(map[string]any{"type": "someday"})
	host.exchange(map[string]any{"type": "ping", "id": 9}, `{"type":"reply","id":9,"result":{}}`)

	app := host.createBlock()
	conn := host.openTerminal()
	expect(t, conn, "<inbox 80x24 >")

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
	// Run waits for the apps.
	select {
	case <-app.closed:
	default:
		t.Error("Run returned before the app closed")
	}
}

// What one stream left half said is not finished by the next.
func TestANewStreamStartsWithNoHalfReadInput(t *testing.T) {
	host := startPlugin(t)
	host.createBlock()
	told := ""
	stream := func(input, tells string) {
		conn := host.openTerminal()
		expect(t, conn, "<inbox 80x24 "+told+">")
		if _, err := conn.Write(frame(frameInput, []byte(input))); err != nil {
			t.Fatal(err)
		}
		told += tells
		expect(t, conn, "<inbox 80x24 "+told+">")
		conn.Close()
	}
	for _, half := range []string{"\x1b", "\x1b[1;5", "\x1b[200~cut off"} {
		stream("a"+half, "a")
		stream("B", "B")
	}
}

func TestAFrameThatWasNotWrittenIsNotShown(t *testing.T) {
	near, far := net.Pipe()
	app := &fakeApp{dirty: true}
	b := &block{session: &session{Plugin: &Plugin{Log: log.New(io.Discard, "", 0)}}, app: app, conn: near}
	go io.ReadFull(far, make([]byte, len("< 0x0 >")))
	if b.flush(); app.shown != 1 {
		t.Fatalf("a written frame was shown %d times", app.shown)
	}
	far.Close()
	app.dirty = true
	if b.flush(); app.shown != 1 || b.conn != nil {
		t.Errorf("shown %d times, conn %v", app.shown, b.conn)
	}
}
