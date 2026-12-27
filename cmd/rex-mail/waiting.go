package main

import (
	"context"
	"sync"
	"time"

	"rex-mail/internal/mail"
	"rex-mail/internal/ui"
)

const (
	// quietFor is how long a block says no more than that it is loading.
	quietFor = 2 * time.Second
	// apart is the longest pause between commands that are one wait to the user.
	apart = 100 * time.Millisecond
)

// waiting tells a block what its commands wait for, once they have taken a
// while.
type waiting struct {
	tell func(ui.Msg)

	mu    sync.Mutex
	began time.Time // when the commands that follow on each other did
	ended time.Time
	what  string // "" while none runs
	told  bool
}

// start is called before a command. Calls made with the context say what they
// wait for, until over is called.
func (w *waiting) start(ctx context.Context) (_ context.Context, over func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if time.Since(w.ended) > apart {
		w.began = time.Now()
	}
	timer := time.AfterFunc(time.Until(w.began.Add(quietFor)), func() { w.say(true) })
	progress := func(what string) {
		w.mu.Lock()
		w.what = what
		w.mu.Unlock()
		w.say(false)
	}
	return mail.WithProgress(ctx, progress), func() {
		timer.Stop()
		w.mu.Lock()
		defer w.mu.Unlock()
		w.ended, w.what = time.Now(), ""
		if w.told {
			w.told = false
			w.tell(ui.Waiting{})
		}
	}
}

// say tells the block what is waited for, if it is time to.
func (w *waiting) say(due bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.what != "" && (due || w.told || time.Since(w.began) >= quietFor) {
		w.told = true
		w.tell(ui.Waiting{For: w.what})
	}
}
