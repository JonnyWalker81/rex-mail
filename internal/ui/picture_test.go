package ui

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"rex-mail/internal/render"
	"rex-mail/internal/term"
)

// pictured is a message with an image of 4 by 3 cells between two words.
var pictured = render.Mail{
	HTML:   `<p>before</p><p><img src="cid:a" width="32" height="48"></p><p>after</p><p>1</p><p>2</p><p>3</p><p>4</p>`,
	Inline: map[string][]byte{"a": onePixelTaller()},
}

func onePixelTaller() []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 2, 3))); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// imageRows is the screen rows that show cells of an image.
func imageRows(m Model) []int {
	s := View(m, m.size)
	var rows []int
	for y := range m.size.Rows {
		for x := range m.size.Columns {
			if strings.HasPrefix(s.Cell(x, y).Content, "\U0010EEEE") {
				rows = append(rows, y)
				break
			}
		}
	}
	return rows
}

func TestAnImageScrollsWithTheText(t *testing.T) {
	m, _ := apply(loaded(term.Size{Columns: 50, Rows: 8}), named(tea.KeyEnter))
	m = opened(m, "3", pictured)
	for _, step := range []struct {
		keys []Msg
		rows []int
	}{
		{nil, []int{5, 6}}, // under the header and "before"
		{[]Msg{key('j'), key('j')}, []int{3, 4, 5}},
		{[]Msg{key('j'), key('j'), key('j')}, []int{1, 2}},
		{[]Msg{key('G')}, nil},
	} {
		m, _ = apply(m, step.keys...)
		if got := imageRows(m); !slices.Equal(got, step.rows) {
			t.Errorf("after %v the image is on rows %v, want %v\n%s", step.keys, got, step.rows, screen(m))
		}
	}
}

func TestATerminalThatRefusesAnImageIsSaidSo(t *testing.T) {
	m, _ := apply(loaded(wide), Input{uv.KittyGraphicsEvent{Payload: []byte("OK")}})
	expectLine(t, m, 15, "j/k move")
	m, _ = apply(m, Input{uv.KittyGraphicsEvent{Payload: []byte("ENOSPC:no room")}})
	expectLine(t, m, 15, "could not show an image")
}

// designed is a message with both a text and HTML to draw.
var designed = render.Mail{HTML: `<h1>Heading</h1><p>Read <a href="https://example.org/">this</a>.</p>`}

var rawDesigned = []byte("Subject: Designed\r\nContent-Type: text/html\r\n\r\n" + designed.HTML)

// reading is a narrow screen with designed open, and the commands of its
// loading.
func reading(t *testing.T) (Model, []Cmd) {
	t.Helper()
	m, _ := apply(loaded(term.Size{Columns: 60, Rows: 12}), named(tea.KeyEnter))
	m, cmds := apply(m, MessageLoaded{Folder: "in", ID: "3", Mail: designed, Raw: rawDesigned})
	return laidOut(m, cmds), cmds
}

// rasterOf is the one Rasterize in cmds.
func rasterOf(t *testing.T, cmds []Cmd) Rasterize {
	t.Helper()
	cmds = notLater(cmds)
	if len(cmds) != 1 {
		t.Fatalf("commands are %#v, want one Rasterize", cmds)
	}
	raster, ok := cmds[0].(Rasterize)
	if !ok {
		t.Fatalf("command is %#v, want a Rasterize", cmds[0])
	}
	return raster
}

// bands is a picture of the rows, each image 20 cells wide.
func bands(rows ...int) []term.Image {
	var out []term.Image
	for _, r := range rows {
		out = append(out, term.Image{PNG: []byte("png"), Columns: 20, Rows: r})
	}
	return out
}

// shownBands is the image ID and image row of the first cell of each screen row
// that shows an image.
func shownBands(m Model) []string {
	s := View(m, m.size)
	var out []string
	for y := range m.size.Rows {
		for x := range m.size.Columns {
			cell := s.Cell(x, y)
			if marks := []rune(cell.Content); len(marks) == 3 && marks[0] == 0x10EEEE {
				for id := uint8(1); id < 20; id++ {
					if cell.Style.Fg == color.Color(color.RGBA{B: id, A: 0xFF}) {
						out = append(out, fmt.Sprintf("%d:%d", id, slices.Index([]rune{0x305, 0x30D, 0x30E, 0x310}, marks[1])))
					}
				}
				break
			}
		}
	}
	return out
}

