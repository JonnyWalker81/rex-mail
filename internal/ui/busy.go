package ui

import (
	"strings"
	"time"

	"rex-mail/internal/term"
)

// While a picture is drawn, a box in the reader moves, to show that the wait is
// for something.

const busyDelay = 80 * time.Millisecond

var busyDots = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// busy is the animation. One step at most is on its way.
type busy struct {
	step    int
	pending bool
}

// busyStep asks for the step after Step.
type busyStep struct{ Step int }

func (busyStep) msg() {}

// drawing is what the reader waits for, or "".
func (m Model) drawing() string {
	p, waiting := m.open.picture.(rendering)
	switch {
	case !waiting || m.mode != modePicture || m.open.mail.HTML == "":
		return ""
	case p.shape.remote && m.open.page.web:
		return "Loading images and drawing the mail"
	}
	return "Drawing the mail"
}

// animate asks for the next step while there is something to wait for.
func (m Model) animate() (Model, []Cmd) {
	if m.busy.pending || m.drawing() == "" {
		return m, nil
	}
	m.busy.pending = true
	return m, []Cmd{After{busyDelay, busyStep{m.busy.step}}}
}

func (m Model) stepped(msg busyStep) Model {
	if m.busy.pending && msg.Step == m.busy.step {
		m.busy = busy{step: m.busy.step + 1}
	}
	return m
}

// viewBusy draws the box in the middle of r, or in a small one, a line at its
// top.
func (m Model) viewBusy(r term.Region, what string) {
	dots := busyDots[m.busy.step%len(busyDots)]
	width := term.Width(what) + 8
	size := r.Size()
	if size.Columns < width+2 || size.Rows < 6 {
		banner(r, dots+" "+what+"…")
		return
	}
	box := r.Sub((size.Columns-width)/2, (size.Rows-4)/2, term.Size{Columns: width, Rows: 4})
	box.Fill(term.Style{})
	edge := strings.Repeat("─", width-2)
	side := term.Span{Text: "│", Style: focused}
	box.Print(0, 0, term.Span{Text: "╭" + edge + "╮", Style: focused})
	for y := 1; y <= 2; y++ {
		box.Print(0, y, side)
		box.Print(width-1, y, side)
	}
	box.Print(0, 3, term.Span{Text: "╰" + edge + "╯", Style: focused})
	box.Print(3, 1, term.Span{Text: dots, Style: focused}, term.Span{Text: " " + what, Style: bold})

	// A light runs along a line, to its end and back.
	track, light := width-6, 8
	way := track - light
	at := m.busy.step % (2 * way)
	at = min(at, 2*way-at)
	box.Print(3, 2, term.Span{Text: strings.Repeat("─", at), Style: dim},
		term.Span{Text: strings.Repeat("━", light), Style: focused},
		term.Span{Text: strings.Repeat("─", way-at), Style: dim})
}
