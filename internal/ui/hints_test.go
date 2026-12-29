package ui

import (
	"fmt"
	"image"
	"maps"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"rex-mail/internal/render"
	"rex-mail/internal/term"
)

func TestHintLabels(t *testing.T) {
	for n, lengths := range map[int]map[int]int{
		1: {1: 1}, 9: {1: 9}, 10: {1: 8, 2: 2}, 81: {2: 81}, 82: {2: 80, 3: 2}, 500: {2: 28, 3: 472},
	} {
		labels := hintLabels(n)
		got := map[int]int{}
		for i, label := range labels {
			got[len(label)]++
			if strings.Trim(label, "asdfghjkl") != "" {
				t.Errorf("%d: %q is not of the letters", n, label)
			}
			for j, other := range labels {
				if i != j && strings.HasPrefix(other, label) {
					t.Errorf("%d: %q starts %q", n, label, other)
				}
			}
			if i > 0 && label[0] == labels[i-1][0] {
				t.Errorf("%d: %q and %q are neighbours", n, labels[i-1], label)
			}
		}
		if len(labels) != n || !maps.Equal(got, lengths) {
			t.Errorf("%d labels of lengths %v, want %d of %v", len(labels), got, n, lengths)
		}
	}
}

// labels is the labels on screen, as "line:column text". They are the cells with
// a background that is a colour of its own.
func labels(m Model) []string {
	plain := m
	plain.overlay = nil
	with, without := View(m, m.size), View(plain, m.size)
	var out []string
	for y := range m.size.Rows - 1 {
		first, text := 0, ""
		for x := range m.size.Columns + 1 {
			label := x < m.size.Columns && with.Cell(x, y).Style.Bg != nil &&
				with.Cell(x, y).Style.Bg != without.Cell(x, y).Style.Bg
			switch {
			case label:
				if text == "" {
					first = x
				}
				text += with.Cell(x, y).Content
			case text != "":
				out = append(out, fmt.Sprintf("%d:%d %s", y, first, text))
				text = ""
			}
		}
	}
	return out
}

func expectLabels(t *testing.T, m Model, want ...string) {
	t.Helper()
	if got := labels(m); !slices.Equal(got, want) {
		t.Errorf("labels are %q, want %q\n%s", got, want, screen(m))
	}
}

// threeLinks is a message with one link on each of three lines.
var threeLinks = plainMail("https://example.com/one\n\nhttps://example.org/two\n\nhttps://example.net/three")

// labelled is a wide screen with mail open in the reader and f pressed.
func labelled(t *testing.T, mail render.Mail) Model {
	t.Helper()
	m, _ := apply(loaded(wide), named(tea.KeyEnter))
	m, _ = apply(opened(m, "3", mail), key('f'))
	return m
}

// many is a message with n links, "link 0" the first, one under another.
func many(n int) render.Mail {
	var out []string
	for i := range n {
		out = append(out, fmt.Sprintf("https://example.com/%d", i))
	}
	return plainMail(strings.Join(out, "\n"))
}

func TestFLabelsTheLinksOfTheTextAndALabelOpens(t *testing.T) {
	// The text of the reader starts at column 24, under two lines of header.
	m := labelled(t, threeLinks)
	expectLabels(t, m, "10:24 a", "12:24 s", "14:24 d")
	expectLine(t, m, 15, "type a label to open  esc cancel")
	cell := View(m, m.size).Cell(24, 10)
	if cell.Style.Attrs&uv.AttrBold == 0 || cell.Style.Fg == nil {
		t.Errorf("a label looks like %+v", cell.Style)
	}
	for _, typed := range []rune{'s', 'S'} {
		next, cmds := apply(m, key(typed))
		expectCmds(t, cmds, OpenLink{URL: "https://example.org/two"})
		expectLabels(t, next)
		expectLine(t, next, 15, "Opening https://example.org/two")
		if got := reversed(next); got != "https://example.org/two" {
			t.Errorf("the cursor is on %q", got)
		}
	}
}

