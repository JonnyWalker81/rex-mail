package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"

	"rex-mail/internal/render"
	"rex-mail/internal/term"
)

// photographed is a picture of 20 columns and rows rows that can be read.
func photographed(rows int) []term.Image {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 20*8, rows*16))); err != nil {
		panic(err)
	}
	bands, err := term.Slice(b.Bytes(), term.CellSize{Width: 8, Height: 16})
	if err != nil {
		panic(err)
	}
	return bands
}

func at(url string, areas ...image.Rectangle) render.PictureLink {
	return render.PictureLink{URL: url, Areas: areas}
}

// pictureLinks are in cells of 8 by 16 pixels: one on line 1, two wrapped onto
// lines 3 and 4, and three on line 30, further down than the reader is high.
// They are not in the order that they are read in.
func pictureLinks() []render.PictureLink {
	return []render.PictureLink{
		at("https://example.net/three", image.Rect(0, 480, 80, 496)),
		at("https://example.com/one", image.Rect(16, 16, 48, 32)),
		at("https://example.org/two", image.Rect(80, 48, 160, 64), image.Rect(0, 64, 40, 80)),
	}
}

// pictureOn is a screen of size with the reader on the picture of a message,
// which has the links.
func pictureOn(t *testing.T, size term.Size, links []render.PictureLink) Model {
	t.Helper()
	m, _ := apply(loaded(size), named(tea.KeyEnter))
	m, cmds := apply(opened(m, "3", designed), key('v'))
	m, _ = apply(m, Rasterized{Request: rasterOf(t, cmds), Bands: photographed(40), Links: links})
	return m
}

// marked is, for each screen row on which the cursor changes a picture, the
// row and the first and last column that it changes.
func marked(m Model) []string {
	plain := m
	plain.open.mark = nil
	with, without := View(m, m.size), View(plain, m.size)
	var out []string
	for y := range m.size.Rows - 1 {
		first, last := -1, -1
		for x := range m.size.Columns {
			if with.Cell(x, y).Style.Fg != without.Cell(x, y).Style.Fg {
				if first < 0 {
					first = x
				}
				last = x
			}
		}
		if first >= 0 {
			out = append(out, fmt.Sprintf("%d:%d-%d", y, first, last))
		}
	}
	return out
}

func expectMarked(t *testing.T, m Model, want ...string) {
	t.Helper()
	if got := marked(m); !slices.Equal(got, want) {
		t.Errorf("the cursor is on %v, want %v\n%s", got, want, screen(m))
	}
}

var (
	tabKey  = named(tea.KeyTab)
	backTab = Input{tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}}
)

func TestTheLinkCursorOfAPicture(t *testing.T) {
	// A picture of 20 columns in a reader of 60 starts at column 20, under the
	// title.
	m := pictureOn(t, term.Size{Columns: 60, Rows: 12}, pictureLinks())
	expectLine(t, m, 11, "tab link")
	expectMarked(t, m)

	m, _ = apply(m, tabKey)
	expectLine(t, m, 11, "→ https://example.com/one")
	// The ring is a few pixels wider than the link.
	expectMarked(t, m, "1:21-26", "2:21-26", "3:21-26")
	m, _ = apply(m, tabKey)
	expectLine(t, m, 11, "→ https://example.org/two")
	expectMarked(t, m, "3:20-39", "4:20-39", "5:20-39", "6:20-39")

	// The third is off screen, and is scrolled to.
	m, _ = apply(m, tabKey)
	expectLine(t, m, 11, "→ https://example.net/three")
	expectMarked(t, m, "9:20-30", "10:20-30")
	m, _ = apply(m, tabKey)
	expectLine(t, m, 11, "→ https://example.com/one")
	m, _ = apply(m, backTab)
	expectLine(t, m, 11, "→ https://example.net/three")

	_, cmds := apply(m, named(tea.KeyEnter))
	expectCmds(t, cmds, OpenLink{URL: "https://example.net/three"})
	_, cmds = apply(m, key('o'))
	expectCmds(t, cmds, OpenLink{URL: "https://example.net/three"})
	_, cmds = apply(m, key('y'))
	expectCmds(t, cmds, Copy{Text: "https://example.net/three"})
}

func TestAClickOnALinkOfAPictureOpensIt(t *testing.T) {
	// The reader of a wide screen starts at column 23, and the picture is
	// centred in it.
	m := pictureOn(t, wide, pictureLinks())
	left := 23 + (100-23-20)/2
	m, cmds := apply(m, key('h'), clickAt(left+2, 10))
	expectCmds(t, cmds)
	m, cmds = apply(m, key('l'))
	top := m.layout(m.size).reader.y + titleRows
	m, cmds = apply(m, clickAt(left+2, top+1))
	expectCmds(t, cmds, OpenLink{URL: "https://example.com/one"})
	if marked(m) == nil {
		t.Error("the link that was clicked is not marked")
	}
	_, cmds = apply(m, clickAt(left+1, top+1))
	expectCmds(t, cmds)
	_, cmds = apply(m, clickAt(2, top+1))
	if slices.ContainsFunc(cmds, func(c Cmd) bool { _, ok := c.(OpenLink); return ok }) {
		t.Errorf("a click beside the reader opens %v", cmds)
	}
}

func TestAClickOnACellOfTwoLinksOpensTheOneWithMoreOfIt(t *testing.T) {
	less, more := "https://example.com/less", "https://example.com/more"
	for _, links := range [][]render.PictureLink{
		{at(less, image.Rect(0, 0, 3, 16)), at(more, image.Rect(3, 0, 8, 16))},
		{at(more, image.Rect(0, 0, 5, 16)), at(less, image.Rect(5, 0, 8, 16))},
	} {
		m := pictureOn(t, term.Size{Columns: 60, Rows: 12}, links)
		_, cmds := apply(m, clickAt(20, 1))
		expectCmds(t, cmds, OpenLink{URL: more})
	}
}