func TestThePictureOfAMessage(t *testing.T) {
	m, _ := reading(t)
	expectLine(t, m, 11, "v picture")
	m, cmds := apply(m, key('v'))
	raster := rasterOf(t, cmds)
	// 60 columns of 8 pixels, at the size of the terminal's text.
	if raster.Width != 480 || raster.Scale != 1 || raster.Mail.HTML != designed.HTML {
		t.Errorf("asked for %v pixels at %v", raster.Width, raster.Scale)
	}
	expectScreenHas(t, m, "Drawing the mail")
	expectLine(t, m, 5, "Read this.")

	m, cmds = apply(m, Rasterized{Request: raster, Bands: bands(4, 4, 4)})
	expectCmds(t, cmds)
	// Ten rows: two bands of four and half of the third.
	if got, want := shownBands(m), []string{"1:0", "1:1", "1:2", "1:3", "2:0", "2:1", "2:2", "2:3", "3:0", "3:1"}; !slices.Equal(got, want) {
		t.Errorf("shown rows are %v, want %v\n%s", got, want, screen(m))
	}
	expectLine(t, m, 11, "v text")
	m, _ = apply(m, key('G'))
	if got := shownBands(m); got[0] != "1:2" || got[len(got)-1] != "3:3" {
		t.Errorf("at the bottom the rows are %v", got)
	}

	// The text is as it was left, and the picture is not drawn again.
	m, cmds = apply(m, key('v'))
	expectCmds(t, cmds)
	expectLine(t, m, 1, "Date:")
	if got := shownBands(m); got != nil {
		t.Errorf("the text shows the picture: %v", got)
	}
	m, cmds = apply(m, key('v'))
	expectCmds(t, cmds)
	if got := shownBands(m); got[0] != "1:2" {
		t.Errorf("the picture is back at %v", got)
	}

	// Another width needs another picture.
	m, cmds = apply(m, Resized{Size: term.Size{Columns: 40, Rows: 12}, Cell: term.CellSize{Width: 16, Height: 32}})
	var again []Cmd
	for _, cmd := range cmds {
		if r, ok := cmd.(Rasterize); ok {
			again = append(again, r)
		}
	}
	if r := rasterOf(t, again); r.Width != 320 || r.Scale != 2 {
		t.Errorf("asked for %v pixels at %v", r.Width, r.Scale)
	}
	expectScreenHas(t, m, "Drawing the mail")
	// The picture that was asked for before comes too late.
	m, _ = apply(m, Rasterized{Request: raster, Bands: bands(4)})
	expectScreenHas(t, m, "Drawing the mail")
}

func TestThePictureIsChosenForEveryMessage(t *testing.T) {
	m, _ := reading(t)
	m, _ = apply(m, key('v'), key('h'), key('j'), named(tea.KeyEnter))
	_, cmds := apply(m, MessageLoaded{Folder: "in", ID: "2", Mail: designed})
	if cmds = notLater(cmds); len(cmds) != 2 || cmds[1].(Rasterize).ID != "2" {
		t.Errorf("commands for the next message are %#v", cmds)
	}
	// One without HTML shows its text, and says why. The choice stays.
	plain := opened(m, "2", plainMail("Just words."))
	expectLine(t, plain, 3, "Just words.")
	expectLine(t, plain, 11, "no picture")
	plain, cmds = apply(plain, key('v'))
	expectCmds(t, cmds)
	expectLine(t, plain, 11, "This message has no HTML, so there is no picture of it.")
	_, cmds = apply(plain, key('h'), key('j'), named(tea.KeyEnter), MessageLoaded{Folder: "in", ID: "1", Mail: designed})
	if cmds = notLater(cmds); len(cmds) != 2 || cmds[1].(Rasterize).ID != "1" {
		t.Errorf("commands for a message with HTML are %#v", cmds)
	}
}

