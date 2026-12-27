package main

import (
	"context"
	"slices"
	"sync"
	"time"

	"rex-mail/internal/mail"
)

const (
	// keptMessages and keptBytes bound the messages kept for each account.
	keptMessages = 32
	keptBytes    = 8 << 20

	// recountPause is between counts that changes got in the way of.
	recountPause = 300 * time.Millisecond
)

// known is what the server has said of an account's mail, for a block to show
// at once while it asks again. It belongs to one connection, and is dropped
// with it when the account changes.
type known struct {
	mu       sync.Mutex
	folders  []mail.Folder // nil before they were listed
	lists    map[string]listing
	messages []mail.Message // the latest last

	// underWay and changed count the changes being made and made, which counts
	// taken meanwhile may or may not include.
	underWay, changed int
	counting          sync.Mutex // held by the recount in progress
	next              *recount   // the one after it, if anyone waits
}

// listing is the newest messages of a folder, newest first.
type listing struct {
	summaries []mail.Summary
	total     int
}

type recount struct {
	done    chan struct{}
	folders []mail.Folder
	err     error
}

func (k *known) folderList() []mail.Folder {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.folders
}

func (k *known) setFolders(folders []mail.Folder) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.folders = folders
}

func (k *known) list(folder string) (listing, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	l, ok := k.lists[folder]
	return l, ok
}

func (k *known) setList(folder string, l listing) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.lists == nil {
		k.lists = map[string]listing{}
	}
	k.lists[folder] = l
	for i := range k.messages {
		if j := slices.IndexFunc(l.summaries, func(s mail.Summary) bool { return s.ID == k.messages[i].ID }); j >= 0 {
			k.messages[i].Flags = l.summaries[j].Flags
		}
	}
}

func (k *known) message(id mail.MessageID) (mail.Message, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	i := slices.IndexFunc(k.messages, func(m mail.Message) bool { return m.ID == id })
	if i < 0 {
		return mail.Message{}, false
	}
	return k.messages[i], true
}

func (k *known) keep(m mail.Message) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.messages = append(slices.DeleteFunc(k.messages, func(old mail.Message) bool { return old.ID == m.ID }), m)
	size := 0
	for _, m := range k.messages {
		size += len(m.Raw)
	}
	for len(k.messages) > keptMessages || size > keptBytes {
		size -= len(k.messages[0].Raw)
		k.messages = slices.Delete(k.messages, 0, 1)
	}
}

// flags is what is known of the flags of a message.
func (k *known) flags(id mail.MessageID) (mail.Flags, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, s := range k.lists[id.Folder].summaries {
		if s.ID == id {
			return s.Flags, true
		}
	}
	for _, m := range k.messages {
		if m.ID == id {
			return m.Flags, true
		}
	}
	return 0, false
}

// changing makes a change with do, and has made note it in what is known.
func (k *known) changing(do func() error, made func(*known)) error {
	k.mu.Lock()
	k.underWay++
	k.mu.Unlock()
	err := do()
	k.mu.Lock()
	defer k.mu.Unlock()
	k.underWay--
	k.changed++
	if err == nil {
		made(k)
	}
	return err
}

// change makes a change to messages of one folder with do, and applies it to
// what is known of them.
func (k *known) change(do func() error, ids []mail.MessageID, apply func(*mail.Summary) (stays bool)) error {
	return k.changing(do, func(k *known) {
		folder := ids[0].Folder
		if l, ok := k.lists[folder]; ok {
			after := listing{total: l.total}
			for _, s := range l.summaries {
				if slices.Contains(ids, s.ID) && !apply(&s) {
					after.total--
					continue
				}
				after.summaries = append(after.summaries, s)
			}
			k.lists[folder] = after
		}
		for i := range k.messages {
			if slices.Contains(ids, k.messages[i].ID) {
				apply(&k.messages[i].Summary)
			}
		}
	})
}

// fetch is a message, which never changes under its ID, so one that is known is
// not asked for again.
func (c *connection) fetch(ctx context.Context, id mail.MessageID) (mail.Message, error) {
	message, ok := c.known.message(id)
	if ok && !c.superseded.Load() { // else Fetch fails, as it should
		return message, nil
	}
	message, err := c.backend.Fetch(ctx, id)
	if err == nil {
		c.known.keep(message)
	}
	return message, err
}

// setFlags adds and then removes flags of messages of one folder.
func (c *connection) setFlags(ctx context.Context, ids []mail.MessageID, add, remove mail.Flags) error {
	return c.known.change(func() error { return c.backend.SetFlags(ctx, ids, add, remove) }, ids, func(s *mail.Summary) bool {
		s.Flags = s.Flags&^remove | add
		return true
	})
}

// recounted lists the folders with their counts again. Those who ask while it
// is under way share the one after it, since what made them ask may be too late
// for it.
func (c *connection) recounted() ([]mail.Folder, error) {
	k := &c.known
	k.mu.Lock()
	r := k.next
	if r == nil {
		r = &recount{done: make(chan struct{})}
		k.next = r
		go c.recount(r)
	}
	k.mu.Unlock()
	<-r.done
	return r.folders, r.err
}

func (c *connection) recount(r *recount) {
	defer close(r.done)
	k := &c.known
	k.counting.Lock()
	defer k.counting.Unlock()
	k.mu.Lock()
	k.next = nil
	k.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	for {
		k.mu.Lock()
		before := k.changed
		k.mu.Unlock()
		r.folders, r.err = c.backend.Folders(ctx)
		k.mu.Lock()
		certain := k.underWay == 0 && k.changed == before
		k.mu.Unlock()
		if r.err != nil {
			return
		}
		if certain {
			k.setFolders(r.folders)
			return
		}
		time.Sleep(recountPause)
	}
}
