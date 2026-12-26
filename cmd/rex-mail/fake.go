package main

import (
	"fmt"
	"strconv"

	"rex-mail/internal/term"
	"rex-mail/internal/ui"
)

// fake is made-up mail that stands in until there is an IMAP backend. It does
// not change once built.
type fake struct {
	folders []ui.Folder
	rows    map[ui.FolderID][]ui.Row
	bodies  map[ui.FolderID]map[ui.MessageID]ui.Body
}

func (f *fake) run(cmd ui.Cmd) ui.Msg {
	switch cmd := cmd.(type) {
	case ui.LoadFolders:
		return ui.FoldersLoaded{Folders: f.folders}
	case ui.LoadFolder:
		return ui.FolderLoaded{ID: cmd.ID, Rows: f.rows[cmd.ID]}
	case ui.OpenMessage:
		if body, ok := f.bodies[cmd.Folder][cmd.ID]; ok {
			return ui.MessageLoaded{Folder: cmd.Folder, ID: cmd.ID, Body: body}
		}
	}
	return ui.Failed{Cmd: cmd, Text: fmt.Sprintf("no mail for %#v", cmd)}
}

func fakeMail() *fake {
	f := &fake{rows: map[ui.FolderID][]ui.Row{}, bodies: map[ui.FolderID]map[ui.MessageID]ui.Body{}}
	senders := []string{"Ada Lovelace", "Grace Hopper", "Alan Turing", "Barbara Liskov", "Edsger Dijkstra", "Radia Perlman", "田中 花子"}
	subjects := []string{
		"Minutes from Tuesday", "Your invoice is ready", "Re: release plan", "Lunch on Friday? 🍜",
		"Build failed on main", "Photos from the offsite", "Question about the parser",
		"A subject that goes on and on to show how the list cuts off what does not fit",
	}
	dates := []string{"09:41", "08:02", "Dec 24", "Dec 23", "Dec 22", "Dec 19", "Dec 15", "Dec 9", "Dec 1", "Nov 28"}

	for _, folder := range []struct {
		id       ui.FolderID
		name     string
		messages int
	}{{"inbox", "Inbox", 25}, {"archive", "Archive", 10}, {"sent", "Sent", 5}} {
		unread := 0
		f.bodies[folder.id] = map[ui.MessageID]ui.Body{}
		for i := range folder.messages {
			id := ui.MessageID(strconv.Itoa(folder.messages - i))
			row := ui.Row{
				ID:            id,
				From:          senders[i%len(senders)],
				Subject:       subjects[(i+len(folder.name))%len(subjects)],
				Date:          dates[min(i*len(dates)/folder.messages, len(dates)-1)],
				Unread:        folder.id == "inbox" && i < 8 && i%3 != 2,
				Flagged:       i%7 == 3,
				HasAttachment: i%5 == 1,
			}
			if row.Unread {
				unread++
			}
			f.rows[folder.id] = append(f.rows[folder.id], row)
			f.bodies[folder.id][id] = paragraphs(
				"Hello,",
				"This is a made-up message, "+strconv.Itoa(i+1)+" of "+strconv.Itoa(folder.messages)+" in "+folder.name+", about "+row.Subject+".",
				row.From,
			)
		}
		f.folders = append(f.folders, ui.Folder{ID: folder.id, Name: folder.name, Unread: unread})
	}

	// The second message has a link, the third is long.
	inbox := f.rows["inbox"]
	inbox[1].Subject = "The design notes are online"
	f.bodies["inbox"][inbox[1].ID] = append(paragraphs("Hi,", "I put the design notes here:"),
		ui.Line{{Text: "https://example.com/rex-mail/design", Link: "https://example.com/rex-mail/design", Style: term.Style{Underline: true, FG: term.Palette(4)}}},
		ui.Line{},
		ui.Line{{Text: "Grace"}})

	inbox[2].Subject = "Quarterly report (long)"
	long := []string{"Everyone,", "Here is the whole report."}
	for i := range 30 {
		long = append(long, fmt.Sprintf("Section %d. The numbers for this part of the quarter are in line with what we expected, and there is nothing here that anyone needs to act on before the next review.", i+1))
	}
	f.bodies["inbox"][inbox[2].ID] = paragraphs(append(long, "End of report.")...)
	return f
}

// paragraphs is plain text with a blank line after each paragraph.
func paragraphs(texts ...string) ui.Body {
	var body ui.Body
	for _, text := range texts {
		body = append(body, ui.Line{{Text: text}}, ui.Line{})
	}
	return body
}
