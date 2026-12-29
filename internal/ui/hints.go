package ui

import (
	"cmp"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"rex-mail/internal/render"
	"rex-mail/internal/term"
)

// Link hints label the links on screen, and typing a label follows its link.

const hintAlphabet = "asdfghjkl"

// A label stands out in any theme. Two that touch have different colours, for
// they would read as one.
var (
	hintStyle  = term.Style{Bold: true, FG: term.RGB(0, 0, 0), BG: term.RGB(255, 215, 0)}
	hintBeside = term.Style{Bold: true, FG: term.RGB(0, 0, 0), BG: term.RGB(135, 215, 255)}
)

// hints is the overlay while links have labels.
type hints struct {
	targets []hint // the labels on screen when it opened
	typed   string
	copying bool // a label copies its link, and does not open it
}

func (hints) overlay() {}

// hint is one label: the link that it stands for, and the cell of the reader's
// view that it is drawn on.
type hint struct {
	label        string
	link         int // from 1, as linkAt
	url          string
	line, column int
	beside       bool // it has the other colour than the label that it touches
}

// hintLabels is n labels, as short as they can be, none the start of another.
func hintLabels(n int) []string {
	labels := []string{""}
	for len(labels) < n || labels[0] == "" {
		shortest := labels[0]
		labels = labels[1:]
		for _, c := range hintAlphabet {
			labels = append(labels, shortest+string(c))
		}
	}
	labels = labels[:n]
	// One of each first letter in turn, so that neighbours differ in it.
	turn, started := map[string]int{}, map[byte]int{}
	for _, label := range labels {
		turn[label] = started[label[0]]
		started[label[0]]++
	}
	rank := func(label string) int { return strings.IndexByte(hintAlphabet, label[0]) }
	slices.SortFunc(labels, func(a, b string) int { return cmp.Or(turn[a]-turn[b], rank(a)-rank(b)) })
	return labels
}

// hintTargets is a label for each link on screen, on the first cell of it that
// shows, or as near on that line as the labels before it leave room.
func (m Model) hintTargets() []hint {
	top, bottom := m.top(), m.top()+m.height(PaneReader)
	width := m.layout(m.size).reader.size.Columns - 2*margin
	cell := shapeOf(m.open.picture).cell
	var pictured []render.PictureLink
	if bands := m.bands(); m.view() == modePicture {
		width = min(bands[0].Columns, m.layout(m.size).reader.size.Columns)
		pictured = m.drawn().links
	}
	var shown []hint
	for i, l := range m.links() {
		onScreen := func(a area) bool { return a.line >= top && a.line < bottom && a.from < width }
		if j := slices.IndexFunc(l.areas, onScreen); j >= 0 {
			t := hint{link: i + 1, url: l.url, line: l.areas[j].line, column: l.areas[j].from}
			// A link in a picture may only just reach into its first line, which
			// is then that of the text above it.
			if pictured != nil && t.line == pictured[i].Areas[0].Min.Y/cell.Height {
				first := pictured[i].Areas[0]
				if line := (first.Min.Y + cell.Height/2) / cell.Height; line*cell.Height < first.Max.Y && line < bottom {
					t.line = line
				}
			}
			shown = append(shown, t)
		}
	}
	if len(shown) == 0 {
		return nil
	}
	var out []hint
	taken := map[area]bool{} // one cell each
	for i, label := range hintLabels(len(shown)) {
		t := shown[i]
		column, ok := room(taken, t.line, t.column, len(label), width)
		if !ok {
			continue // the line is full of labels
		}
		for x := column; x < column+len(label); x++ {
			taken[area{t.line, x, x + 1}] = true
		}
		t.label, t.column = label, column
		out = append(out, t)
	}
	slices.SortFunc(out, func(a, b hint) int { return cmp.Or(a.line-b.line, a.column-b.column) })
	for i := 1; i < len(out); i++ {
		before := out[i-1]
		out[i].beside = before.line == out[i].line && before.column+len(before.label) == out[i].column && !before.beside
	}
	return out
}

// room is the column for a label of length cells on a line: the first free one
// from want on, or else the last free one before it.
func room(taken map[area]bool, line, want, length, width int) (int, bool) {
	free := func(column int) bool {
		for x := column; x < column+length; x++ {
			if taken[area{line, x, x + 1}] {
				return false
			}
		}
		return true
	}
	last := width - length
	for column := want; column <= last; column++ {
		if free(column) {
			return column, true
		}
	}
	for column := last; column >= 0; column-- {
		if free(column) {
			return column, true
		}
	}
	return 0, false
}

func (m Model) showHints(copying bool) (Model, []Cmd) {
	targets := m.hintTargets()
	if len(targets) == 0 {
		m.note = "No links on screen."
		return m, nil
	}
	m.overlay = hints{targets: targets, copying: copying}
	return m, nil
}

// typeLabel takes a key while links have labels. A key that no label asks for
// only takes them away, so that it never runs a command.
func (m Model) typeLabel(box hints, k tea.KeyPressMsg) (Model, []Cmd) {
	m.overlay = nil
	switch {
	case k.Mod&chord != 0:
		return m, nil
	case k.Code == tea.KeyBackspace && box.typed != "":
		box.typed = box.typed[:len(box.typed)-1]
		m.overlay = box
		return m, nil
	case len(k.Text) != 1:
		return m, nil
	}
	box.typed += strings.ToLower(k.Text)
	i := slices.IndexFunc(box.targets, func(t hint) bool { return strings.HasPrefix(t.label, box.typed) })
	switch {
	case i < 0:
		return m, nil
	case box.targets[i].label != box.typed:
		m.overlay = box
		return m, nil
	case box.copying:
		return m.selectLink(box.targets[i].link).copyFocused()
	}
	return m.followLink(box.targets[i].link, false)
}

// dropStaleHints takes the labels away when what they were put on has changed.
// The letters of the label that the user was about to type are then on their
// way still, and must not run as commands. The note stays until they are typed.
func (m Model) dropStaleHints() Model {
	box, ok := m.overlay.(hints)
	if !ok || slices.Equal(box.targets, m.hintTargets()) {
		return m
	}
	m.overlay = nil
	for _, t := range box.targets {
		m.stray = max(m.stray, len(t.label)-len(box.typed))
	}
	if m.note == "" {
		again := "f"
		if box.copying {
			again = "y"
		}
		m.note = "The links moved. Press " + again + " again."
	}
	return m
}

// isStray says whether k is a letter of a label that is gone. f is let through,
// which asks for the labels again, unless another letter would follow it.
func (m Model) isStray(k tea.KeyPressMsg) bool {
	letter := strings.ToLower(k.Text)
	return m.stray > 0 && m.overlay == nil && k.Mod&chord == 0 &&
		len(letter) == 1 && strings.Contains(hintAlphabet, letter) && (k.Text != "f" || m.stray > 1)
}

// viewHints draws the labels over the reader's view, of which r is the part
// below the title.
func (m Model) viewHints(r term.Region) {
	box, ok := m.overlay.(hints)
	if !ok {
		return
	}
	for _, t := range box.targets {
		if rest, ok := strings.CutPrefix(t.label, box.typed); ok {
			style := hintStyle
			if t.beside {
				style = hintBeside
			}
			typed := style
			typed.Bold, typed.Dim = false, true
			r.Print(m.indent()+t.column, t.line-m.top(), term.Span{Text: box.typed, Style: typed}, term.Span{Text: rest, Style: style})
		}
	}
}
