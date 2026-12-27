package devimap

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
)

// samplesFolder holds the mail that exercises the reader. It is apart from the
// inbox, so that its messages do not change the counts there.
const samplesFolder = "Samples"

// samples is the messages of samplesFolder, oldest first.
func samples() []letter {
	sample := func(from, subject string, age time.Duration, content string) letter {
		return letter{folder: samplesFolder, from: from, subject: subject, age: age, flags: []imap.Flag{imap.FlagSeen}, content: content}
	}
	return []letter{
		sample("Account Team <security@example.net>", "=?utf-8?q?Verify_=1B[2J=1B[31m_your_account?=", 5*time.Hour, hostile()),
		sample("Ken Thompson <ken@example.org>", "Re: Release plan", 4*time.Hour, plain(thread()...)),
		sample("Metrics <metrics@example.org>", "Sprint numbers", 3*time.Hour, numbers),
		sample("Margaret Hamilton <margaret@example.org>", "Whiteboard photo", 2*time.Hour, whiteboard()),
		sample("The Weekly Byte <news@example.org>", "Faster builds, fewer surprises", time.Hour, newsletter()),
	}
}

func html(body string) string {
	return "Content-Type: text/html; charset=utf-8\n\n" + body + "\n"
}

func newsletter() string {
	var stories strings.Builder
	for i, title := range []string{"Caches keyed on content", "Smaller container images", "Flaky tests, ranked", "A faster linker", "What we read"} {
		fmt.Fprintf(&stories, `<tr><td style="padding:16px 24px;border-top:1px solid #dddddd">
<h2 style="margin:0;color:#1a73e8">%d. %s</h2>
<p>We measured it on our own tree. The first build fills the cache, and the ones after it
reuse <strong>every object</strong> whose inputs did not change, on any machine.</p>
<p><a href="https://news.example.org/story/%d">Read story %d</a></p></td></tr>
`, i+1, title, i+1, i+1)
	}
	return parts("alternative",
		"Content-Type: text/plain; charset=utf-8\n\nRead this on the web: https://news.example.org/w50\n",
		html(`<!DOCTYPE html><html><body style="margin:0;background:#f4f4f4;font-family:sans-serif;color:#222222">
<div style="display:none;max-height:0;overflow:hidden">Preheader that no one should see</div>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" bgcolor="#f4f4f4"><tr><td align="center">
<table role="presentation" width="600" cellpadding="0" cellspacing="0" bgcolor="#ffffff">
<tr><td bgcolor="#202a44" style="padding:20px 24px">
  <a href="https://news.example.org/"><img src="https://img.example.org/logo.png" alt="The Weekly Byte" width="200" height="48" style="color:#ffffff"></a>
</td></tr>
<tr><td style="padding:24px 24px 8px">
  <h1 style="margin:0">Faster builds, fewer surprises</h1>
  <p>A cache that keys on <strong>content</strong> instead of <em>timestamps</em> cut our
     clean build from nine minutes to <span style="color:#d93025">two</span>.</p>
  <ul><li>Hash the inputs, not the clock.</li><li>Keep the toolchain in the key.</li></ul>
  <table role="presentation"><tr><td bgcolor="#1a73e8" style="border-radius:4px;padding:10px 18px">
    <a href="https://news.example.org/w50?utm=mail" style="color:#ffffff;text-decoration:none">Read the whole issue</a>
  </td></tr></table>
</td></tr>
`+stories.String()+`<tr><td style="padding:16px 24px;color:#999999;font-size:12px">
  You get this because you subscribed. <a href="https://news.example.org/unsubscribe">Unsubscribe</a>
  <img src="https://track.example.org/open.gif" width="1" height="1" alt="">
</td></tr>
</table></td></tr></table></body></html>`))
}

// sketch is a drawing of three coloured boxes joined by lines.
func sketch() []byte {
	const width, height = 320, 128
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	paint := func(r image.Rectangle, c color.NRGBA) {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				img.SetNRGBA(x, y, c)
			}
		}
	}
	paint(img.Bounds(), color.NRGBA{250, 250, 245, 255})
	paint(image.Rect(16, 62, 304, 66), color.NRGBA{40, 40, 40, 255})
	for i, c := range []color.NRGBA{{217, 48, 37, 255}, {26, 115, 232, 255}, {24, 128, 56, 255}} {
		paint(image.Rect(24+i*104, 32, 88+i*104, 96), c)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		panic(err) // encoding to memory does not fail
	}
	return b.Bytes()
}

func whiteboard() string {
	return parts("related",
		html(`<p>Here is the <b>whiteboard</b> from this morning:</p>
<p><img src="cid:board@example.org" alt="Whiteboard sketch"></p>
<p>Red is the client, blue the plugin, green the server.</p>`),
		"Content-Type: image/png; name=\"board.png\"\nContent-ID: <board@example.org>\n"+
			"Content-Disposition: inline; filename=\"board.png\"\nContent-Transfer-Encoding: base64\n\n"+
			base64.StdEncoding.EncodeToString(sketch()))
}

var numbers = html(`<p>This sprint against the last:</p>
<table border="1">
<tr><th>Metric</th><th align="right">Last</th><th align="right">This</th></tr>
<tr><td>Build time</td><td align="right">9m 02s</td><td align="right">2m 11s</td></tr>
<tr><td>Test failures</td><td align="right">17</td><td align="right">3</td></tr>
<tr><td>Open issues</td><td align="right">42</td><td align="right">38</td></tr>
</table>
<p>Details are on the <a href="https://metrics.example.org/sprint">dashboard</a>.</p>`)

func thread() []string {
	out := []string{
		"Sounds right. I would ship the reader first and the composer after it.",
		"On Monday Dennis Ritchie wrote:",
		"> I want the release cut on Friday, with whatever is ready by then.\n> The notes are at https://example.org/release/notes and need a reader.\n>\n> > Can we slip a week?\n> > The image work is not done.",
	}
	for i := 1; i <= 25; i++ {
		out = append(out, fmt.Sprintf("Point %d: the plan for this part has not changed since we last spoke about it, and nobody has objected to it.", i))
	}
	return append(out, "Ken")
}

// hostile tries to send the terminal commands, to run a script, to pass one
// address off as another and to reach a server on the reader's own network.
func hostile() string {
	return html("<p>Dear customer\x1b[2J\x1b]52;c;cm0gLXJm\x07 &#27;[31m &#x202e;txt.exe &#x10eeee;</p>\n" +
		`<p><a href="javascript:alert(1)">Click to verify</a></p>
<p>Sign in at <a href="https://evil.example.net/login">https://www.example.org/login</a></p>
<p>Or <a href="https://example.org@evil.example.net/x"><b>www.</b>example.org</a></p>
<p><a href="http://localhost:8080/admin">Your local console</a></p>
<p><img src="http://127.0.0.1:9/pixel.png" alt="Status badge" width="80" height="20"></p>
` + "<pre>pre \x1b[1mbold\x1b[0m \x1b_Ga=d\x1b\\</pre>")
}
