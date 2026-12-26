package render

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"rex-mail/internal/term"
)

// safeURL returns href as a link that can be sent to the terminal, or "" if it
// is not a web or mail address.
func safeURL(href string) string {
	// Browsers ignore these inside an address.
	href = strings.TrimSpace(strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(href))
	if clean(href) != href {
		return ""
	}
	u, err := url.Parse(href)
	if err != nil {
		return ""
	}
	switch {
	case (u.Scheme == "http" || u.Scheme == "https") && u.Host != "":
	case u.Scheme == "mailto" && u.Opaque != "":
	default:
		return ""
	}
	// OSC 8 takes printable ASCII only.
	var b strings.Builder
	for _, c := range []byte(u.String()) {
		if c <= ' ' || c > '~' {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

var bareURL = regexp.MustCompile(`(?i)\b(?:https?://|mailto:|www\.)[^\s<>"]+`)

// autolink splits a line of plain text into runs, linking the addresses in it.
func autolink(line string, style term.Style) []run {
	var runs []run
	done := 0
	for _, m := range bareURL.FindAllStringIndex(line, -1) {
		text := trimURL(line[m[0]:m[1]])
		href := text
		if strings.HasPrefix(strings.ToLower(href), "www.") {
			href = "https://" + href
		}
		link := safeURL(href)
		if link == "" {
			continue
		}
		linked := style
		linked.Underline = true
		runs = append(runs, run{text: line[done:m[0]], style: style}, run{text: text, style: linked, link: link})
		done = m[0] + len(text)
	}
	return append(runs, run{text: line[done:], style: style})
}

// trimURL drops the punctuation that ends a sentence or closes a bracket around
// an address.
func trimURL(s string) string {
	for {
		t := strings.TrimRight(s, ".,;:!?'")
		for _, pair := range []string{"()", "[]", "{}"} {
			if strings.HasSuffix(t, pair[1:]) && strings.Count(t, pair[1:]) > strings.Count(t, pair[:1]) {
				t = t[:len(t)-1]
			}
		}
		if t == s {
			return s
		}
		s = t
	}
}
