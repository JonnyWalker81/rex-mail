package main

import (
	"context"
	"errors"
	"time"

	"rex-mail/internal/mail"
	"rex-mail/internal/ui"
)

// watchDelay is how long a folder has to stay selected before it is watched.
// Moving down the folder list would otherwise sign in for each one passed.
const watchDelay = 300 * time.Millisecond

func (b *mailBackend) watcher(folder ui.FolderID) func(context.Context, func(ui.Msg)) {
	conn, epoch := b.conn, b.epoch
	return func(ctx context.Context, send func(ui.Msg)) {
		select {
		case <-time.After(watchDelay):
			// A folder of another account is replaced once folders arrive.
			if name, err := epoch.folder(folder); err == nil {
				watchFolder(ctx, conn, epoch, name, folder, send)
			}
		case <-ctx.Done():
		}
	}
}

// watchFolder tells send what happens to folder, which the server calls name,
// until ctx ends or the server refuses the watch. If conn is superseded, by
// another block's reload, it says that the mail changed, so that this block
// reloads too.
func watchFolder(ctx context.Context, conn *connection, e epoch, name string, folder ui.FolderID, send func(ui.Msg)) {
	stopped := func(err error) {
		send(ui.Watching{Folder: folder, State: ui.WatchOff, Why: "Live updates stopped. " + err.Error()})
	}
	live := func() {
		send(ui.Watching{Folder: folder, State: ui.WatchLive})
		// Anything may have happened while nobody was looking.
		send(ui.MailChanged{Folder: folder})
	}
	reconnecting := ui.Watching{Folder: folder, State: ui.WatchReconnecting}

	events, err := openWatch(ctx, conn,
		func() (<-chan mail.Event, error) { return conn.backend.Watch(ctx, name) },
		func() { send(reconnecting) })
	switch {
	case errors.Is(err, errOtherAccount):
		send(ui.MailChanged{Folder: folder})
		return
	case errors.Is(err, mail.ErrAuth), errors.Is(err, mail.ErrNotFound):
		stopped(err)
		return
	case err != nil:
		return
	}
	live()
	for event := range events {
		switch event := event.(type) {
		case mail.Arrived, mail.Expunged:
			send(ui.MailChanged{Folder: folder})
		case mail.FlagsChanged:
			send(ui.FlagsSeen{Folder: folder, ID: e.messageID(event.ID),
				Unread: !event.Flags.Has(mail.Seen), Flagged: event.Flags.Has(mail.Flagged)})
		case mail.Lost:
			send(reconnecting)
		case mail.Reset:
			live()
		case mail.Ended:
			stopped(event.Err)
		}
	}
	if conn.superseded.Load() {
		send(ui.MailChanged{Folder: folder})
	}
}

// openWatch opens a watch on conn, trying again while the server cannot be
// reached and calling waiting before each new attempt. It gives up when ctx
// ends, when the server refuses, and with errOtherAccount when conn is
// superseded.
func openWatch(ctx context.Context, conn *connection, open func() (<-chan mail.Event, error), waiting func()) (<-chan mail.Event, error) {
	for delay := time.Second; ; delay = min(2*delay, time.Minute) {
		events, err := open()
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case conn.superseded.Load():
			return nil, errOtherAccount
		case err == nil, errors.Is(err, mail.ErrAuth), errors.Is(err, mail.ErrNotFound):
			return events, err
		}
		waiting()
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}