func TestAPictureThatFails(t *testing.T) {
	m, _ := reading(t)
	m, cmds := apply(m, key('v'))
	m, _ = apply(m, Rasterized{Request: rasterOf(t, cmds), Err: errors.New("no Chromium-family browser found. Install one.")})
	expectLine(t, m, 1, "No picture: no Chromium-family browser found.")
	expectLine(t, m, 5, "Read this.")
	expectLine(t, m, 11, "v picture")
	// The next key takes the notice away and leaves the text whole.
	dismissed, cmds := apply(m, key('k'))
	expectCmds(t, cmds)
	expectLine(t, dismissed, 1, "Date:")
	m, cmds = apply(m, key('v'))
	rasterOf(t, cmds) // tried again
	expectScreenHas(t, m, "Drawing the mail")
}

func TestTheSourceOfAMessage(t *testing.T) {
	m, _ := reading(t)
	m, cmds := apply(m, key('S'))
	expectCmds(t, cmds)
	expectLine(t, m, 1, "Subject: Designed")
	expectLine(t, m, 2, "Content-Type: text/html")
	expectLine(t, m, 4, "<h1>Heading</h1>")
	expectLine(t, m, 11, "S text")
	// The source has no links, so tab changes pane.
	m, _ = apply(m, named(tea.KeyTab))
	expectLine(t, m, 11, "j/k folder")
	m, _ = apply(m, key('l'), key('l'), key('S'))
	expectLine(t, m, 1, "Date:")
}

func TestRemoteImagesLoadWhenAskedFor(t *testing.T) {
	message := render.Mail{HTML: `<p><img src="https://img.example.org/logo.png" alt="Logo"></p><p>text</p>`}
	m, _ := apply(loaded(term.Size{Columns: 60, Rows: 12}), named(tea.KeyEnter))
	m = opened(m, "3", message)
	expectLine(t, m, 3, "[image: Logo]")
	expectLine(t, m, 11, "i images")
	if rows := imageRows(m); rows != nil {
		t.Errorf("an image is shown unasked, on rows %v", rows)
	}

	m, cmds := apply(m, key('i'))
	want := FetchImages{Folder: "in", ID: "3", URLs: []string{"https://img.example.org/logo.png"}}
	expectCmds(t, cmds, want)
	expectLine(t, m, 11, "Loading remote images…")
	_, again := apply(m, key('i'))
	expectCmds(t, again)

	m, cmds = apply(m, ImagesFetched{Request: want, Images: map[string][]byte{want.URLs[0]: onePixelTaller()}})
	m = laidOut(m, cmds)
	if rows := imageRows(m); rows == nil {
		t.Errorf("the image is not shown\n%s", screen(m))
	}
	if s := screen(m); strings.Contains(s, "[image: Logo]") || strings.Contains(s, "i images") {
		t.Errorf("the placeholder or the offer is still there\n%s", s)
	}

	// The picture loads them too.
	_, cmds = apply(m, key('v'))
	if !rasterOf(t, cmds).Remote {
		t.Error("the picture is drawn without them")
	}
}

// newsletter is a message whose image and background are on the web.
var newsletter = render.Mail{HTML: `<div style="background:url(https://img.example.org/back.png)"><img src="https://img.example.org/logo.png" alt="Logo"></div>`}

// next is m with the message after the open one in the reader.
func next(m Model, mail render.Mail) (Model, []Cmd) {
	m, _ = apply(m, key('h'), key('j'), named(tea.KeyEnter))
	m, cmds := apply(m, MessageLoaded{Folder: "in", ID: m.open.row.ID, Mail: mail})
	return laidOut(m, cmds), cmds
}

func TestOneKeyShowsThePictureWithItsImages(t *testing.T) {
	m, _ := apply(loaded(term.Size{Columns: 60, Rows: 12}), named(tea.KeyEnter))
	m = opened(m, "3", newsletter)
	m, cmds := apply(m, key('v'))
	raster := rasterOf(t, cmds) // the text's images are not loaded as well
	if !raster.Remote {
		t.Fatal("the picture is drawn without its images")
	}
	m, _ = apply(m, Rasterized{Request: raster, Bands: bands(4)})
	expectLine(t, m, 11, "v text")

	m, cmds = apply(m, key('v'))
	expectLine(t, m, 1, "Date:")
	expectCmds(t, cmds)
	expectLine(t, m, 11, "i images")
}