func TestYCopiesByLabelWithNoLinkChosen(t *testing.T) {
	m, _ := apply(loaded(wide), named(tea.KeyEnter))
	m, cmds := apply(opened(m, "3", threeLinks), key('y'))
	expectCmds(t, cmds)
	expectLine(t, m, 15, "type a label to copy  esc cancel")
	m, cmds = apply(m, key('d'))
	expectCmds(t, cmds, Copy{Text: "https://example.net/three"})
	// The link is chosen now, and y copies it.
	_, cmds = apply(m, key('y'))
	expectCmds(t, cmds, Copy{Text: "https://example.net/three"})
}

// tenLinks is a screen that has the ten links of many(10) labelled.
func tenLinks(t *testing.T) Model {
	t.Helper()
	m, _ := apply(loaded(term.Size{Columns: 100, Rows: 30}), named(tea.KeyEnter))
	m, _ = apply(opened(m, "3", many(10)), key('f'))
	return m
}

func TestLabelsOfTwoLetters(t *testing.T) {
	m := tenLinks(t)
	all := []string{"15:24 aa", "16:24 s", "17:24 d", "18:24 f", "19:24 g", "20:24 h", "21:24 j", "22:24 k", "23:24 l", "24:24 as"}
	expectLabels(t, m, all...)
	m, cmds := apply(m, key('a'))
	expectCmds(t, cmds)
	// Those that start with what was typed stay, and the typed letter is dim.
	expectLabels(t, m, "15:24 aa", "24:24 as")
	drawn := View(m, m.size)
	if drawn.Cell(24, 15).Style.Attrs&uv.AttrFaint == 0 || drawn.Cell(25, 15).Style.Attrs&uv.AttrFaint != 0 {
		t.Errorf("the typed letter is not the dim one")
	}
	back, _ := apply(m, named(tea.KeyBackspace))
	expectLabels(t, back, all...)
	_, cmds = apply(m, key('s'))
	expectCmds(t, cmds, OpenLink{URL: "https://example.com/9"})
	// With no letter to take back, backspace leaves, and so does it with Alt.
	for _, leave := range []Msg{named(tea.KeyBackspace), Input{tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModAlt}}} {
		from := back
		if leave != named(tea.KeyBackspace) {
			from = m
		}
		gone, cmds := apply(from, leave)
		expectCmds(t, cmds)
		expectLabels(t, gone)
	}
}

func TestAKeyThatNoLabelAsksForDoesNothingButCloseThem(t *testing.T) {
	m := labelled(t, threeLinks)
	for _, msg := range []Msg{
		named(tea.KeyEscape), named(tea.KeyBackspace), named(tea.KeyEnter), named(tea.KeyTab), named(tea.KeyDown),
		key('e'), key('#'), key('q'), key('j'), key('m'), key('f'), key('g'), ctrl('r'), ctrl('d'),
		Input{tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl}}, Input{tea.KeyPressMsg{Code: 'a', Mod: tea.ModAlt}},
	} {
		next, cmds := apply(m, msg)
		expectCmds(t, cmds)
		closed, _ := apply(m, named(tea.KeyEscape))
		if next.overlay != nil || screen(next) != screen(closed) {
			t.Errorf("%v did something\n%s", msg, screen(next))
		}
	}
	// d is a label here, and on a screen with one link it is not.
	m = labelled(t, plainMail("https://example.com/one"))
	for _, r := range "ds" {
		next, cmds := apply(m, key(r))
		expectCmds(t, cmds)
		expectLabels(t, next)
		expectScreenHas(t, next, "Notes on the engine")
	}
}

func TestAClickClosesTheLabelsAndTheWheelDoesNot(t *testing.T) {
	m := labelled(t, many(30))
	before := labels(m)
	scrolled, cmds := apply(m, wheelAt(40, 12, 1))
	expectCmds(t, cmds)
	expectLabels(t, scrolled, before...)
	clicked, cmds := apply(m, clickAt(24, 10))
	expectCmds(t, cmds)
	expectLabels(t, clicked)
}

// labelAt is the cell of a label, as labels gives it.
func labelAt(label string) (x, y int) {
	fmt.Sscanf(label, "%d:%d", &y, &x)
	return x, y
}

func TestLinksOffScreenHaveNoLabel(t *testing.T) {
	m := labelled(t, many(30))
	if got := len(labels(m)); got != 5 {
		t.Errorf("%d labels, want 5\n%s", got, screen(m))
	}
	m, _ = apply(m, key('\x1b'), key('G'), key('f'))
	got := labels(m)
	if len(got) == 0 {
		t.Fatalf("no labels\n%s", screen(m))
	}
	_, cmds := apply(m, key('a'))
	x, y := labelAt(got[0])
	if y != 8 || x != 24 {
		t.Errorf("the first label is at %d, %d", x, y)
	}
	expectCmds(t, cmds, OpenLink{URL: fmt.Sprintf("https://example.com/%d", 30-len(got))})
}

