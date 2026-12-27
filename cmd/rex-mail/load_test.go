package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"rex-mail/internal/devimap"
	"rex-mail/internal/rexplugin"
	"rex-mail/internal/ui"
)

// farAccounts serves n accounts as f says, "a0" with all of the mail.
func farAccounts(t *testing.T, n int, f devimap.Far) (servers []*devimap.FarServer, configFile string) {
	t.Helper()
	servers, err := devimap.StartProviders(n, f)
	for _, s := range servers {
		t.Cleanup(func() { s.Close() })
	}
	if err != nil {
		t.Fatal(err)
	}
	configFile = t.TempDir() + "/config.toml"
	if err := os.WriteFile(configFile, []byte(devimap.FarConfig(servers)), 0o600); err != nil {
		t.Fatal(err)
	}
	return servers, configFile
}

// loading is a block whose content is timed from when it was made.
type loading struct {
	testApp
	began time.Time
}

// newBlock creates a block, at the place that it kept if there is one.
func newBlock(shared *connections, configFile string, size rexplugin.Size, options string, place *ui.Place) loading {
	posted := make(chan func(), 1024)
	settings, _ := json.Marshal(map[string]string{"config": configFile})
	info := rexplugin.BlockInfo{ID: "block:test", Post: func(f func()) { posted <- f }}
	if place != nil {
		dir, err := os.MkdirTemp("", "rexmail-load")
		if err != nil {
			panic(err)
		}
		defer os.RemoveAll(dir)
		if err := placeFileOf(dir, info.ID).save(*place); err != nil {
			panic(err)
		}
		info.StateDir, info.Restored = dir, true
	}
	began := time.Now()
	a := testApp{app: newApp(info, newMailBackend(shared, settings, json.RawMessage(options)), log.New(io.Discard, "", 0)), posted: posted}
	a.Resize(size)
	return loading{a, began}
}

// shows is how long the block took until the screen held text.
func (l loading) shows(t *testing.T, text string) time.Duration {
	t.Helper()
	timeout := time.After(4 * time.Minute)
	for !strings.Contains(l.screen(), text) {
		select {
		case f := <-l.posted:
			f()
		case <-timeout:
			t.Fatalf("never showed %q\n%s", text, l.screen())
		}
	}
	return time.Since(l.began)
}

// TestLoadTimes prints how long blocks take to load from a far server. It is
// for measuring, and runs with REXMAIL_LOAD_RUNS set to how many times.
func TestLoadTimes(t *testing.T) {
	var runs int
	if fmt.Sscan(os.Getenv("REXMAIL_LOAD_RUNS"), &runs); runs == 0 {
		t.Skip("set REXMAIL_LOAD_RUNS to measure")
	}
	servers, configFile := farAccounts(t, 4, devimap.Provider)
	main := servers[0]
	newest := devimap.Provider.Messages
	body := func(n int) string { return fmt.Sprintf("The body of message %d.", n) }
	list := func(n int) string { return fmt.Sprintf("Message %d ", n) }
	place := func(depth int, view ui.Showing) ui.Place {
		return ui.Place{Account: "a0", Folder: "INBOX", UIDValidity: 1, UID: uint32(newest - depth), View: view}
	}
	popped := func(depth int) string {
		p := place(depth, "")
		message, _ := json.Marshal(p)
		return fmt.Sprintf(`{"message":%s,"view":"reader"}`, message)
	}
	wide, narrow := rexplugin.Size{Columns: 120, Rows: 30}, rexplugin.Size{Columns: 80, Rows: 24}

	times := map[string][]time.Duration{}
	note := func(what string, took time.Duration) { times[what] = append(times[what], took) }
	var traffic []string
	count := func(what string) {
		c := main.Traffic()
		traffic = append(traffic, fmt.Sprintf("%-28s sign-ins %d  open %d  most %d  refused %d  trips %3d  %7.1f KB  %v",
			what, c.Connections, c.Open, c.Most, c.Refused, c.Trips, float64(c.Bytes)/1000, c.Commands))
	}
	quiet := func(blocks ...loading) {
		for _, b := range blocks {
			b.pump(3 * time.Second)
		}
	}
	stage := func(name string) { fmt.Fprintf(os.Stderr, "== %s\n", name) }
	for range runs {
		main.Traffic()
		shared := &connections{}
		stage("cold first block, 120x30")
		cold := newBlock(shared, configFile, wide, "", nil)
		note("1 cold: folders", cold.shows(t, "Label 04"))
		note("1 cold: list", cold.shows(t, list(newest)))
		note("1 cold: message", cold.shows(t, body(newest)))
		count("cold, until shown")
		cold.shows(t, "live")
		quiet(cold)
		count("cold, afterwards")

		stage("second block, 120x30")
		second := newBlock(shared, configFile, wide, "", nil)
		note("2 second: folders", second.shows(t, "Label 04"))
		note("2 second: list", second.shows(t, list(newest)))
		note("2 second: message", second.shows(t, body(newest)))
		count("second, until shown")
		second.shows(t, "live")
		quiet(cold, second)
		count("second, afterwards")

		stage("pop-out of a message on screen, 80x24")
		pop := newBlock(shared, configFile, narrow, popped(3), nil)
		note("3 pop-out: message", pop.shows(t, body(newest-3)))
		count("pop-out, until shown")
		quiet(cold, second, pop)
		count("pop-out, afterwards")

		stage("pop-out of message 700 of the folder, 80x24")
		deep := newBlock(shared, configFile, narrow, popped(700), nil)
		note("3 pop-out, 700 down: message", deep.shows(t, body(newest-700)))
		count("deep pop-out, until shown")
		quiet(cold, second, pop, deep)
		main.Traffic()
		for _, b := range []loading{cold, second, pop, deep} {
			b.Close()
		}
		for _, c := range shared.open {
			c.backend.Close()
		}
		time.Sleep(500 * time.Millisecond)

		stage("restore of two blocks")
		main.Traffic()
		restored := &connections{}
		at, in := place(120, ui.ViewReader), place(2, ui.ViewList)
		one := newBlock(restored, configFile, narrow, "", &at)
		two := newBlock(restored, configFile, narrow, "", &in)
		done := make(chan time.Duration)
		go func() { done <- two.shows(t, list(newest-2)) }()
		note("4 restore: message of one", one.shows(t, body(newest-120)))
		note("4 restore: list of the other", <-done)
		count("restore, until shown")
		quiet(one, two)
		count("restore, afterwards")
		one.Close()
		two.Close()
		for _, c := range restored.open {
			c.backend.Close()
		}
		time.Sleep(500 * time.Millisecond)
	}
	for _, line := range traffic {
		fmt.Println(line)
	}
	for _, what := range slices.Sorted(maps.Keys(times)) {
		took := times[what]
		slices.Sort(took)
		fmt.Printf("%-32s median %6d ms  range %d to %d ms  (%d runs)\n", what,
			took[len(took)/2].Milliseconds(), took[0].Milliseconds(), took[len(took)-1].Milliseconds(), len(took))
	}
}