func TestThePictureOfTheNextMessageLoadsItsImages(t *testing.T) {
	m, _ := apply(loaded(term.Size{Columns: 60, Rows: 12}), named(tea.KeyEnter))
	m, _ = apply(opened(m, "3", newsletter), key('v'))
	m, cmds := next(m, newsletter)
	raster := last(cmds).(Rasterize)
	if raster.ID != "2" || !raster.Remote {
		t.Fatalf("asked for %+v", raster)
	}
	m, _ = apply(m, Rasterized{Request: raster, Bands: bands(4)})
	expectLine(t, m, 11, "v text")

	// In the text view nothing loads unasked.
	m, _ = apply(m, key('v'))
	m, cmds = next(m, newsletter)
	expectCmds(t, cmds[1:])
	if m.mayLoad() {
		t.Error("the text of the next message may load from the web")
	}
}

// unasked is the picture view on message 3, which may not load by itself: it is
// one that the user did not choose, or it is junk.
func unasked(t *testing.T, junk bool) (Model, Rasterize) {
	t.Helper()
	m, _ := New()
	m.mode = modePicture
	folder := Folder{ID: "in", Name: "Inbox", Junk: junk}
	m, cmds := apply(m, Resized{Size: wide}, FoldersLoaded{Folders: []Folder{folder}})
	m, _ = apply(m, answer(notLater(cmds)[0], inbox))
	if junk {
		m, _ = apply(m, key('j'), key('k'))
	}
	m, _ = apply(m, Settled{m.glance.seq})
	m, cmds = apply(m, MessageLoaded{Folder: "in", ID: "3", Mail: newsletter})
	m = laidOut(m, cmds)
	return m, last(cmds).(Rasterize)
}

func TestWhatTheUserDidNotChooseAndJunkWaitForAKeyToLoadImages(t *testing.T) {
	for _, junk := range []bool{false, true} {
		for _, ask := range []rune{'v', 'i'} {
			m, raster := unasked(t, junk)
			if raster.Remote {
				t.Fatalf("junk %v loads from the web unasked", junk)
			}
			m, _ = apply(m, Rasterized{Request: raster, Bands: bands(4)})
			expectLine(t, m, 15, "v images")

			m, cmds := apply(m, key(ask))
			loading, ok := last(cmds).(Rasterize)
			for _, cmd := range cmds {
				if r, is := cmd.(Rasterize); is {
					loading, ok = r, true
				}
			}
			if !ok || !loading.Remote {
				t.Fatalf("%c does not load the images: %#v", ask, cmds)
			}
			if shownBands(m) == nil {
				t.Errorf("the picture goes away while its images load\n%s", screen(m))
			}
			expectScreenHas(t, m, "Loading images and drawing")
			m, _ = apply(m, Rasterized{Request: loading, Bands: bands(6)})
			if strings.Contains(screen(m), "Loading images and drawing") || m.blocked() {
				t.Errorf("still loading\n%s", screen(m))
			}
		}
	}
}

func TestAPictureWithNothingOnTheWebGoesBackToTextAtOnce(t *testing.T) {
	m, _ := reading(t)
	m, _ = apply(m, key('v'))
	m, cmds := next(m, designed)
	m, _ = apply(m, Rasterized{Request: last(cmds).(Rasterize), Bands: bands(4)})
	expectLine(t, m, 11, "v text")
	m, cmds = apply(m, key('v'))
	expectCmds(t, cmds)
	expectLine(t, m, 1, "Date:")
}

