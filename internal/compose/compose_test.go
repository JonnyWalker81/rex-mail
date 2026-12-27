package compose_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	netmail "net/mail"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-message"
	gomail "github.com/emersion/go-message/mail"

	"rex-mail/internal/compose"
	"rex-mail/internal/mail"
	"rex-mail/internal/render"
)

var (
	me    = mail.Address{Name: "Me Example", Email: "me@example.org"}
	mine  = []string{"me@example.org", "alias@example.org"}
	id    = mail.MessageID{Folder: "INBOX", UIDValidity: 7, UID: 42}
	stamp = compose.Stamp{MessageID: "<new@example.org>", Date: time.Date(2026, 3, 2, 10, 30, 0, 0, time.UTC)}
)

func original(t *testing.T, raw string) compose.Original {
	t.Helper()
	o, err := compose.ParseOriginal(context.Background(), id, []byte(strings.ReplaceAll(raw, "\n", "\r\n")))
	if err != nil {
		t.Fatal(err)
	}
	return o
}

const letter = `From: Ada Lovelace <ada@example.org>
To: me@example.org, Bob <bob@example.org>, ALIAS@example.org
Cc: carol@example.org, BOB@Example.ORG, Me <Me@Example.Org>
Subject: Engines
Date: Sun, 01 Mar 2026 09:00:00 +0100
Message-ID: <two@example.org>
References: <one@example.org>
Content-Type: text/plain; charset=utf-8

Shall we meet?

> earlier words
`

func emails(list []mail.Address) (out []string) {
	for _, a := range list {
		out = append(out, a.Email)
	}
	return out
}

func TestReplies(t *testing.T) {
	o := original(t, letter)
	d := compose.Reply(o, me, mine)
	if got := emails(d.To); !slices.Equal(got, []string{"ada@example.org"}) || d.Cc != nil {
		t.Errorf("reply to %v, cc %v", got, d.Cc)
	}
	if d.Subject != "Re: Engines" || d.InReplyTo != "<two@example.org>" ||
		!slices.Equal(d.References, []string{"<one@example.org>", "<two@example.org>"}) {
		t.Errorf("subject %q, in-reply-to %q, references %v", d.Subject, d.InReplyTo, d.References)
	}
	want := "\n\nOn Sun, 1 Mar 2026 at 09:00 +0100, Ada Lovelace <ada@example.org> wrote:\n> Shall we meet?\n>\n>> earlier words"
	if d.Body != want {
		t.Errorf("body = %q, want %q", d.Body, want)
	}

	all := compose.ReplyAll(o, me, mine)
	if to, cc := emails(all.To), emails(all.Cc); !slices.Equal(to, []string{"ada@example.org", "bob@example.org"}) ||
		!slices.Equal(cc, []string{"carol@example.org"}) {
		t.Errorf("reply all to %v, cc %v", to, cc)
	}
}

func TestReplyHonoursReplyTo(t *testing.T) {
	o := original(t, "Reply-To: List <list@example.org>\n"+letter)
	if got := emails(compose.Reply(o, me, mine).To); !slices.Equal(got, []string{"list@example.org"}) {
		t.Errorf("to %v", got)
	}
	if got := emails(compose.ReplyAll(o, me, mine).To); !slices.Equal(got, []string{"list@example.org", "bob@example.org"}) {
		t.Errorf("all to %v", got)
	}
}

// A plus-address of one's own reaches one too. One's own plus-address says
// nothing of the address without the tag, which may be a shared one.
func TestReplyAllLeavesOutPlusAddressesOfOnesOwn(t *testing.T) {
	o := original(t, "From: ada@example.org\nTo: me+lists@example.org, Me+x+y@Example.org, team+bob@example.org\n"+
		"Cc: team@example.org, menu+me@example.org, me+lists@elsewhere.example\nSubject: x\n\nhi\n")
	d := compose.ReplyAll(o, me, []string{"me@example.org", "team+me@example.org"})
	if to, cc := emails(d.To), emails(d.Cc); !slices.Equal(to, []string{"ada@example.org", "team+bob@example.org"}) ||
		!slices.Equal(cc, []string{"team@example.org", "menu+me@example.org", "me+lists@elsewhere.example"}) {
		t.Errorf("to %v, cc %v", to, cc)
	}
}

func TestReplyToOnesOwnMessageGoesWhereItWent(t *testing.T) {
	o := original(t, "From: me@example.org\nTo: ada@example.org\nSubject: RE: x\n\nhi\n")
	d := compose.Reply(o, me, mine)
	if got := emails(d.To); !slices.Equal(got, []string{"ada@example.org"}) || d.Subject != "RE: x" {
		t.Errorf("to %v, subject %q", got, d.Subject)
	}
}

