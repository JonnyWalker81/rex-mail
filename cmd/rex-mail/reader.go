package main

import (
	"rex-mail/internal/render"
	"rex-mail/internal/term"
	"rex-mail/internal/ui"
)

func layOut(cmd ui.LayOut) ui.Msg {
	doc := render.Text(cmd.Mail, render.TextOptions{Width: cmd.Width})
	for i, ref := range doc.Images {
		if ref.Data != nil {
			doc.Images[i].Data = term.Shrink(ref.Data, ref.Columns*cmd.Cell.Width, ref.Rows*cmd.Cell.Height)
		}
	}
	return ui.LaidOut{Request: cmd, Doc: doc}
}
