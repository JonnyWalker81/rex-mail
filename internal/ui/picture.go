package ui

import (
	"math"
	"slices"

	"rex-mail/internal/render"
	"rex-mail/internal/term"
)

// viewMode is how the reader shows a message.
type viewMode uint8

const (
	modeText viewMode = iota
	modePicture
	modeSource
	viewModes
)

// A picture is wider than this in pixels in no pane.
const maxPictureWidth = 1280

// drawn is a picture of a message and the links that it shows.
type drawn struct {
	bands []term.Image         // one under another
	links []render.PictureLink // in the order that the cursor steps through them
}

// picture is how far the picture of the open message has come. nil is not asked
// for.
type picture interface{ picture() }

type (
	rendering struct {
		shape  rasterShape
		before drawn // the picture without what is on the web, if any
	}
	rendered struct {
		shape rasterShape
		drawn
	}
	unrendered struct {
		shape  rasterShape
		reason string
	}
)

func (rendering) picture()  {}
func (rendered) picture()   {}
func (unrendered) picture() {}

// rasterShape is what a picture of a message depends on besides the message.
type rasterShape struct {
	width  int     // that the page is laid out to, in CSS pixels
	scale  float64 // screen pixels for each CSS pixel
	cell   term.CellSize
	remote bool // with what the page refers to on the web
}

func shapeOf(p picture) rasterShape {
	switch p := p.(type) {
	case rendering:
		return p.shape
	case rendered:
		return p.shape
	case unrendered:
		return p.shape
	}
	return rasterShape{}
}

// rasterShape is the shape of a picture that fills the reader. The scale comes
// from the height of a cell, so that the text in the picture is about the size
// of the terminal's.
func (m Model) rasterShape() rasterShape {
	columns := min(m.layout(m.size).reader.size.Columns, maxPictureWidth/m.cell.Width)
	scale := min(max(math.Round(float64(m.cell.Height)/16*4)/4, 1), 3)
	return rasterShape{width: int(float64(columns*m.cell.Width) / scale), scale: scale, cell: m.cell, remote: m.mayLoad()}
}

// rasterize asks for the picture of the open message when the reader is to show
// one and it has not been asked for in the reader's shape.
func (m Model) rasterize() (Model, []Cmd) {
	mail := m.open.mail
	if m.mode != modePicture || mail == nil || mail.HTML == "" {
		return m, nil
	}
	shape := m.rasterShape()
	if shape.width < 1 || shapeOf(m.open.picture) == shape {
		return m, nil
	}
	// While its images load, a picture stays.
	var before drawn
	without := shape
	without.remote = false
	if shapeOf(m.open.picture) == without {
		before = m.drawn()
	}
	m.open.picture = rendering{shape, before}
	return m, []Cmd{Rasterize{Folder: m.current(), ID: m.open.row.ID, Mail: *mail,
		Width: shape.width, Scale: shape.scale, Cell: shape.cell, Remote: shape.remote}}
}

func (m Model) rasterized(msg Rasterized) Model {
	req := msg.Request
	shape := rasterShape{req.Width, req.Scale, req.Cell, req.Remote}
	asked, waiting := m.open.picture.(rendering)
	if req.Folder != m.current() || req.ID != m.open.row.ID || !waiting || asked.shape != shape {
		return m
	}
	if msg.Err != nil {
		m.open.picture = unrendered{shape, msg.Err.Error()}
		if m.mode == modePicture {
			m.mode = modeText
		}
		m.open.link[modePicture], m.open.mark = 0, nil
		return m
	}
	for i := range msg.Bands {
		m.lastImage++
		msg.Bands[i].ID = m.lastImage
	}
	slices.SortStableFunc(msg.Links, func(a, b render.PictureLink) int {
		return byPlace(cellsOf(a.Areas, shape.cell)[0], cellsOf(b.Areas, shape.cell)[0])
	})
	// The cursor stays on its link, or goes to another to the same address, as
	// when the images of a picture have loaded and links have come before it.
	old, n := m.drawn().links, m.open.link[modePicture]
	if n < 1 || n > len(old) {
		n = 0
	} else if url := old[n-1].URL; n > len(msg.Links) || msg.Links[n-1].URL != url {
		n = 1 + slices.IndexFunc(msg.Links, func(l render.PictureLink) bool { return l.URL == url })
	}
	m.open.picture = rendered{shape, drawn{msg.Bands, msg.Links}}
	m.open.link[modePicture] = n
	return m.markLink()
}

// drawn is the picture that there is to show, or the zero drawn.
func (m Model) drawn() drawn {
	switch p := m.open.picture.(type) {
	case rendering:
		return p.before
	case rendered:
		return p.drawn
	}
	return drawn{}
}

// bands is the images of the picture that there is to show, or nil.
func (m Model) bands() []term.Image { return m.drawn().bands }

// indent is how far in the reader what it shows starts. A picture is centred.
func (m Model) indent() int {
	if bands := m.bands(); m.view() == modePicture && len(bands) > 0 {
		return max(m.layout(m.size).reader.size.Columns-bands[0].Columns, 0) / 2
	}
	return margin
}

// view is what the reader shows: the chosen mode, or the text while there is no
// picture to show.
func (m Model) view() viewMode {
	if m.mode == modePicture && (m.bands() == nil || m.open.mail.HTML == "") {
		return modeText
	}
	return m.mode
}

// showPicture switches between the text and the picture of the open message, and
// lets the picture load from the web, first of all if it is there and could not
// yet. A message without HTML leaves the choice as it is.
func (m Model) showPicture() Model {
	switch {
	case m.mode == modeSource:
		m.mode = modeText
	case m.open.mail != nil && m.open.mail.HTML == "":
		m.note = "This message has no HTML, so there is no picture of it."
	case m.mode == modePicture && !m.waits():
		m.mode = modeText
	default:
		m.mode = modePicture
		m.open.webPicture = m.open.webPicture || m.open.page.web || m.waits()
	}
	return m
}

func (m Model) showSource() Model {
	if m.mode == modeSource {
		m.mode = modeText
	} else {
		m.mode = modeSource
	}
	return m
}

// lines is how many lines the reader's view has.
func (m Model) lines() int {
	switch m.view() {
	case modePicture:
		rows := 0
		for _, band := range m.bands() {
			rows += band.Rows
		}
		return rows
	case modeSource:
		return len(m.open.source)
	}
	return len(m.open.page.lines)
}

// top is the first line of the view that is on screen.
func (m Model) top() int {
	return max(min(m.open.scroll[m.view()], m.lines()-m.height(PaneReader)), 0)
}

func (m Model) scrollReader(delta int) Model {
	m.open.scroll[m.view()] = max(min(m.top()+delta, m.lines()-m.height(PaneReader)), 0)
	return m
}