func TestAKeyPressedBeforeThePreviewIsForTheSelectedMessage(t *testing.T) {
	m := opened(first(apply(loaded(wide), Resized{Size: wide}, named(tea.KeyEnter), key('h'))), "3", newsletter)
	m, cmds := apply(m, key('j'), key('v')) // before the selection has rested
	expectCmds(t, cmds, OpenMessage{Folder: "in", ID: "2"})
	m, cmds = apply(m, MessageLoaded{Folder: "in", ID: "2", Mail: newsletter})
	if raster := last(cmds).(Rasterize); raster.ID != "2" || !raster.Remote {
		t.Errorf("asked for %+v", raster)
	}
	// The one before it was not asked for.
	if len(cmds) > 0 && slices.ContainsFunc(cmds, func(c Cmd) bool { r, ok := c.(Rasterize); return ok && r.ID != "2" }) {
		t.Errorf("another message is drawn: %#v", cmds)
	}
}

func first(m Model, _ []Cmd) Model { return m }

func last(cmds []Cmd) Cmd { cmds = notLater(cmds); return cmds[len(cmds)-1] }

// asksTheWeb reports whether a message is to load from the web.
func asksTheWeb(cmds []Cmd) bool {
	return slices.ContainsFunc(cmds, func(c Cmd) bool {
		raster, ok := c.(Rasterize)
		_, text := c.(FetchImages)
		return text || ok && raster.Remote
	})
}

func TestTheTextLoadsNothingThatOnlyThePictureMay(t *testing.T) {
	m, _ := apply(loaded(term.Size{Columns: 60, Rows: 12}), named(tea.KeyEnter))
	m, cmds := apply(opened(m, "3", newsletter), key('v'))
	raster := rasterOf(t, cmds)
	for name, msgs := range map[string][]Msg{
		"a picture that fails": {Rasterized{Request: raster, Err: errors.New("no browser")}},
		"v":                    {Rasterized{Request: raster, Bands: bands(4)}, key('v')},
		"S and S":              {Rasterized{Request: raster, Bands: bands(4)}, key('S'), key('S')},
	} {
		after, cmds := apply(m, msgs...)
		if asksTheWeb(cmds) || after.mayLoad() || after.view() != modeText {
			t.Errorf("after %s the text loads images", name)
		}
		_, cmds = apply(after, key('i'))
		expectCmds(t, cmds, FetchImages{Folder: "in", ID: "3", URLs: []string{"https://img.example.org/logo.png"}})
	}
}

func TestThePictureViewTurnedOffBeforeTheMailCameLoadsNothing(t *testing.T) {
	m := opened(first(apply(loaded(wide), Resized{Size: wide}, named(tea.KeyEnter), key('h'))), "3", newsletter)
	m.mode = modePicture
	m, _ = apply(m, key('j'))
	m, _ = apply(m, Settled{m.glance.seq})
	m, cmds := apply(m, key('v'))
	if asksTheWeb(cmds) || m.mode != modeText {
		t.Fatalf("mode %v: %#v", m.mode, cmds)
	}
	m, cmds = apply(m, MessageLoaded{Folder: "in", ID: "2", Mail: newsletter})
	if asksTheWeb(cmds) || asksTheWeb(second(apply(laidOut(m, cmds), Resized{Size: term.Size{Columns: 90, Rows: 20}}))) {
		t.Error("the message loads from the web")
	}
}

func TestWhatOthersDoToAMessageDoesNotLoadIt(t *testing.T) {
	m, raster := unasked(t, false)
	m, _ = apply(m, Rasterized{Request: raster, Bands: bands(4)})
	for name, msg := range map[string]Msg{
		"read by another client": FlagsSeen{Folder: "in", ID: "3"},
		"marked read with u":     key('u'),
	} {
		if after, cmds := apply(m, msg); asksTheWeb(cmds) || !after.blocked() {
			t.Errorf("%s: it loads from the web", name)
		}
	}
	if _, cmds := apply(m, key('l')); !asksTheWeb(cmds) {
		t.Error("going to it does not load it")
	}
}

