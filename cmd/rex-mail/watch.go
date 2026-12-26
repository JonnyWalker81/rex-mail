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
	server := b.server
	return func(ctx context.Context, send func(ui.Msg)) {
		select {
		case <-time.After(watchDelay):
			watchFolder(ctx, server, folder, send)
		case <-ctx.Done():
		}
	}
}

// watchFolder tells send what happens to folder until ctx ends or the server
// refuses the watch.
func watchFolder(ctx context.Context, server mail.Backend, folder ui.FolderID, send func(ui.Msg)) {
	stopped := func(err error) {
		send(ui.Watching{Folder: folder, State: ui.WatchOff, Why: "Live updates stopped. " + err.Error()})
	}
	live := func() {
		send(ui.Watching{Folder: folder, State: ui.WatchLive})
		// Anything may have happened while nobody was looking.
		send(ui.MailChanged{Folder: folder})
	}
	reconnecting := ui.Watching{Folder: folder, State: ui.WatchReconnecting}

	var events <-chan mail.Event
	for delay := time.Second; events == nil; delay = min(2*delay, time.Minute) {
		var err error
		events, err = server.Watch(ctx, string(folder))
		switch {
		case ctx.Err() != nil:
			return
		case errors.Is(err, mail.ErrAuth), errors.Is(err, mail.ErrNotFound):
			stopped(err)
			return
		case err != nil:
			send(reconnecting)
			select {
			case <-time.After(delay):
			case <-ctx.Done():
				return
			}
		}
	}
	live()
	for event := range events {
		switch event := event.(type) {
		case mail.Arrived, mail.Expunged:
			send(ui.MailChanged{Folder: folder})
		case mail.FlagsChanged:
			send(ui.FlagsSeen{Folder: folder, ID: uiID(event.ID),
				Unread: !event.Flags.Has(mail.Seen), Flagged: event.Flags.Has(mail.Flagged)})
		case mail.Lost:
			send(reconnecting)
		case mail.Reset:
			live()
		case mail.Ended:
			stopped(event.Err)
		}
	}
}
