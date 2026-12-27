package ui

import "fmt"

// remoteImages is how far the text of the open message has come with its images
// on the web. nil is not asked for.
type remoteImages interface{ remoteImages() }

type (
	fetching struct{}
	fetched  struct{ images map[string][]byte }
)

func (fetching) remoteImages() {}
func (fetched) remoteImages()  {}

// mayLoad is whether the open message may load from the web in the view that is
// chosen. That tells its sender that it was opened. So the text waits for a key,
// and so does the picture of junk and of a message that was unread and that the
// user has not chosen.
func (m Model) mayLoad() bool {
	if m.mode != modePicture {
		return m.open.webText
	}
	if m.open.webPicture {
		return true
	}
	known := m.open.row.ID != "" && m.folder.selected < len(m.folders)
	return known && !m.folders[m.folder.selected].Junk && m.open.chosen
}

// blocked is whether the open message refers to the web and may not load from it.
func (m Model) blocked() bool { return m.open.page.web && !m.mayLoad() }

// waits is blocked for a message that need not be laid out yet, which may refer
// to the web.
func (m Model) waits() bool {
	return m.blocked() || len(m.open.page.lines) == 0 && !m.mayLoad()
}

// fetchImages asks for the remote images of the text when it is what the reader
// is to show. The picture loads its own.
func (m Model) fetchImages() (Model, []Cmd) {
	if m.mode != modeText || !m.mayLoad() || m.open.remote != nil || len(m.open.page.remote) == 0 {
		return m, nil
	}
	m.open.remote = fetching{}
	m.note = "Loading remote images…"
	return m, []Cmd{FetchImages{Folder: m.current(), ID: m.open.row.ID, URLs: m.open.page.remote}}
}

func (m Model) imagesFetched(msg ImagesFetched) Model {
	req := msg.Request
	if req.Folder != m.current() || req.ID != m.open.row.ID || m.open.remote != (fetching{}) {
		return m
	}
	m.open.remote = fetched{msg.Images}
	m.note = ""
	if len(msg.Images) < len(req.URLs) {
		m.note = fmt.Sprintf("Loaded %d of %d remote images.", len(msg.Images), len(req.URLs))
	}
	return m
}