func TestTheCursorOfAPictureIsDrawnOnlyWhileTheReaderHasTheFocus(t *testing.T) {
	m, _ := apply(pictureOn(t, wide, pictureLinks()), tabKey)
	if marked(m) == nil {
		t.Fatalf("nothing is marked\n%s", screen(m))
	}
	m, _ = apply(m, key('h'))
	expectMarked(t, m)
}

func TestTheTextAndThePictureHaveCursorsOfTheirOwn(t *testing.T) {
	m, _ := reading(t)
	m, _ = apply(m, tabKey)
	expectLine(t, m, 11, "→ https://example.org/")
	m, cmds := apply(m, key('v'))
	m, _ = apply(m, Rasterized{Request: rasterOf(t, cmds), Bands: photographed(40), Links: pictureLinks()})
	expectMarked(t, m)
	m, _ = apply(m, tabKey, tabKey)
	expectLine(t, m, 11, "→ https://example.org/two")
	m, _ = apply(m, key('v'))
	expectLine(t, m, 11, "→ https://example.org/")
	if reversed(m) != "this" {
		t.Errorf("the text cursor is on %q", reversed(m))
	}
	m, _ = apply(m, key('v'))
	expectLine(t, m, 11, "→ https://example.org/two")
	expectMarked(t, m, "3:20-39", "4:20-39", "5:20-39", "6:20-39")
}

func TestTheCursorStaysWhenThePictureArrivesAgain(t *testing.T) {
	for name, again := range map[string]struct {
		url   string
		stays bool
	}{
		"the same link moved": {"https://example.com/one", true},
		"another link":        {"https://example.com/other", false},
	} {
		m, raster := unasked(t, false)
		m, _ = apply(m, Rasterized{Request: raster, Bands: photographed(8), Links: []render.PictureLink{
			at("https://example.com/one", image.Rect(16, 16, 48, 32))}})
		// Choosing the message loads its images, and the picture stays meanwhile.
		m, cmds := apply(m, named(tea.KeyEnter))
		loading := rasterOf(t, slices.DeleteFunc(cmds, func(c Cmd) bool { _, ok := c.(Rasterize); return !ok }))
		m, _ = apply(m, tabKey)
		expectLine(t, m, 15, "→ https://example.com/one")
		before := marked(m)
		if before == nil {
			t.Fatalf("nothing is marked while the images load\n%s", screen(m))
		}
		m, _ = apply(m, Rasterized{Request: loading, Bands: photographed(8), Links: []render.PictureLink{
			at(again.url, image.Rect(16, 64, 48, 80))}})
		_, opens := apply(m, key('o'))
		switch after := marked(m); {
		case !again.stays:
			if after != nil || len(opens) != 0 {
				t.Errorf("%s: marked %v, o gives %v", name, after, opens)
			}
		case after == nil || slices.Equal(after, before):
			t.Errorf("%s: marked %v, and %v before it moved", name, after, before)
		default:
			expectCmds(t, opens, OpenLink{URL: again.url})
		}
	}
}

func TestTheLinksOfAPictureInABlockOfOneMessage(t *testing.T) {
	m, _ := lonely(t, wide, true)
	m, _ = apply(m, MessageLoaded{Folder: "in", ID: m.open.row.ID, Mail: designed})
	m, cmds := apply(m, key('v'))
	m, _ = apply(m, Rasterized{Request: last(cmds).(Rasterize), Bands: photographed(8), Links: pictureLinks()[1:2]})
	m, _ = apply(m, tabKey)
	if marked(m) == nil {
		t.Errorf("nothing is marked\n%s", screen(m))
	}
	_, cmds = apply(m, key('o'))
	expectCmds(t, cmds, OpenLink{URL: "https://example.com/one"})
	_, cmds = apply(m, clickAt((100-20)/2+2, 1))
	expectCmds(t, cmds, OpenLink{URL: "https://example.com/one"})
}

func TestTheCursorFollowsItsLinkWhenThePictureHasOthers(t *testing.T) {
	first, chosen := at("https://example.com/first", image.Rect(16, 16, 48, 32)), at("https://example.com/chosen", image.Rect(16, 48, 48, 64))
	for name, again := range map[string]struct {
		links []render.PictureLink
		opens []Cmd
	}{
		"one more before it": {[]render.PictureLink{at("https://example.com/new", image.Rect(16, 0, 48, 16)), first, chosen}, []Cmd{OpenLink{URL: chosen.URL}}},
		"one fewer":          {[]render.PictureLink{chosen}, []Cmd{OpenLink{URL: chosen.URL}}},
		"without it":         {[]render.PictureLink{first}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			m, raster := unasked(t, false)
			m, _ = apply(m, Rasterized{Request: raster, Bands: photographed(8), Links: []render.PictureLink{first, chosen}})
			m, cmds := apply(m, named(tea.KeyEnter))
			loading := rasterOf(t, slices.DeleteFunc(cmds, func(c Cmd) bool { _, ok := c.(Rasterize); return !ok }))
			m, _ = apply(m, tabKey, tabKey)
			m, _ = apply(m, Rasterized{Request: loading, Bands: photographed(8), Links: again.links})
			if (marked(m) != nil) != (again.opens != nil) {
				t.Errorf("marked %v\n%s", marked(m), screen(m))
			}
			_, cmds = apply(m, key('o'))
			expectCmds(t, cmds, again.opens...)
		})
	}
}
