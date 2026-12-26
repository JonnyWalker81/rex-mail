package main

import (
	"context"
	"errors"
	"fmt"

	"rex-mail/internal/remote"
	"rex-mail/internal/render"
	"rex-mail/internal/term"
	"rex-mail/internal/ui"
)

// layOut lays out a message and its source. ctx stops it.
func layOut(ctx context.Context, cmd ui.LayOut) ui.Msg {
	doc := render.Text(ctx, cmd.Mail, render.TextOptions{Width: cmd.Width, Remote: cmd.Remote})
	for i, ref := range doc.Images {
		if ref.Data != nil {
			doc.Images[i].Data = term.Shrink(ref.Data, ref.Columns*cmd.Cell.Width, ref.Rows*cmd.Cell.Height)
		}
	}
	return ui.LaidOut{Request: cmd, Doc: doc, Source: render.Source(cmd.Raw, cmd.Width)}
}

// rasterize draws the HTML of a message in a headless browser. ctx stops it.
func rasterize(ctx context.Context, loader remote.Loader, cmd ui.Rasterize) ui.Msg {
	bands, err := draw(ctx, loader, cmd)
	return ui.Rasterized{Request: cmd, Bands: bands, Err: err}
}

func draw(ctx context.Context, loader remote.Loader, cmd ui.Rasterize) ([]term.Image, error) {
	browser, err := render.FindBrowser()
	if errors.Is(err, render.ErrNoBrowser) {
		return nil, fmt.Errorf("%w. Install Google Chrome or Chromium, or set REXMAIL_BROWSER to one in the Rex server's environment", err)
	}
	if err != nil {
		return nil, err
	}
	opts := render.RasterOptions{WidthPx: cmd.Width, Scale: cmd.Scale}
	if cmd.Remote {
		proxy, stop, err := loader.Proxy()
		if err != nil {
			return nil, err
		}
		defer stop()
		opts.AllowRemote, opts.Proxy = true, proxy
	}
	shot, err := browser.Rasterize(ctx, []byte(cmd.Mail.HTML), cmd.Mail.Inline, opts)
	if err != nil {
		return nil, err
	}
	return term.Slice(shot, cmd.Cell)
}