func TestQuotingHTML(t *testing.T) {
	o := original(t, "From: a@example.org\nContent-Type: text/html\n\n<p>Hello <b>there</b></p><blockquote>old</blockquote>\n")
	body := compose.Reply(o, me, mine).Body
	if !strings.Contains(body, "> Hello there\n") || !strings.Contains(body, "> old") || strings.Contains(body, "<b>") {
		t.Errorf("body = %q", body)
	}
}

const withFile = `From: a@example.org
Subject: Report
MIME-Version: 1.0
Content-Type: multipart/mixed; boundary=b

--b
Content-Type: text/plain

See attached.
--b
Content-Type: text/csv; charset=iso-8859-1
Content-Disposition: attachment; filename="=?utf-8?q?=C3=9Cbersicht.csv?="
Content-Transfer-Encoding: quoted-printable

K=F6ln,1
--b--
`

func TestForwardKeepsAttachmentsByReference(t *testing.T) {
	d := compose.Forward(original(t, withFile), me)
	if d.Subject != "Fwd: Report" || d.To != nil || *d.Original != id ||
		!slices.Equal(d.Attachments, []compose.Attachment{{Part: 1, Name: "Übersicht.csv"}}) {
		t.Errorf("draft = %+v", d)
	}
	for _, want := range []string{"Forwarded message", "From: a@example.org", "Subject: Report", "See attached."} {
		if !strings.Contains(d.Body, want) {
			t.Errorf("body lacks %q: %q", want, d.Body)
		}
	}

	d.To = []mail.Address{{Email: "b@example.org"}}
	raw, err := compose.Build(d, stamp, []compose.File{{Name: "Übersicht.csv", Type: "text/csv", Data: []byte("Köln,1")}})
	if err != nil {
		t.Fatal(err)
	}
	sent, err := render.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(sent.Attachments) != 1 || sent.Attachments[0].Name != "Übersicht.csv" || string(sent.AttachmentData(0)) != "Köln,1" ||
		!strings.Contains(sent.Plain, "See attached.") {
		t.Errorf("sent = %+v", sent)
	}
}