func TestALinkCutOffAtTheSideHasNoLabel(t *testing.T) {
	m, _ := apply(loaded(wide), named(tea.KeyEnter))
	m = opened(m, "3", plainMail("https://example.com/one and then further https://example.org/far"))
	// Until the text is laid out again, it is cut.
	m, _ = apply(m, Resized{Size: term.Size{Columns: 40, Rows: 16}}, key('f'))
	if got := labels(m); len(got) != 1 {
		t.Errorf("labels are %q\n%s", got, screen(m))
	}
}

func TestFWithNoLinksOnScreenSaysSo(t *testing.T) {
	for name, keys := range map[string][]Msg{
		"a message without links": {named(tea.KeyEnter)},
		"the source":              {named(tea.KeyEnter), key('S')},
	} {
		m, _ := apply(loaded(wide), keys...)
		mail := plainMail("Nothing to follow.")
		if name == "the source" {
			mail = threeLinks
		}
		m = opened(m, "3", mail)
		for _, r := range "fy" {
			next, cmds := apply(m, key(r))
			expectCmds(t, cmds)
			expectLine(t, next, 15, "No links on screen.")
			// The next key is not taken for a label.
			_, cmds = apply(next, key('s'))
			if len(notLater(cmds)) == 0 {
				t.Errorf("%s: s does nothing after %c", name, r)
			}
		}
	}
}

// lonelyLinks is a block of one message with three links.
func lonelyLinks(t *testing.T) Model {
	t.Helper()
	m, _ := lonely(t, wide, false)
	// The message is laid out again only at another width.
	m, cmds := apply(m, MessageLoaded{Folder: "in", ID: m.open.row.ID, Mail: threeLinks},
		Resized{Size: term.Size{Columns: 101, Rows: 16}})
	return laidOut(m, cmds)
}

func TestLinksOfABlockOfOneMessageHaveLabels(t *testing.T) {
	m, _ := apply(lonelyLinks(t), key('f'))
	got := labels(m)
	if len(got) != 3 {
		t.Fatalf("labels are %q\n%s", got, screen(m))
	}
	_, cmds := apply(m, key('s'))
	expectCmds(t, cmds, OpenLink{URL: "https://example.org/two"})
	_, cmds = apply(m, key('e'))
	expectCmds(t, cmds)
}

func TestLabelsOfAPicture(t *testing.T) {
	// A picture of 20 columns in the reader of a wide screen starts at column 51,
	// under the title. The third link is off screen.
	m := pictureOn(t, wide, pictureLinks())
	m, _ = apply(m, key('f'))
	top := m.layout(m.size).reader.y + titleRows
	expectLabels(t, m, fmt.Sprintf("%d:53 a", top+1), fmt.Sprintf("%d:61 s", top+3))
	next, cmds := apply(m, key('s'))
	expectCmds(t, cmds, OpenLink{URL: "https://example.org/two"})
	if marked(next) == nil {
		t.Errorf("nothing is marked\n%s", screen(next))
	}
}

func TestLabelsDoNotCoverEachOther(t *testing.T) {
	// Three links start on one cell, and two on the last cells of the line.
	links := []render.PictureLink{
		at("https://example.com/1", image.Rect(16, 0, 20, 16)),
		at("https://example.com/2", image.Rect(20, 0, 22, 16)),
		at("https://example.com/3", image.Rect(22, 0, 24, 16)),
		at("https://example.com/4", image.Rect(152, 16, 156, 32)),
		at("https://example.com/5", image.Rect(156, 16, 160, 32)),
	}
	m := pictureOn(t, term.Size{Columns: 60, Rows: 12}, links)
	m, _ = apply(m, key('f'))
	expectLabels(t, m, "1:22 asd", "2:38 gf")
	// Those that touch differ in colour.
	s := View(m, m.size)
	for _, x := range []int{22, 23} {
		if s.Cell(x, 1).Style.Bg == s.Cell(x+1, 1).Style.Bg {
			t.Errorf("the labels at %d and %d read as one", x, x+1)
		}
	}
	if s.Cell(38, 2).Style.Bg == s.Cell(39, 2).Style.Bg {
		t.Error("the labels at the end of the line read as one")
	}
	_, cmds := apply(m, key('d'))
	expectCmds(t, cmds, OpenLink{URL: "https://example.com/3"})
	_, cmds = apply(m, key('f'))
	expectCmds(t, cmds, OpenLink{URL: "https://example.com/4"})
	_, cmds = apply(m, key('g'))
	expectCmds(t, cmds, OpenLink{URL: "https://example.com/5"})
}

