package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/vt"

	"rex-mail/internal/devsmtp"
)

// rex stands in for the rex command. It runs what is to run in a new split.
func rex() {
	var args struct{ Command []string }
	if err := json.Unmarshal([]byte(os.Args[len(os.Args)-1]), &args); err != nil || len(args.Command) == 0 {
		return
	}
	cmd := exec.Command(args.Command[0], args.Command[1:]...)
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// host is a Rex server to a rex-mail process: the control pipe and the data
// socket, with the PATH that Rex gives.
type host struct {
	t       *testing.T
	control io.Writer
	replies chan string
	streams *net.UnixListener
	exited  chan struct{}
	opened  int // streams
}

func startHost(t *testing.T, configFile string) *host {
	t.Helper()
	// A Unix socket path is short, so do not use t.TempDir.
	dir, err := os.MkdirTemp("/tmp", "rm")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	self, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, ".local", "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(self, filepath.Join(bin, "rex")); err != nil {
		t.Fatal(err)
	}
	streams, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(dir, "data.sock"), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { streams.Close() })

	theirIn, in, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	out, theirOut, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	h := &host{t: t, control: in, replies: make(chan string, 64), streams: streams, exited: make(chan struct{})}
	cmd := exec.Command(self)
	path := "/usr/bin:/bin:/usr/sbin:/sbin"
	if _, err := os.Stat("/bin/echo"); err != nil { // a Nix build on Linux has no programs there
		path += ":" + bin + ":" + os.Getenv("PATH")
	}
	cmd.Env = []string{asCommand + "=1", "PATH=" + path, "HOME=" + dir, "SHELL=/bin/sh",
		"REX_PLUGIN_PIPES=3,4", "REX_SERVER=unix://" + filepath.Join(dir, "none.sock")}
	cmd.ExtraFiles = []*os.File{theirIn, theirOut}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	theirIn.Close()
	theirOut.Close()
	go func() {
		cmd.Wait()
		close(h.exited)
	}()
	t.Cleanup(func() {
		in.Close()
		cmd.Process.Kill()
		<-h.exited
	})
	go func() {
		for lines := bufio.NewScanner(out); lines.Scan(); {
			h.replies <- lines.Text()
		}
	}()
	h.ask("welcome", map[string]any{"type": "hello", "api_revision": 64, "state_dir": filepath.Join(dir, "state"), "scratch_dir": filepath.Join(dir, "scratch"),
		"data_endpoint": filepath.Join(dir, "data.sock"), "settings": map[string]any{"config": configFile}})
	h.ask("reply", map[string]any{"type": "block.create", "id": 1, "block_id": "block:wire", "session_id": "session:wire", "creator": "dev.rexmail", "flavor": "inbox"})
	return h
}

func (h *host) send(msg any) {
	h.t.Helper()
	line, err := json.Marshal(msg)
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.control.Write(append(line, '\n')); err != nil {
		h.t.Fatal(err)
	}
}

// ask sends msg and waits for the answer to it, of a type.
func (h *host) ask(typ string, msg any) {
	h.t.Helper()
	h.send(msg)
	select {
	case line := <-h.replies:
		if !strings.Contains(line, `"type":"`+typ+`"`) || strings.Contains(line, `"error"`) {
			h.t.Fatalf("%v was answered %s", msg, line)
		}
	case <-time.After(patience):
		h.t.Fatalf("no answer to %v", msg)
	}
}

// terminal is the block's terminal: what a person sees, and types.
type terminal struct {
	t      *testing.T
	conn   net.Conn
	screen *display
}

// display is a terminal emulator that may be read while it is written to.
type display struct {
	mu sync.Mutex
	vt *vt.Emulator
}

func (d *display) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.vt.Write(p)
}

func (d *display) String() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.vt.String()
}

func (d *display) resize(columns, rows int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.vt.Resize(columns, rows)
}

// stream opens a stream of the size and does not read from it.
func (h *host) stream(columns, rows int) net.Conn {
	h.t.Helper()
	h.opened++
	h.ask("reply", map[string]any{"type": "terminal.open", "id": 2, "block_id": "block:wire", "stream_id": h.opened, "token": "AAAAAAAAAAAAAAAAAAAAAA",
		"size": map[string]int{"columns": columns, "rows": rows, "cell_width": 8, "cell_height": 16}, "env": []string{"TERM=xterm-256color", "COLORTERM=truecolor"}})
	h.streams.SetDeadline(time.Now().Add(patience))
	conn, err := h.streams.Accept()
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { conn.Close() })
	if _, err := io.ReadFull(conn, make([]byte, 17)); err != nil { // the token
		h.t.Fatal(err)
	}
	return conn
}

func (h *host) open(columns, rows int) terminal {
	h.t.Helper()
	term := terminal{t: h.t, conn: h.stream(columns, rows), screen: &display{vt: vt.NewEmulator(columns, rows)}}
	go io.Copy(term.screen, term.conn)
	go func() { // the terminal's own answers to what it is asked
		buf := make([]byte, 4096)
		for {
			n, err := term.screen.vt.Read(buf)
			if err != nil {
				return
			}
			term.frame(1, buf[:n])
		}
	}()
	h.t.Cleanup(func() { term.screen.vt.Close() })
	return term
}

// cancel ends the stream, as Rex does when nobody looks at the block.
func (h *host) cancel() {
	h.send(map[string]any{"type": "data.cancel", "block_id": "block:wire", "stream_id": h.opened, "cause": "other"})
}

func (s terminal) frame(kind byte, payload []byte) {
	s.conn.Write(append(binary.BigEndian.AppendUint32([]byte{kind}, uint32(len(payload))), payload...))
}

