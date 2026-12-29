package ui

import (
	"fmt"
	"strings"

	"rex-mail/internal/mail"
	"rex-mail/internal/render"
	"rex-mail/internal/term"
)

// page is the open message as the reader shows it: a header, what could not be
// read, the text and the attachments.
type page struct {
	lines  []Line
	images []term.Placed
	links  []link
	remote []string        // addresses of the images on the web
	web    bool            // the picture would show something from there
	misled map[string]bool // see render.Doc
}

const headerWidth = len("Subject: ")

// compose puts a message and its text, laid out to width, on a page. sent
// stands in for a Date header that the message lacks. filesFirst names the
// attachments in the header rather than after the text.
func compose(m render.Mail, doc render.Doc, sent string, width int, filesFirst bool) page {
	p := page{remote: doc.Remote, web: doc.Web, misled: doc.Misleading}
	add := func(lines ...Line) { p.lines = append(p.lines, lines...) }
	header := func(name, value string, style term.Style) {
		if value == "" {
			return
		}
		for i, line := range wrap(Line{{Text: value, Style: style}}, width-headerWidth) {
			label := ""
			if i == 0 {
				label = name + ":"
			}
			add(append(Line{{Text: fmt.Sprintf("%-*s", headerWidth, label), Style: dim}}, line...))
		}
	}

	if !m.Date.IsZero() {
		sent = m.Date.Local().Format("Mon, 2 Jan 2006 15:04")
	}
	header("From", addressList(m.From), term.Style{})
	header("To", addressList(m.To), term.Style{})
	header("Cc", addressList(m.Cc), term.Style{})
	header("Date", sent, term.Style{})
	header("Subject", m.Subject, bold)
	if filesFirst {
		var files []string
		for _, a := range m.Attachments {
			files = append(files, a.Name+" ("+shownSize(a.Size)+")")
		}
		header("Files", strings.Join(files, ", "), term.Style{})
	}
	for _, text := range m.Notices {
		add(wrap(Line{{Text: "! " + text, Style: notice}}, width)...)
	}
	add(Line{{Text: strings.Repeat("─", max(width, 0)), Style: dim}})

	text := len(p.lines) // the line that the text starts on
	var linked []link
	for _, ref := range doc.Images {
		if ref.Data == nil {
			continue
		}
		p.images = append(p.images, term.Placed{
			Line: text + ref.Line, Column: ref.Column,
			Image: term.Image{PNG: ref.Data, Columns: ref.Columns, Rows: ref.Rows}, // its ID is given when the page is shown
		})
		if ref.Link != "" {
			l := link{url: ref.Link}
			for row := range ref.Rows {
				l.areas = append(l.areas, area{text + ref.Line + row, ref.Column, ref.Column + ref.Columns})
			}
			linked = append(linked, l)
		}
	}
	for _, line := range doc.Lines {
		add(Line(line.Spans))
	}
	if len(doc.Lines) == 0 {
		add(Line{{Text: "[This message has no text.]", Style: dim}})
	}

	if len(m.Attachments) > 0 && !filesFirst {
		add(nil, Line{{Text: "Attachments:", Style: bold}})
		for _, a := range m.Attachments {
			add(wrap(Line{{Text: "  " + a.Name + "  " + shownSize(a.Size)}}, width)...)
		}
	}
	p.links = linksOf(p.lines, text, linked)
	for i := range p.links {
		p.links[i].misleading = doc.Misleading[p.links[i].url]
	}
	return p
}

func addressList(list []mail.Address) string {
	var out []string
	for _, a := range list {
		switch {
		case a.Name == "":
			out = append(out, a.Email)
		case a.Email == "":
			out = append(out, a.Name)
		default:
			out = append(out, a.Name+" <"+a.Email+">")
		}
	}
	return strings.Join(out, ", ")
}

func shownSize(bytes int) string {
	switch {
	case bytes < 1000:
		return fmt.Sprintf("%d B", bytes)
	case bytes < 1000*1000:
		return fmt.Sprintf("%.1f KB", float64(bytes)/1000)
	}
	return fmt.Sprintf("%.1f MB", float64(bytes)/(1000*1000))
}