// labelledPicture is a picture with a label on its one link, and the picture
// that takes its place, with the link somewhere else.
func labelledPicture(t *testing.T) (Model, Msg) {
	t.Helper()
	m, raster := unasked(t, false)
	m, _ = apply(m, Rasterized{Request: raster, Bands: photographed(8), Links: pictureLinks()[1:2]})
	m, cmds := apply(m, named(tea.KeyEnter))
	loading := rasterOf(t, slices.DeleteFunc(cmds, func(c Cmd) bool { _, ok := c.(Rasterize); return !ok }))
	m, _ = apply(m, key('f'))
	return m, Rasterized{Request: loading, Bands: photographed(8), Links: []render.PictureLink{
		at("https://example.com/other", image.Rect(16, 64, 48, 80))}}
}

func TestLabelsGoWhenWhatTheyAreOnChanges(t *testing.T) {
	for name, change := range map[string]func() (Model, Msg){
		"a lower screen": func() (Model, Msg) {
			return labelled(t, threeLinks), Resized{Size: term.Size{Columns: 100, Rows: 12}}
		},
		"another message": func() (Model, Msg) {
			m, _ := apply(lonelyLinks(t), key('f'))
			other := alonePlace
			other.UID = 97
			return m, Go{Place: other}
		},
		"another picture": func() (Model, Msg) { return labelledPicture(t) },
	} {
		t.Run(name, func(t *testing.T) {
			m, msg := change()
			if labels(m) == nil {
				t.Fatalf("no labels\n%s", screen(m))
			}
			m, _ = apply(m, msg)
			expectLabels(t, m)
			if strings.Contains(screen(m), "type a label") {
				t.Errorf("the bar still asks for a label\n%s", screen(m))
			}
		})
	}
}

func TestLabelsStayWhenNothingUnderThemChanges(t *testing.T) {
	m := labelled(t, threeLinks)
	before := labels(m)
	for _, msg := range []Msg{Noted{"Something else."}, Resized{Size: wide}, FoldersLoaded{Folders: folders}} {
		m, _ = apply(m, msg)
		expectLabels(t, m, before...)
	}
}

func TestTheLettersOfALabelThatWentRunNothing(t *testing.T) {
	m, picture := labelledPicture(t)
	m, _ = apply(m, picture)
	expectLine(t, m, 15, "The links moved. Press f again.")
	// a is the label that was there, and would change the account.
	next, cmds := apply(m, key('a'))
	expectCmds(t, cmds)
	if next.overlay != nil {
		t.Errorf("a opened something\n%s", screen(next))
	}
	// Only the letters that were still to come are taken.
	_, cmds = apply(next, key('s'))
	if len(notLater(cmds)) == 0 {
		t.Error("s does nothing")
	}
	again, _ := apply(m, key('f'))
	if labels(again) == nil {
		t.Errorf("f does not label again\n%s", screen(again))
	}
	// Any other key ends it, and so does a click.
	for name, msg := range map[string]Msg{"e": key('e'), "a click": clickAt(40, 9)} {
		_, cmds = apply(m, msg, key('s'))
		if len(notLater(cmds)) == 0 {
			t.Errorf("s does nothing after %s", name)
		}
	}

	// With one of two letters typed, one is still to come.
	m = tenLinks(t)
	m, _ = apply(m, key('a'), Resized{Size: term.Size{Columns: 100, Rows: 16}})
	m, cmds = apply(m, key('s'))
	expectCmds(t, cmds)
	_, cmds = apply(m, key('s'))
	if len(notLater(cmds)) == 0 {
		t.Error("the second s does nothing")
	}
}

