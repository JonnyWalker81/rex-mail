package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"

	"rex-mail/internal/remote"
	"rex-mail/internal/render"
	"rex-mail/internal/stopwatch"
	"rex-mail/internal/term"
	"rex-mail/internal/ui"
)

// layOut lays out a message and its source. ctx stops it.
func layOut(ctx context.Context, cmd ui.LayOut) ui.Msg {
	defer stopwatch.Start("lay a message out")()
	doc := render.Text(ctx, cmd.Mail, render.TextOptions{Width: cmd.Width, Remote: cmd.Remote})
	shrink(ctx, doc.Images, cmd.Cell)
	return ui.LaidOut{Request: cmd, Doc: doc, Source: render.Source(cmd.Raw, cmd.Width)}
}

// shrink scales each picture to the cells that show it, decoding those that are
// the same once.
func shrink(ctx context.Context, images []render.ImageRef, cell term.CellSize) {
	same := map[[sha256.Size]byte][]int{}
	for i, ref := range images {
		if ref.Data != nil {
			key := sha256.Sum256(ref.Data)
			same[key] = append(same[key], i)
		}
	}
	for _, at := range same {
		if ctx.Err() != nil {
			return
		}
		boxes := make([]image.Point, len(at))
		for j, i := range at {
			boxes[j] = image.Pt(images[i].Columns*cell.Width, images[i].Rows*cell.Height)
		}
		for j, data := range term.Shrink(images[at[0]].Data, boxes...) {
			images[at[j]].Data = data
		}
	}
}

// rasterize draws the HTML of a message in a headless browser. ctx stops it.
func rasterize(ctx context.Context, loader remote.Loader, cmd ui.Rasterize) ui.Msg {
	bands, links, err := draw(ctx, loader, cmd)
	return ui.Rasterized{Request: cmd, Bands: bands, Links: links, Err: err}
}

func draw(ctx context.Context, loader remote.Loader, cmd ui.Rasterize) ([]term.Image, []render.PictureLink, error) {
	browser, err := render.FindBrowser()
	if errors.Is(err, render.ErrNoBrowser) {
		return nil, nil, fmt.Errorf("%w. Install Google Chrome or Chromium, or set REXMAIL_BROWSER to one in the Rex server's environment", err)
	}
	if err != nil {
		return nil, nil, err
	}
	opts := render.RasterOptions{WidthPx: cmd.Width, Scale: cmd.Scale}
	if cmd.Remote {
		proxy, stop, err := loader.Proxy()
		if err != nil {
			return nil, nil, err
		}
		defer stop()
		opts.AllowRemote, opts.Proxy = true, proxy
	}
	shot, err := browser.Rasterize(ctx, []byte(cmd.Mail.HTML), cmd.Mail.Inline, opts)
	if err != nil {
		return nil, nil, err
	}
	bands, err := term.Slice(shot.PNG, cmd.Cell)
	return bands, shot.Links, err
}
