package imap

import (
	"bytes"
	"net"
	"sync/atomic"
)

// wire is a connection that can reword the next command the client writes.
// imapclient has no way to send a search key it does not know, such as
// X-GM-RAW, or to leave out the CHARSET it adds.
type wire struct {
	net.Conn
	pending atomic.Pointer[[]edit]
}

// edit replaces the first occurrence of old.
type edit struct{ old, new string }

// next applies edits to the next write that holds the first one's old text,
// and returns a function that withdraws them.
func (w *wire) next(edits ...edit) (cancel func()) {
	w.pending.Store(&edits)
	return func() { w.pending.Store(nil) }
}

func (w *wire) Write(p []byte) (int, error) {
	edits := w.pending.Load()
	if edits == nil || !bytes.Contains(p, []byte((*edits)[0].old)) {
		return w.Conn.Write(p)
	}
	w.pending.Store(nil)
	out := p
	for _, e := range *edits {
		out = bytes.Replace(out, []byte(e.old), []byte(e.new), 1)
	}
	if _, err := w.Conn.Write(out); err != nil {
		return 0, err
	}
	return len(p), nil
}
