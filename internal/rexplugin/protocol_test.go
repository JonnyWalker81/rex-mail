package rexplugin

import (
	"reflect"
	"testing"
)

// The fixtures are lines that a real server sent, in order. They come from a
// throwaway server, and its stream tokens are replaced with zeros. Do the same
// with a new capture.
func TestDecodeRealServerMessages(t *testing.T) {
	const block = "block:01a2b3f6-62ca-7ef1-97da-9f63f796145b"
	want := []string{
		"rexplugin.Hello", "rexplugin.BlockCreate", "rexplugin.BlockEvent",
		"rexplugin.TerminalOpen", "rexplugin.BlockCall", "rexplugin.DataCancel", "rexplugin.BlockClose",
		"rexplugin.Stopping", "rexplugin.Shutdown",
	}
	var got []string
	for _, line := range fixtures(t) {
		msg, err := Decode(line)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, reflect.TypeOf(msg).String())
		switch m := msg.(type) {
		case BlockCreate:
			if m.ID != 1 || m.BlockID != block || m.Creator != "dev.rexmail" || m.Flavor != "inbox" {
				t.Errorf("block.create decoded to %+v", m)
			}
		case TerminalOpen:
			wantSize := Size{Columns: 80, Rows: 24, CellWidth: 8, CellHeight: 16}
			if m.ID != 2 || m.BlockID != block || m.StreamID != 1 || m.Size != wantSize || m.Token == "" {
				t.Errorf("terminal.open decoded to %+v", m)
			}
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("decoded %v, want %v", got, want)
	}
}

func TestDecodeToleratesUnknownTypes(t *testing.T) {
	msg, err := Decode([]byte(`{"type":"block.teleport","id":9,"extra":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if u, ok := msg.(Unsupported); !ok || u.ID != 9 || u.Type != "block.teleport" {
		t.Errorf("got %#v", msg)
	}
	if _, err := Decode([]byte("not json")); err == nil {
		t.Error("a line that is not JSON decoded")
	}
}
