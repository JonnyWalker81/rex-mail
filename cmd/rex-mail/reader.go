package main

import (
	"rex-mail/internal/render"
	"rex-mail/internal/ui"
)

func layOut(cmd ui.LayOut) ui.Msg {
	return ui.LaidOut{Request: cmd, Doc: render.Text(cmd.Mail, render.TextOptions{Width: cmd.Width})}
}