// TestStallTimes prints how long a block takes when the server is there but
// something is in the way. It runs as TestLoadTimes does.
func TestStallTimes(t *testing.T) {
	var runs int
	if fmt.Sscan(os.Getenv("REXMAIL_LOAD_RUNS"), &runs); runs == 0 {
		t.Skip("set REXMAIL_LOAD_RUNS to measure")
	}
	small := devimap.Provider
	small.Messages = 1000
	newest := fmt.Sprintf("Message %d ", small.Messages)
	narrow := rexplugin.Size{Columns: 80, Rows: 24}
	message := fmt.Sprintf(`{"message":{"account":"a0","folder":"INBOX","uidvalidity":1,"uid":%d},"view":"reader"}`, small.Messages-3)
	// outcome prints what the first line of the pane becomes until it is want.
	outcome := func(what string, l loading, want string, limit time.Duration) {
		last := ""
		for over := time.After(limit); ; {
			lines := strings.Split(l.screen(), "\n")
			if now := strings.TrimSpace(lines[1]); now != last && now != "" {
				last = now
				fmt.Printf("%-24s %7.1f s  %.90s\n", what, time.Since(l.began).Seconds(), now)
			}
			if strings.Contains(l.screen(), want) {
				return
			}
			select {
			case f := <-l.posted:
				f()
			case <-over:
				fmt.Printf("%-24s %7.1f s  gave up waiting for it\n", what, time.Since(l.began).Seconds())
				return
			}
		}
	}
	for range runs {
		servers, configFile := farAccounts(t, 1, small)
		servers[0].StickSignIns(1)
		shared := &connections{}
		outcome("a sign-in is stuck", newBlock(shared, configFile, narrow, "", nil), newest, 4*time.Minute)

		servers, configFile = farAccounts(t, 1, small)
		shared = &connections{}
		first := newBlock(shared, configFile, narrow, "", nil)
		first.shows(t, "live")
		first.pump(2 * time.Second)
		servers[0].Mute()
		outcome("the network went dead", newBlock(shared, configFile, narrow, message, nil), "The body of", 4*time.Minute)

		busy := small
		busy.Search = 1500 * time.Millisecond
		servers, configFile = farAccounts(t, 1, busy)
		stop := make(chan struct{})
		go func() {
			for {
				select {
				case <-stop:
					return
				case <-time.After(700 * time.Millisecond):
					servers[0].Deliver("Newcomer")
				}
			}
		}()
		deep := strings.Replace(message, fmt.Sprint(small.Messages-3), fmt.Sprint(small.Messages-600), 1)
		outcome("mail keeps arriving", newBlock(&connections{}, configFile, narrow, deep, nil), "The body of", 150*time.Second)
		close(stop)
	}
}
