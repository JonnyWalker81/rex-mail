package ui

import (
	"math"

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

// picture is how far the picture of the open message has come. nil is not asked
// for.
type picture interface{ picture() }

type (
	rendering struct {
		shape  rasterShape
		before []term.Image // the picture without what is on the web, if any
	}
	rendered struct {
		shape rasterShape
		bands []term.Image // one under another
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
	var before []term.Image
	without := shape
	without.remote = false
	if shapeOf(m.open.picture) == without {
		before = m.bands()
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
		return m
	}
	for i := range msg.Bands {
		m.lastImage++
		msg.Bands[i].ID = m.lastImage
	}
	m.open.picture = rendered{shape, msg.Bands}
	return m
}

// bands is the picture that there is to show, or nil.
func (m Model) bands() []term.Image {
	switch p := m.open.picture.(type) {
	case rendering:
		return p.before
	case rendered:
		return p.bands
	}
	return nil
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
	// What is not laid out yet may refer to the web.
	laidOut := len(m.open.page.lines) > 0
	switch {
	case m.mode == modeSource:
		m.mode = modeText
	case m.open.mail != nil && m.open.mail.HTML == "":
		m.note = "This message has no HTML, so there is no picture of it."
	case m.mode == modePicture && !m.blocked() && (m.mayLoad() || laidOut):
		m.mode = modeText
	default:
		m.mode = modePicture
		m.open.webPicture = m.open.webPicture || m.open.page.web || !laidOut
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
