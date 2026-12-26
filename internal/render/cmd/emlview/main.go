// Command emlview prints how rex-mail renders a saved message:
//
//	go run ./internal/render/cmd/emlview file.eml [width]
//
// With -png it draws the HTML in a browser instead, width being in pixels.
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"os"
	"strconv"

	"rex-mail/internal/render"
	"rex-mail/internal/term"
)

func main() {
	light := flag.Bool("light", false, "assume a light background")
	plain := flag.Bool("plain", false, "print the text without styles or links")
	png := flag.String("png", "", "write a picture of the HTML to this file")
	flag.Parse()
	if err := run(flag.Args(), *light, *plain, *png); err != nil {
		fmt.Fprintln(os.Stderr, "emlview:", err)
		os.Exit(1)
	}
}

func run(args []string, light, plain bool, png string) error {
	width := 0
	if len(args) == 2 {
		var err error
		if width, err = strconv.Atoi(args[1]); err != nil {
			return err
		}
	} else if len(args) != 1 {
		return fmt.Errorf("usage: emlview [-light] [-plain] [-png out.png] file.eml [width]")
	}
	raw, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	m, err := render.Parse(raw)
	if err != nil {
		return err
	}

	if png != "" {
		return rasterize(m, png, width)
	}
	if width == 0 {
		width = 80
	}

	for _, from := range m.From {
		fmt.Printf("From: %s <%s>\n", from.Name, from.Email)
	}
	fmt.Printf("Subject: %s\n", m.Subject)
	for _, a := range m.Attachments {
		fmt.Printf("Attachment: %s (%s, %d bytes)\n", a.Name, a.Type, a.Size)
	}
	for _, notice := range m.Notices {
		fmt.Printf("Notice: %s\n", notice)
	}
	fmt.Println()

	for _, line := range render.Text(m, render.TextOptions{Width: width, Light: light}).Lines {
		for _, span := range line.Spans {
			if plain {
				fmt.Print(span.Text)
				continue
			}
			if span.Link != "" {
				fmt.Printf("\x1b]8;;%s\x1b\\", span.Link)
			}
			fmt.Print(sgr(span.Style), span.Text, "\x1b[0m")
			if span.Link != "" {
				fmt.Print("\x1b]8;;\x1b\\")
			}
		}
		fmt.Println()
	}
	return nil
}

func rasterize(m render.Mail, path string, width int) error {
	if m.HTML == "" {
		return fmt.Errorf("the message has no HTML")
	}
	browser, err := render.FindBrowser("")
	if err != nil {
		return err
	}
	picture, err := browser.Rasterize(context.Background(), []byte(m.HTML), m.Inline, render.RasterOptions{WidthPx: width})
	if err != nil {
		return err
	}
	return os.WriteFile(path, picture, 0o600)
}

// sgr is the sequence that term uses for a style, taken from the rendering of
// one cell.
func sgr(style term.Style) string {
	screen := term.NewScreen(term.Size{Columns: 1, Rows: 1})
	screen.All().Print(0, 0, term.Span{Text: "x", Style: style})
	out := (&term.Renderer{}).Render(screen)
	_, out, _ = bytes.Cut(out, []byte("\x1b[1;1H"))
	out, _, _ = bytes.Cut(out, []byte("x"))
	return string(out)
}