// misled is a message whose first link goes elsewhere than its words say.
var misled = render.Mail{HTML: `<p><a href="https://evil.example.net/login">https://bank.example.org</a></p>`}

const warning = "Not what it says: → https://evil.example.net/login   enter open"

func TestALabelOfAMisleadingLinkOnlyChoosesIt(t *testing.T) {
	text := labelled(t, misled)
	picture := pictureOn(t, wide, []render.PictureLink{
		{URL: "https://evil.example.net/login", Areas: []image.Rectangle{image.Rect(16, 16, 48, 32)}, Misleading: true}})
	picture, _ = apply(picture, key('f'))
	for name, m := range map[string]Model{"text": text, "picture": picture} {
		m, cmds := apply(m, key('a'))
		expectCmds(t, cmds)
		expectLine(t, m, 15, warning)
		if name == "picture" && marked(m) == nil {
			t.Errorf("nothing is marked\n%s", screen(m))
		}
		_, cmds = apply(m, named(tea.KeyEnter))
		expectCmds(t, cmds, OpenLink{URL: "https://evil.example.net/login"})
		_, cmds = apply(m, key('o'))
		expectCmds(t, cmds, OpenLink{URL: "https://evil.example.net/login"})
	}
}

func TestAClickOnAMisleadingLinkOfAPictureOnlyChoosesIt(t *testing.T) {
	m := pictureOn(t, wide, []render.PictureLink{
		{URL: "https://evil.example.net/login", Areas: []image.Rectangle{image.Rect(16, 16, 48, 32)}, Misleading: true}})
	click := clickAt(23+(100-23-20)/2+2, m.layout(m.size).reader.y+titleRows+1)
	m, cmds := apply(m, click)
	expectCmds(t, cmds)
	expectLine(t, m, 15, warning)
	// Nor does a second click, which takes away what covers the warning.
	m, _ = apply(m, Opened{URL: "https://example.com/honest"})
	m, cmds = apply(m, click)
	expectCmds(t, cmds)
	expectLine(t, m, 15, warning)
	_, cmds = apply(m, named(tea.KeyEnter))
	expectCmds(t, cmds, OpenLink{URL: "https://evil.example.net/login"})
}

func TestAClickOnAMisleadingLinkOfTheTextOpensIt(t *testing.T) {
	m, _ := apply(loaded(wide), named(tea.KeyEnter))
	m = opened(m, "3", misled)
	_, cmds := apply(m, clickAt(24, 10))
	expectCmds(t, cmds, OpenLink{URL: "https://evil.example.net/login"})
}

// The browser sees words that a mail hides by making them see-through, and the
// text view does not.
func TestTheWordsOfTheTextCountForThePicture(t *testing.T) {
	mail := render.Mail{HTML: `<a href="https://evil.example.net/login">bank.example.org<span style="opacity:0">x</span></a>`}
	m, _ := apply(loaded(wide), named(tea.KeyEnter))
	m, cmds := apply(opened(m, "3", mail), key('v'))
	m, _ = apply(m, Rasterized{Request: rasterOf(t, cmds), Bands: photographed(8), Links: []render.PictureLink{
		at("https://evil.example.net/login", image.Rect(16, 16, 48, 32))}})
	m, cmds = apply(m, key('f'), key('a'))
	expectCmds(t, cmds)
	expectLine(t, m, 15, warning)
}

func TestTheWarningKeepsTheHostOnANarrowScreen(t *testing.T) {
	m, _ := apply(loaded(term.Size{Columns: 44, Rows: 12}), named(tea.KeyEnter))
	m, _ = apply(opened(m, "3", misled), key('f'), key('a'))
	expectLine(t, m, 11, "→ …evil.example.net")
}

func TestALabelOfAPictureIsOnTheLineThatItsLinkIsMostlyIn(t *testing.T) {
	m := pictureOn(t, term.Size{Columns: 60, Rows: 12}, []render.PictureLink{
		at("https://example.com/upper", image.Rect(0, 4, 40, 22)),
		at("https://example.com/lower", image.Rect(0, 44, 40, 62)),
	})
	m, _ = apply(m, key('f'))
	expectLabels(t, m, "1:20 a", "4:20 s")
}

