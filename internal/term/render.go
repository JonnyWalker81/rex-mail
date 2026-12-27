package term

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"
)

// setup is the state that a repaint puts the terminal in: the alternate screen,
// no cursor, no wrapping at the last column, and the input modes. Each part can
// be sent again.
const setup = "\x1b[?1049h\x1b[?25l\x1b[?7l" + inputModes

// Synchronized output: the terminal shows a frame only once all of it arrived.
const (
	beginFrame = "\x1b[?2026h"
	endFrame   = "\x1b[?2026l"
)

// Renderer turns screens into the bytes that change the terminal from the last
// screen to the next.
type Renderer struct {
	shown *Screen // nil when the terminal's content is unknown
	// stored has the images that were given to the terminal. It is false for
	// one that the terminal may have lost.
	stored map[uint32]bool
}

// Reset makes the next Render repaint everything and send its images again.
func (r *Renderer) Reset() {
	r.shown = nil
	for id := range r.stored {
		r.stored[id] = false
	}
}

// Render returns nil if next looks like the screen rendered before it and holds
// the same images.
func (r *Renderer) Render(next *Screen) []byte {
	var b bytes.Buffer
	b.WriteString(beginFrame)
	old := r.shown
	if old == nil || old.Size() != next.Size() {
		b.WriteString(setup + "\x1b[0m\x1b[2J")
		old = NewScreen(next.Size())
	}
	r.shown = next
	r.store(&b, next.images)

	var (
		size  = next.Size()
		at    = -1 // cell index of the cursor, or -1 if unknown
		style uv.Style
		link  uv.Link
	)
	for i := 0; i < size.Columns*size.Rows; i++ {
		x, y := i%size.Columns, i/size.Columns
		cell, was := next.Cell(x, y), old.Cell(x, y)
		width := max(cell.Width, 1)
		if cell == was { // Cell.Equal takes a palette colour for the RGB colour that it usually is
			i += width - 1
			continue
		}
		if at != i {
			fmt.Fprintf(&b, "\x1b[%d;%dH", y+1, x+1)
		}
		if cell.Style != style {
			style = cell.Style
			b.WriteString("\x1b[0m")
			if !style.IsZero() {
				b.WriteString(style.String())
			}
		}
		if cell.Link != link {
			link = cell.Link
			writeLink(&b, link.URL)
		}
		b.WriteString(cell.Content)
		// The terminal may count a wide or combined grapheme differently. Placing
		// the cursor again keeps such a difference inside its own cells.
		at = i + 1
		combined := utf8.RuneCountInString(cell.Content) > 1 && !strings.HasPrefix(cell.Content, string(placeholder))
		if width == 2 || combined || at%size.Columns == 0 {
			at = -1
		}
		i += width - 1
	}

	if b.Len() == len(beginFrame) {
		return nil
	}
	if link.URL != "" {
		writeLink(&b, "")
	}
	if !style.IsZero() {
		b.WriteString("\x1b[0m")
	}
	b.WriteString(endFrame)
	return b.Bytes()
}

// store writes what makes the terminal hold images and no others.
func (r *Renderer) store(b *bytes.Buffer, images []Image) {
	held := map[uint32]bool{}
	for _, img := range images {
		held[img.ID] = true
	}
	for _, id := range slices.Sorted(maps.Keys(r.stored)) {
		if !held[id] {
			b.Write(remove(id))
		}
	}
	for _, img := range images {
		if !r.stored[img.ID] {
			b.Write(img.Upload())
		}
	}
	r.stored = held
}

// writeLink starts an OSC 8 hyperlink, or ends the current one if url is empty.
func writeLink(b *bytes.Buffer, url string) {
	fmt.Fprintf(b, "\x1b]8;;%s\x1b\\", url)
}