func TestHostileHeadersAreInert(t *testing.T) {
	// Encoded words decode to CR LF and a header of the sender's choosing.
	evil := "=?utf-8?q?x=0D=0ABcc:_evil@example.net=0D=0A?="
	o := original(t, "From: "+evil+" <ada@example.org>\n"+
		"Reply-To: =?utf-8?q?a=22_=3Cevil=40example.net=3E=2C_=22?= <reply@example.org>, \"a\\\n b\"@example.net\n"+
		"Subject: "+evil+"\n"+
		"Message-ID: <a@b>\x0cBcc: evil@example.net\n"+
		"References: <ok@example.org> <b\x01c@d> <=?utf-8?q?=0D?=@x>\n\nhi\n")
	d := compose.Reply(o, me, mine)
	d2, err := compose.ParseText(d.Text())
	if err != nil {
		t.Fatalf("%v\n%s", err, d.Text())
	}
	for _, draft := range []compose.Draft{d, d2} {
		if got := draft.Envelope().Recipients(); !slices.Equal(got, []string{"reply@example.org"}) {
			t.Errorf("recipients = %v", got)
		}
		raw, err := compose.Build(draft, stamp, nil)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := netmail.ReadMessage(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		if parsed.Header.Get("Bcc") != "" || parsed.Header.Get("Cc") != "" {
			t.Errorf("injected a header:\n%s", raw)
		}
		list, err := parsed.Header.AddressList("To")
		if err != nil || len(list) != 1 || list[0].Address != "reply@example.org" {
			t.Errorf("To = %v, %v:\n%s", list, err, raw)
		}
	}
}

func TestBccStaysOutOfTheMessage(t *testing.T) {
	d := compose.New(me)
	d.To = []mail.Address{{Email: "a@example.org"}}
	d.Bcc = []mail.Address{{Name: "Hidden", Email: "hidden@example.org"}}
	wire, err := compose.Build(d, stamp, nil)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(wire, []byte("hidden")) || bytes.Contains(wire, []byte("Bcc")) {
		t.Errorf("wire:\n%s", wire)
	}
	if !slices.Equal(d.Envelope().Recipients(), []string{"a@example.org", "hidden@example.org"}) {
		t.Errorf("recipients = %v", d.Envelope().Recipients())
	}
	kept, err := compose.BuildDraft(d, stamp, nil)
	if err != nil || !bytes.Contains(kept, []byte("Bcc: \"Hidden\" <hidden@example.org>")) {
		t.Errorf("draft copy, %v:\n%s", err, kept)
	}
}

// What is typed arrives as typed, through format=flowed and the transfer
// encoding, with every line of the message short enough for SMTP.
func TestBodyAndSubjectArrive(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("word ", 60))
	body := "Grüße,\n\n" + long + "\n From the start\n> " + long + "\nunbroken" + strings.Repeat("x", 1200) + "\n-- \nMe"
	d := compose.New(me)
	d.To = []mail.Address{{Name: "Jürgen Müller", Email: "j@example.org"}}
	d.Subject = "Grüße " + strings.Repeat("aus Köln ", 20) + strings.Repeat("y", 1100) + " =?utf-8?q?literal?="
	d.Body = body
	raw, err := compose.Build(d, stamp, nil)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.SplitSeq(string(raw), "\r\n") {
		if len(line) > 998 || strings.ContainsAny(line, "\r\n") {
			t.Errorf("bad line of %d bytes: %q", len(line), line)
		}
	}
	entity, err := message.Read(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	header := gomail.Header{Header: entity.Header}
	subject, _ := header.Subject()
	to, _ := header.AddressList("To")
	if subject != d.Subject || len(to) != 1 || to[0].Name != "Jürgen Müller" || header.Get("Message-ID") != stamp.MessageID {
		t.Errorf("subject %q, to %v", subject, to)
	}
	text, err := io.ReadAll(entity.Body)
	if err != nil {
		t.Fatal(err)
	}
	if got := unflow(string(text)); got != body {
		t.Errorf("body read back as %q\nwant %q", got, body)
	}
}

// unflow reads format=flowed the way RFC 3676 says, writing quotes as "> ".
func unflow(text string) string {
	var out []string
	open := false
	for line := range strings.SplitSeq(strings.TrimSuffix(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), "\n") {
		depth := len(line) - len(strings.TrimLeft(line, ">"))
		content := strings.TrimPrefix(line[depth:], " ")
		if open {
			out[len(out)-1] += content
		} else if depth > 0 {
			out = append(out, strings.Repeat(">", depth)+" "+content)
		} else {
			out = append(out, content)
		}
		open = content != "-- " && strings.HasSuffix(content, " ")
	}
	return strings.Join(out, "\n")
}

func TestTextRoundTrip(t *testing.T) {
	d := compose.Draft{
		From:        me,
		To:          []mail.Address{{Name: `Bob "the" <evil@example.net>, Jr.`, Email: "bob@example.org"}, {Name: "=?utf-8?q?x?=", Email: "c@example.org"}},
		Cc:          []mail.Address{{Name: "Jürgen", Email: "j@example.org"}},
		Bcc:         []mail.Address{{Email: "hidden@example.org"}},
		Subject:     "Re: a: b",
		InReplyTo:   "<two@example.org>",
		References:  []string{"<one@example.org>", "<two@example.org>"},
		Original:    &mail.MessageID{Folder: "Projects/rex and more", UIDValidity: 3, UID: 9},
		Attachments: []compose.Attachment{{Part: 2, Name: "a b.pdf"}, {Path: "/tmp/my file.txt"}},
		Body:        "\n\nHello\n\nTo: not a header\n",
	}
	got, err := compose.ParseText(d.Text())
	if err != nil {
		t.Fatalf("%v\n%s", err, d.Text())
	}
	if !reflect.DeepEqual(got, d) {
		t.Errorf("got  %#v\nwant %#v", got, d)
	}
	// As an editor may leave it: CR LF, a folded list and no final newline.
	got, err = compose.ParseText("from: me@example.org\r\nTo: a@example.org,\r\n\tb@example.org,\r\n\r\nhi")
	if err != nil || len(got.To) != 2 || got.Body != "hi" {
		t.Errorf("%+v, %v", got, err)
	}
}

func TestParseErrorsNameTheLine(t *testing.T) {
	for text, want := range map[string]struct {
		line int
		say  string
	}{
		"From: a@b.c\nTo: nobody\n\n":           {2, "To: not a list of addresses"},
		"From: a@b.c\nTo: \"a b\"@b.c\n\n":      {2, "not an email address"},
		"From: a@b.c\nTo: jürgen@b.c\n\n":       {2, "not an email address"},
		"From: a@b.c\nSubjct: x\n\n":            {2, "unknown header"},
		"From: a@b.c\nTo: a@b.c\nTo: d@e.f\n\n": {3, "twice"},
		"From: a@b.c\nhello there\n\n":          {2, "blank line"},
		"From: a@b.c\nSubject: x":               {2, "no blank line"},
		"To: a@b.c\n\n":                         {1, "no From"},
		"From: a@b.c, d@e.f\n\n":                {1, "one address"},
		"From: a@b.c\nIn-Reply-To: x\n\n":       {2, "message ID"},
		"From: a@b.c\nAttach-Part: x\n\n":       {2, "number"},
		"From: a@b.c\nOriginal: 1 INBOX\n\n":    {2, "UIDVALIDITY"},
		"From: a@b.c\nSubject: a\rBcc: x\n\n":   {2, "control character"},
		"From: a@b.c\n\nok\n\xff\n":             {4, "UTF-8"},
	} {
		_, err := compose.ParseText(text)
		var parse *compose.ParseError
		if !errors.As(err, &parse) || parse.Line != want.line || !strings.Contains(err.Error(), want.say) {
			t.Errorf("%q: %v, want line %d about %q", text, err, want.line, want.say)
		}
	}
}

func TestValidate(t *testing.T) {
	good := compose.New(me)
	good.To = []mail.Address{{Email: "a@example.org"}}
	if err := good.Validate(); err != nil {
		t.Error(err)
	}
	for want, change := range map[string]func(*compose.Draft){
		"no recipient":  func(d *compose.Draft) { d.To = nil },
		"From":          func(d *compose.Draft) { d.From = mail.Address{} },
		"Cc":            func(d *compose.Draft) { d.Cc = []mail.Address{{Email: "a@b\r\nRCPT"}} },
		"message ID":    func(d *compose.Draft) { d.InReplyTo = "<a@b> <c@d>" },
		"names none":    func(d *compose.Draft) { d.Attachments = []compose.Attachment{{Part: 1}} },
		"names no file": func(d *compose.Draft) { d.Attachments = []compose.Attachment{{}} },
	} {
		d := good
		change(&d)
		if err := d.Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}

// A sender that cannot be written to must not turn a reply to them into a
// message to everyone else.
func TestReplyToAnUnusableSenderGoesToNobody(t *testing.T) {
	for _, header := range []string{
		"From: Ada <ada@bücher.example>",
		"From: ada@[1.2.3.4]",
		"From: \"x y\"@good.org",
		"From: <<<",
		"From: dev@example.org, ada@[1.2.3.4]",
		"From: dev@example.org\r\nReply-To: ada@bücher.example",
	} {
		o := original(t, header+"\r\nTo: me@example.org, Bob <bob@third.org>\r\nSubject: s\r\n\r\nhi\r\n")
		d := compose.Reply(o, mail.Address{Email: "me@example.org"}, []string{"me@example.org", "dev@example.org"})
		if len(d.To) != 0 {
			t.Errorf("%q: the reply goes to %v", header, emails(d.To))
		}
	}
}

func TestWrappingDoesNotMakeASignatureMark(t *testing.T) {
	d := compose.Draft{From: mail.Address{Email: "a@b.c"}, Body: "-- " + strings.Repeat("x", 90) + "\n" + strings.Repeat("y", 70) + " -- " + strings.Repeat("z", 90)}
	raw, err := compose.Build(d, compose.Stamp{MessageID: "<1@b.c>"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, body, _ := strings.Cut(string(raw), "\r\n\r\n")
	if slices.Contains(strings.Split(body, "\r\n"), "-- ") {
		t.Errorf("a line of the body reads as the signature mark:\n%s", body)
	}
}

func TestALongNameMakesNoOverlongHeader(t *testing.T) {
	for _, name := range []string{strings.Repeat("n", 1500), strings.Repeat("é", 1500)} {
		long := []mail.Address{{Name: name, Email: "a@b.c"}}
		raw, err := compose.Build(compose.Draft{From: long[0], To: long}, compose.Stamp{MessageID: "<1@b.c>"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.SplitSeq(string(raw), "\r\n") {
			if len(line) > 998 {
				t.Errorf("a line of %d bytes", len(line))
			}
		}
	}
}

func TestASavedDraftReadsBack(t *testing.T) {
	want := compose.Draft{
		From: mail.Address{Name: "Me", Email: "me@example.org"},
		To:   []mail.Address{{Name: "Ada", Email: "ada@example.org"}},
		Cc:   []mail.Address{{Email: "c@example.org"}},
		Bcc:  []mail.Address{{Email: "hidden@example.org"}},

		Subject: "Re: Grüße", InReplyTo: "<1@example.org>", References: []string{"<0@example.org>", "<1@example.org>"},
		Body: "A paragraph that is long enough that it is certainly broken on the way out, and has to be joined again when it is read.\n\n> quoted\n>> deeper\n\n-- \nMe\n",
	}
	raw, err := compose.BuildDraft(want, compose.Stamp{MessageID: "<d@example.org>"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, incomplete, err := compose.ParseSaved(context.Background(), mail.MessageID{Folder: "Drafts", UIDValidity: 1, UID: 2}, raw)
	if err != nil || incomplete {
		t.Fatal(err, incomplete)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}
