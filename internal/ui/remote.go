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

// blocked is whether the open message refers to the web and may not load from it.
func (m Model) blocked() bool { return m.open.page.web && !m.open.web }

// loadShown lets the message that is to be shown as a picture load from the web.
// That tells its sender that it was opened, so one that is still unread, which
// the user has not chosen, waits for a key, and so does junk.
func (m Model) loadShown() Model {
	if m.mode != modePicture || m.open.row.ID == "" || m.open.row.Unread || m.folder.selected >= len(m.folders) {
		return m
	}
	if m.folders[m.folder.selected].Role != RoleJunk {
		m.open.web = true
	}
	return m
}

// fetchImages asks for the remote images of the text when it is what the reader
// is to show. The picture loads its own.
func (m Model) fetchImages() (Model, []Cmd) {
	if !m.open.web || m.mode != modeText || m.open.remote != nil || len(m.open.page.remote) == 0 {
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
