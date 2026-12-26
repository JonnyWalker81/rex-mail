package render

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"rex-mail/internal/mail"
)

func fixture(t testing.TB, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name+".eml"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func parse(t testing.TB, raw []byte) Mail {
	t.Helper()
	m, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestParseHeadersAndAlternatives(t *testing.T) {
	m := parse(t, fixture(t, "newsletter"))
	if m.Subject != "Faster builds, fewer surprises" {
		t.Errorf("Subject = %q", m.Subject)
	}
	if want := []mail.Address{{Name: "The Weekly Byte", Email: "news@example.com"}}; !slices.Equal(m.From, want) {
		t.Errorf("From = %v", m.From)
	}
	if want := time.Date(2026, 12, 15, 9, 41, 0, 0, time.UTC); !m.Date.Equal(want) {
		t.Errorf("Date = %v", m.Date)
	}
	if !strings.HasPrefix(m.Plain, "The Weekly Byte\n") || !strings.Contains(m.HTML, "<h1") {
		t.Errorf("Plain = %q, HTML has %d bytes", m.Plain, len(m.HTML))
	}
}

func TestParseInlineAndAttachments(t *testing.T) {
	m := parse(t, fixture(t, "cid"))
	if png := m.Inline["board@example.com"]; !bytes.HasPrefix(png, []byte("\x89PNG")) {
		t.Errorf("Inline = %v", m.Inline)
	}
	want := []Attachment{{Name: "agenda été.pdf", Type: "application/pdf", Size: 18}}
	if !slices.Equal(m.Attachments, want) {
		t.Errorf("Attachments = %+v", m.Attachments)
	}
	if !strings.Contains(m.HTML, "on the offsite list") {
		t.Error("the footer part after the HTML is missing from HTML")
	}
}

func TestParseCharsets(t *testing.T) {
	m := parse(t, fixture(t, "charsets"))
	if m.Subject != "Привет café" {
		t.Errorf("Subject = %q", m.Subject)
	}
	if m.From[0].Name != "André" || m.To[0].Name != "田中花子" {
		t.Errorf("From = %v, To = %v", m.From, m.To)
	}
	for _, want := range []string{"Café crème, naïve, 100 £.", "Привет, мир!", "こんにちは", "“curly quotes” –", "shows its ASCII"} {
		if !strings.Contains(m.Plain, want) {
			t.Errorf("Plain lacks %q:\n%s", want, m.Plain)
		}
	}
	if !slices.Contains(m.Notices, "some text is in an unknown character set") {
		t.Errorf("Notices = %q", m.Notices)
	}
}

func TestParseDamaged(t *testing.T) {
	m := parse(t, fixture(t, "truncated"))
	if !strings.Contains(m.Plain, "The first part arrived whole.") {
		t.Errorf("Plain = %q", m.Plain)
	}
	if len(m.Attachments) != 1 || m.Attachments[0].Name != "data.bin" || m.Attachments[0].Size == 0 {
		t.Errorf("Attachments = %+v", m.Attachments)
	}
	if !slices.Contains(m.Notices, "the message is cut off or damaged") {
		t.Errorf("Notices = %q", m.Notices)
	}

	for name, raw := range map[string]string{
		"no header":   "just some words\nand more",
		"no boundary": "Content-Type: multipart/mixed\n\njust some words\nand more",
	} {
		m := parse(t, []byte(raw))
		if !strings.Contains(m.Plain, "just some words") || len(m.Notices) == 0 {
			t.Errorf("%s: Plain = %q, Notices = %q", name, m.Plain, m.Notices)
		}
	}
	if _, err := Parse(nil); err == nil {
		t.Error("an empty message is not an error")
	}
}

func TestParseCleansHeaderText(t *testing.T) {
	m := parse(t, fixture(t, "hostile"))
	if m.Subject != "Verify [2J[31m your account" {
		t.Errorf("Subject = %q", m.Subject)
	}
	if len(m.Attachments) != 1 || m.Attachments[0].Name != "invoicefdp.exe" {
		t.Errorf("Attachments = %+v", m.Attachments)
	}
	if from := m.From[0].Name + m.From[0].Email; strings.ContainsAny(from, "\x1b\x07") {
		t.Errorf("From = %q", from)
	}
}
