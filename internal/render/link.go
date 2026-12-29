package render

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"rex-mail/internal/remote"
	"rex-mail/internal/term"
)

// safeURL returns href as a link that can be sent to the terminal, or "" if it
// is not a web or mail address.
func safeURL(href string) string {
	// Browsers ignore these inside an address.
	href = strings.TrimSpace(strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(href))
	if term.Clean(href, 0) != href {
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

// hyperlink sorts an address into one to make a hyperlink of, or one to show as
// text only. A terminal may open a hyperlink by itself, so it gets none that
// rex-mail would refuse to open.
func hyperlink(href string) (link, refused string) {
	address := safeURL(href)
	if address == "" || remote.Openable(address) {
		return address, ""
	}
	return "", address
}

// arrow is the address that a link goes to, as shown after its words.
func arrow(address string) string { return "(→ " + destination(address) + ")" }

// showDestinations follows each link whose words name another address with the
// address that it goes to, and does so for each address that is not linked,
// unless the words are that address. It notes the first kind in misled.
func showDestinations(runs []run, misled map[string]bool) []run {
	var out []run
	for i := 0; i < len(runs); {
		link, refused := runs[i].link, runs[i].refused
		var words strings.Builder
		j := i
		for ; j < len(runs) && runs[j].link == link && runs[j].refused == refused; j++ {
			if runs[j].img == nil {
				words.WriteString(runs[j].text)
			}
		}
		out = append(out, runs[i:j]...)
		switch {
		case link != "" && misleading(words.String(), link):
			out = append(out, run{text: " " + arrow(link), style: term.Style{Dim: true}, link: link})
			misled[link] = true
		case refused != "" && strings.TrimSpace(words.String()) != refused:
			out = append(out, run{text: " " + arrow(refused), style: term.Style{Dim: true}})
		}
		i = j
	}
	return out
}

// address matches text that reads as a web or mail address. Its groups are the
// scheme or "www.", the user of a mail address, the domain and the path.
var address = regexp.MustCompile(`(?i)^(https?://|www\.|mailto:)?(?:([^\s/@:]+)@)?((?:[\p{L}\p{N}-]+\.)+\p{L}{2,})(?::\d+)?([/?#]\S*)?$`)

// Endings that make a word a file name rather than a domain.
var fileEndings = []string{"csv", "doc", "docx", "gif", "html", "ics", "jpg", "pdf", "png", "txt", "xlsx", "zip"}

// misleading reports whether words name an address other than the one that link
// goes to. A link to a subdomain of the named domain is not misleading.
func misleading(words, link string) bool {
	m := address.FindStringSubmatch(strings.Trim(words, " .,;:!?()<>[]\"'"))
	if m == nil {
		return false
	}
	prefix, user, domain, path := m[1], m[2], strings.ToLower(m[3]), m[4]
	ending := domain[strings.LastIndexByte(domain, '.')+1:]
	if prefix == "" && user == "" && path == "" && slices.Contains(fileEndings, ending) {
		return false
	}
	u, err := url.Parse(link)
	if err != nil {
		return true
	}
	if u.Scheme == "mailto" {
		to, _, _ := strings.Cut(u.Opaque, "?")
		if user != "" {
			return !strings.EqualFold(to, user+"@"+domain)
		}
		u.Host = to[strings.LastIndexByte(to, '@')+1:]
	}
	domain = strings.TrimPrefix(domain, "www.")
	host := strings.ToLower(u.Hostname())
	return host != domain && !strings.HasSuffix(host, "."+domain)
}

// destination is a link as it is shown to the reader: whole if it is short, and
// otherwise as far as its host.
func destination(link string) string {
	u, err := url.Parse(link)
	if err != nil || u.Scheme == "mailto" || len(link) <= 60 && u.User == nil {
		return link
	}
	return u.Scheme + "://" + u.Host + "/…"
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
		link, _ := hyperlink(href)
		if link == "" {
			continue // the text is the destination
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
	const opening, closing = "([{", ")]}"
	var surplus [len(closing)]int // closing brackets that were never opened
	for i := range surplus {
		surplus[i] = strings.Count(s, closing[i:i+1]) - strings.Count(s, opening[i:i+1])
	}
	for s != "" {
		c := s[len(s)-1]
		if i := strings.IndexByte(closing, c); i >= 0 && surplus[i] > 0 {
			surplus[i]--
		} else if !strings.ContainsRune(".,;:!?'", rune(c)) {
			break
		}
		s = s[:len(s)-1]
	}
	return s
}
