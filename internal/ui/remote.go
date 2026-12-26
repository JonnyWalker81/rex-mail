package ui

import "fmt"

// remoteImages is how the open message stands with its images on the web. nil
// is that they are not to be loaded.
type remoteImages interface{ remoteImages() }

type (
	fetching struct{}
	fetched  struct{ images map[string][]byte }
)

func (fetching) remoteImages() {}
func (fetched) remoteImages()  {}

// loadRemote lets the open message load from the web.
func (m Model) loadRemote() (Model, []Cmd) {
	if m.open.remote != nil || len(m.open.page.remote) == 0 {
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
