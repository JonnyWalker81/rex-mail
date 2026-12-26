package main

import (
	"log"

	"rex-mail/internal/rexplugin"
	"rex-mail/internal/term"
)

// app is one inbox block.
type app struct {
	info rexplugin.BlockInfo
	log  *log.Logger

	size     rexplugin.Size
	decoder  term.Decoder
	renderer term.Renderer
	resized  bool
}

func (a *app) Resize(size rexplugin.Size) {
	a.size, a.resized = size, true
	a.renderer.Reset()
}

func (a *app) Input(data []byte) {
	for _, ev := range a.decoder.Feed(data) {
		// The terminal answers graphics commands on the input, which is the
		// only way to learn that it rejected an image. Keys are not logged.
		if reply, ok := ev.(term.GraphicsReply); ok {
			a.log.Printf("block %s: graphics reply %q", a.info.ID, reply.Reply)
		}
	}
}

func (a *app) Render() []byte {
	if !a.resized {
		return nil
	}
	a.resized = false
	screen, picture := inboxFrame(a.info.Flavor, a.size)
	// The picture goes after the frame, so that it lands on the screen that the
	// frame switched to.
	return append(a.renderer.Render(screen), picture...)
}

func (a *app) Close() {}
