package main

import (
	"bytes"
	"fmt"
	"html"
	"io"
	"regexp"
	"strings"

	"github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset" // decodes charsets other than UTF-8

	"rex-mail/internal/term"
	"rex-mail/internal/ui"
)

// readBody is what the reader shows of a raw message: its attachments and its
// text, the plain one if it has one.
func readBody(raw []byte) ui.Body {
	var plain, markup *string
	var attachments []string
	entity, err := message.Read(bytes.NewReader(raw))
	// An unknown charset or encoding still leaves the bytes to show.
	if err == nil || message.IsUnknownCharset(err) || message.IsUnknownEncoding(err) {
		err = entity.Walk(func(_ []int, part *message.Entity, _ error) error {
			mediaType, params, _ := part.Header.ContentType()
			if strings.HasPrefix(mediaType, "multipart/") {
				return nil
			}
			disposition, dispositionParams, _ := part.Header.ContentDisposition()
			name := dispositionParams["filename"]
			if name == "" {
				name = params["name"]
			}
			attached := strings.EqualFold(disposition, "attachment")
			isText := !attached && (mediaType == "text/plain" && plain == nil || mediaType == "text/html" && markup == nil)
			if !isText && !attached && name == "" {
				return nil
			}
			data, err := io.ReadAll(part.Body)
			switch text := string(data); {
			case !isText:
				if name == "" {
					name = mediaType
				}
				attachments = append(attachments, fmt.Sprintf("  %s  %s", name, shownSize(len(data))))
			case mediaType == "text/plain":
				plain = &text
			default:
				markup = &text
			}
			return err
		})
	}

	var body ui.Body
	add := func(style term.Style, text string) {
		for _, line := range strings.Split(text, "\n") {
			body = append(body, ui.Line{{Text: strings.TrimRight(line, "\r"), Style: style}})
		}
	}
	dim := term.Style{Dim: true}
	if len(attachments) > 0 {
		add(term.Style{Bold: true}, "Attachments:")
		add(term.Style{}, strings.Join(attachments, "\n")+"\n")
	}
	switch {
	case plain != nil:
		add(term.Style{}, strings.TrimRight(*plain, "\r\n"))
	case markup != nil:
		add(dim, "[This message has only HTML. This is its text without the formatting.]\n")
		add(term.Style{}, stripTags(*markup))
	case err == nil:
		add(dim, "[This message has no text.]")
	}
	if err != nil {
		add(dim, fmt.Sprintf("[This message could not be read in full: %v]", err))
	}
	return body
}

var (
	unseen     = regexp.MustCompile(`(?is)<(head|style|script)\b.*?</(head|style|script)\s*>|<!--.*?-->`)
	lineEnds   = regexp.MustCompile(`(?i)<(br|/p|/div|/h[1-6]|/li|/tr)\b[^>]*>`)
	tags       = regexp.MustCompile(`<[^>]*>`)
	blankLines = regexp.MustCompile(`\n\s*\n\s*`)
)

// stripTags is a rough reading of HTML as text.
func stripTags(markup string) string {
	text := unseen.ReplaceAllString(markup, "")
	// The source's own line breaks mean nothing.
	text = strings.NewReplacer("\r", " ", "\n", " ").Replace(text)
	text = tags.ReplaceAllString(lineEnds.ReplaceAllString(text, "\n\n"), "")
	return strings.TrimSpace(blankLines.ReplaceAllString(html.UnescapeString(text), "\n\n"))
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
