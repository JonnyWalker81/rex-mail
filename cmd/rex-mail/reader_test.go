package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"strings"
	"testing"
	"time"

	"rex-mail/internal/render"
	"rex-mail/internal/term"
	"rex-mail/internal/ui"
)

func TestOnePictureShownManyTimesIsDecodedOnce(t *testing.T) {
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewGray(image.Rect(0, 0, 4096, 4096))); err != nil {
		t.Fatal(err)
	}
	var html strings.Builder
	for i := range 100 {
		fmt.Fprintf(&html, `<img src="cid:big" width="%d">`, 16+i)
	}
	cmd := ui.LayOut{
		Mail:  render.Mail{HTML: html.String(), Inline: map[string][]byte{"big": picture.Bytes()}},
		Width: 80, Cell: term.CellSize{Width: 8, Height: 16},
	}
	start := time.Now()
	doc := layOut(context.Background(), cmd).(ui.LaidOut).Doc
	if took := time.Since(start); took > 8*time.Second {
		t.Errorf("laying out took %v", took)
	}
	for _, i := range []int{0, 99} {
		ref := doc.Images[i]
		config, err := png.DecodeConfig(bytes.NewReader(ref.Data))
		if err != nil || config.Width > ref.Columns*8 || config.Height > ref.Rows*16 {
			t.Errorf("picture %d is %dx%d for %dx%d cells: %v", i, config.Width, config.Height, ref.Columns, ref.Rows, err)
		}
	}
}
