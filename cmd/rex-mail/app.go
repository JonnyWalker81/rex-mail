package main

import (
	"rex-mail/internal/rexplugin"
	"rex-mail/internal/term"
	"rex-mail/internal/ui"
)

// backend carries out the UI's commands. run is called off the app's goroutine,
// several at a time, and may block. It reports a failure as ui.Failed.
type backend interface {
	run(ui.Cmd) ui.Msg
}

// app is one inbox block: the UI between the terminal and the mail.
type app struct {
	post func(func())
	mail backend

	model    ui.Model
	size     term.Size
	decoder  term.Decoder
	renderer term.Renderer
}

func newApp(post func(func()), mail backend) *app {
	model, cmds := ui.New()
	a := &app{post: post, mail: mail, model: model}
	a.run(cmds)
	return a
}

func (a *app) Resize(size rexplugin.Size) {
	a.size = term.Size{Columns: size.Columns, Rows: size.Rows}
	a.renderer.Reset()
	a.update(ui.Resized{Size: a.size})
}

func (a *app) Input(data []byte) {
	for _, ev := range a.decoder.Feed(data) {
		a.update(ui.Input{Event: ev})
	}
}

func (a *app) Render() []byte {
	return a.renderer.Render(ui.View(a.model, a.size))
}

func (a *app) Close() {}

func (a *app) update(msg ui.Msg) {
	model, cmds := ui.Update(a.model, msg)
	a.model = model
	a.run(cmds)
}

func (a *app) run(cmds []ui.Cmd) {
	for _, cmd := range cmds {
		go func() {
			msg := a.mail.run(cmd)
			a.post(func() { a.update(msg) })
		}()
	}
}