// types sends each of keys as one read, with a pause that is longer than a
// terminal program waits for the rest of a sequence.
func (s terminal) types(keys ...string) {
	for i, k := range keys {
		if i > 0 {
			time.Sleep(150 * time.Millisecond)
		}
		s.frame(1, []byte(k))
	}
}

// until waits for the screen to be as ok wants.
func (s terminal) until(what string, ok func(screen string) bool) string {
	s.t.Helper()
	for end := time.Now().Add(patience); ; time.Sleep(5 * time.Millisecond) {
		screen := s.screen.String()
		if ok(screen) {
			return screen
		}
		if time.Now().After(end) {
			s.t.Fatalf("never showed %s\n%s", what, screen)
		}
	}
}

func (s terminal) await(want ...string) string {
	s.t.Helper()
	return s.until(fmt.Sprintf("%q", want), func(screen string) bool {
		for _, w := range want {
			if !strings.Contains(screen, w) {
				return false
			}
		}
		return true
	})
}

// A key that is one sequence can reach the plugin in two reads, however far
// apart. Taken for Escape and "[", an arrow would switch the account.
func TestAKeyInPiecesIsStillThatKey(t *testing.T) {
	first, second, configFile := twoServers(t)
	bothAccounts(t, first, second, configFile)
	term := startHost(t, configFile).open(120, 30)
	term.await("dev", "The build of main failed in the test step.")

	term.types("\x1b", "[", "B")
	term.await("Noodles at noon?")
	term.types("\x1b[", "A")
	term.await("The build of main failed in the test step.")
	term.types("\x1b[<0;60", ";3M") // a click on the second message
	term.await("Noodles at noon?")

	term.types("/", "\x1b[200~qj", "[]\x1b[20", "1~") // pasted text is no keys
	term.await("qj[]")
}

func TestANewStreamShowsAllThatTheLastOneDid(t *testing.T) {
	h := startHost(t, server(t))
	term := h.open(120, 30)
	term.await("The build of main failed in the test step.", "live")
	term.types("j")
	want := term.await("Noodles at noon?", "Inbox · 4 unread", "live")

	h.cancel()
	term = h.open(120, 30)
	term.until("what was there before", func(s string) bool { return s == want })

	h.cancel()
	term = h.open(60, 20)
	term.until("the narrow layout", func(s string) bool { return strings.Contains(s, "Lunch on Friday?") && !strings.Contains(s, "Noodles") })
	term.frame(2, sizes(120, 30))
	term.screen.resize(120, 30)
	term.await("Archive", "Noodles at noon?")
}

func sizes(columns, rows uint32) (payload []byte) {
	for _, v := range []uint32{columns, rows, 8, 16} {
		payload = binary.BigEndian.AppendUint32(payload, v)
	}
	return payload
}

// A host can stop reading a stream without ending it.
func TestAStreamThatNobodyReadsHoldsNothingUp(t *testing.T) {
	h := startHost(t, server(t))
	h.open(120, 30).await("The build of main failed in the test step.")
	h.cancel()

	stalled := terminal{t: t, conn: h.stream(120, 30)}
	for i := range 300 { // more than the socket holds
		stalled.frame(2, sizes(200+uint32(i%2), 100))
	}
	time.Sleep(200 * time.Millisecond)
	h.cancel()
	h.open(120, 30).await("The build of main failed in the test step.")

	stalled = terminal{t: t, conn: h.stream(120, 30)}
	for i := range 300 {
		stalled.frame(2, sizes(200+uint32(i%2), 100))
	}
	time.Sleep(200 * time.Millisecond)
	h.ask("bye", map[string]any{"type": "shutdown", "grace_ms": 1000})
	select {
	case <-h.exited:
	case <-time.After(5 * time.Second):
		t.Error("the plugin did not end")
	}
}

// Rex hands over several keys at once, and a frame can stand for all of them.
// What counts as read is what the terminal was sent.
func TestRecipientsThatNoFrameShowedHoldUpTheSend(t *testing.T) {
	const people = 60
	var bcc []string
	for i := range people {
		bcc = append(bcc, fmt.Sprintf("person%d@example.org", i))
	}
	editor := `["/bin/sh", "-c", "sed 's/^Bcc:.*/Bcc: ` + strings.Join(bcc, ", ") + `/' \"$0\" >\"$0.new\" && echo x >>\"$0.new\" && mv \"$0.new\" \"$0\""]`
	w := writer(t, "undo_seconds = 60\neditor = "+editor, devsmtp.Options{})
	term := startHost(t, w.config).open(120, 24)
	term.await("The build of main failed in the test step.")
	term.types("r")
	term.await("Review · dev", "person0@example.org")

	term.types(strings.Repeat("\x06", 8) + "y") // to the end in one go
	term.await("recipients have not been on screen yet")
	term.types("y")
	term.await("recipients have not been on screen yet")
	term.types(strings.Repeat("k", 200)) // the frames on the way are not all drawn
	term.await("person0@example.org")

	address := regexp.MustCompile(`person\d+@example\.org`)
	seen := map[string]bool{}
	for range 3 * people {
		for _, a := range address.FindAllString(term.screen.String(), -1) {
			seen[a] = true
		}
		if len(seen) == people {
			break
		}
		before := term.screen.String()
		term.types("j")
		term.until("the next line", func(s string) bool { return s != before })
	}
	if len(seen) != people {
		t.Fatalf("only %d recipients can be scrolled to", len(seen))
	}
	term.types("y")
	term.await("Sending in ")
	if sent := w.smtp.Messages(); len(sent) != 0 {
		t.Errorf("sent %d before the time to undo was over", len(sent))
	}
}