func TestTheNoteStaysForTheLettersOfALabelThatWent(t *testing.T) {
	m, picture := labelledPicture(t)
	m, _ = apply(m, picture, key('a'))
	expectLine(t, m, 15, "The links moved. Press f again.")
	// F labels nothing, but may have been meant for a label.
	m, picture = labelledPicture(t)
	m, cmds := apply(m, picture)
	m, cmds = apply(m, key('F'))
	expectCmds(t, cmds)
	expectLine(t, m, 15, "The links moved. Press f again.")

	// The f of a label of two letters does not label the links again, for its
	// second letter would follow one of the new labels.
	m, _ = apply(tenLinks(t), Resized{Size: term.Size{Columns: 100, Rows: 16}})
	m, cmds = apply(m, key('f'), key('s'))
	expectCmds(t, cmds)
	expectLabels(t, m)
	m, _ = apply(m, key('f'))
	if labels(m) == nil {
		t.Errorf("f does not label again\n%s", screen(m))
	}

	m, _ = apply(loaded(wide), named(tea.KeyEnter))
	m, _ = apply(opened(m, "3", threeLinks), key('y'), Resized{Size: term.Size{Columns: 100, Rows: 12}})
	expectLine(t, m, 11, "The links moved. Press y again.")
}

// A link that wraps in a table is two, so another width moves the numbers.
func TestTheCursorOfTheTextStaysOnItsLinkInAnotherLayout(t *testing.T) {
	long := "<a href=\"https://example.com/long\">" + strings.Repeat("words of a long link ", 5) + "</a>"
	mail := render.Mail{HTML: `<table border="1"><tr><td>` + long + `</td><td>` + strings.Repeat("beside it ", 12) + `</td></tr></table>` + misled.HTML}
	m, _ := apply(loaded(term.Size{Columns: 300, Rows: 40}), named(tea.KeyEnter))
	m = opened(m, "3", mail)
	before := len(m.links())
	m, _ = apply(m, key('f'), key('s'))
	expectLine(t, m, 39, warning)
	m, cmds := apply(m, Resized{Size: term.Size{Columns: 110, Rows: 40}})
	m = laidOut(m, cmds)
	if len(m.links()) == before {
		t.Fatalf("still %d links, so nothing moved", before)
	}
	expectLine(t, m, 39, warning)
	_, cmds = apply(m, named(tea.KeyEnter))
	expectCmds(t, cmds, OpenLink{URL: "https://evil.example.net/login"})
}

func TestTheBarKeepsTheEndOfALongMailAddress(t *testing.T) {
	to := "mailto:help-bank.example.org-" + strings.Repeat("a", 90) + "@evil.example.net"
	m := labelled(t, render.Mail{HTML: `<a href="` + to + `?subject=x">help@bank.example.org</a>`})
	m, cmds := apply(m, key('a'))
	expectCmds(t, cmds)
	expectLine(t, m, 15, "Not what it says: → …")
	expectLine(t, m, 15, "@evil.example.net")

	m, _ = apply(loaded(term.Size{Columns: 26, Rows: 12}), named(tea.KeyEnter))
	m, _ = apply(opened(m, "3", misled), key('f'), key('a'))
	expectLine(t, m, 11, "! → …evil.example.net")
}

func TestAMisleadingLinkOpensOnlyOnceItsWarningIsOnScreen(t *testing.T) {
	const url = "https://evil.example.net/login"
	enter := named(tea.KeyEnter)
	chosen, _ := apply(labelled(t, misled), key('a'))
	for name, over := range map[string]Msg{
		"a link that opened late": Opened{URL: "https://example.com/honest"},
		"a notice":                Noted{"Something else."},
	} {
		m, _ := apply(chosen, over)
		m, cmds := apply(m, enter)
		expectCmds(t, cmds)
		expectLine(t, m, 15, warning)
		_, cmds = apply(m, enter)
		if len(cmds) != 1 || cmds[0] != Cmd(OpenLink{URL: url}) {
			t.Errorf("after %s, enter on the warning gives %v", name, cmds)
		}
	}

	// A send that can be taken back gives way to the warning.
	m := labelled(t, misled)
	m.outbox = []Outgoing{{ID: "a", State: OutgoingQueued, Wait: 9}}
	m, _ = apply(m, named(tea.KeyEscape))
	expectLine(t, m, 15, "Sending in 9s")
	m, _ = apply(m, key('f'), key('a'))
	expectLine(t, m, 15, warning)
}