func TestGoingToAnUnreadMessageFromOutsideWaitsForAKey(t *testing.T) {
	m, _ := New()
	m, _ = apply(m, Resized{Size: wide}, Go{Place: Place{Account: "home", Folder: "INBOX", UIDValidity: 7, UID: 40, View: ViewPicture}, Chosen: true},
		FoldersLoaded{Folders: keyed, Accounts: two, Request: LoadFolders{Account: "home", Switch: 1, Fallback: true}})
	message := readable(40)
	message.Mail = newsletter
	m, cmds := apply(m, message)
	if m.open.row.UID != 40 || m.open.row.Unread {
		t.Fatalf("in the reader is %+v", m.open.row)
	}
	m = laidOut(m, cmds)
	if asksTheWeb(cmds) || !m.blocked() {
		t.Error("it loads from the web")
	}
	if _, cmds = apply(m, key('v')); !asksTheWeb(cmds) {
		t.Error("v does not load it")
	}
}

func TestAnEarlyKeyLoadsAMessageThatWaits(t *testing.T) {
	m, _ := New()
	m.mode = modePicture
	m, cmds := apply(m, Resized{Size: wide}, FoldersLoaded{Folders: []Folder{{ID: "in", Name: "Junk", Junk: true}}})
	m, _ = apply(m, answer(notLater(cmds)[0], inbox))
	m, _ = apply(m, Settled{m.glance.seq}, key('v'))
	if _, cmds := apply(m, MessageLoaded{Folder: "in", ID: "3", Mail: newsletter}); !asksTheWeb(cmds) || m.mode != modePicture {
		t.Errorf("mode %v: %#v", m.mode, cmds)
	}
}

func TestAMessageOpenedKeepsItsImagesWhenTheSelectionMovesOn(t *testing.T) {
	m, raster := unasked(t, false)
	m, _ = apply(m, Rasterized{Request: raster, Bands: bands(4)})
	m, cmds := apply(m, named(tea.KeyEnter))
	m, _ = apply(m, Rasterized{Request: rasterOf(t, slices.DeleteFunc(cmds, func(c Cmd) bool { _, ok := c.(Rasterize); return !ok })), Bands: bands(4)})
	for _, k := range "hjkjk" {
		if m, cmds = apply(m, key(k)); slices.ContainsFunc(cmds, func(c Cmd) bool { _, ok := c.(Rasterize); return ok }) || m.blocked() || shownBands(m) == nil {
			t.Fatalf("after %c the picture is drawn again: %#v", k, cmds)
		}
	}
}

func TestAChoiceDoesNotPassToAnotherMessage(t *testing.T) {
	m, _ := unasked(t, false)
	m, _ = apply(m, key('j')) // to 2, which goes before the selection has rested
	m, cmds := apply(m, MailChanged{Folder: "in"})
	rows := []Row{{ID: "3", Unread: true}, {ID: "9", Unread: true}}
	for _, cmd := range cmds {
		if load, ok := cmd.(LoadFolder); ok {
			m, _ = apply(m, FolderLoaded{Request: load, Rows: rows, Total: len(rows)})
		}
	}
	m, _ = apply(m, Settled{m.glance.seq})
	if m.open.row.ID != "9" {
		t.Fatalf("message %q is in the reader", m.open.row.ID)
	}
	if m, cmds = apply(m, MessageLoaded{Folder: "in", ID: "9", Mail: newsletter}); asksTheWeb(cmds) || m.mayLoad() {
		t.Error("it loads from the web")
	}
}

func TestAMessageReadElsewhereWhileItFailsStillWaits(t *testing.T) {
	m, _ := New()
	m.mode = modePicture
	m, cmds := apply(m, Resized{Size: wide}, FoldersLoaded{Folders: []Folder{{ID: "in", Name: "Inbox"}}})
	m, _ = apply(m, answer(notLater(cmds)[0], inbox))
	m, _ = apply(m, Settled{m.glance.seq}, Failed{Cmd: OpenMessage{Folder: "in", ID: "3"}, Text: "offline"}, FlagsSeen{Folder: "in", ID: "3"})
	m, _ = m.peek()
	if m, cmds = apply(m, MessageLoaded{Folder: "in", ID: "3", Mail: newsletter}); asksTheWeb(cmds) || m.mayLoad() {
		t.Error("it loads from the web")
	}
}

func second(_ Model, cmds []Cmd) []Cmd { return cmds }
