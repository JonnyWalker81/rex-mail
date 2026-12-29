package render

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"rex-mail/internal/term"
)

// maxNesting is how deep in the element tree text is still read.
const maxNesting = 400

var (
	// skipped elements have nothing to read in them.
	skipped = []atom.Atom{
		atom.Head, atom.Style, atom.Script, atom.Title, atom.Template, atom.Svg, atom.Math,
		atom.Iframe, atom.Object, atom.Embed, atom.Select, atom.Textarea, atom.Audio,
		atom.Video, atom.Canvas, atom.Map,
	}
	blocks = []atom.Atom{
		atom.Address, atom.Article, atom.Aside, atom.Body, atom.Caption, atom.Center,
		atom.Dd, atom.Details, atom.Dialog, atom.Div, atom.Dl, atom.Dt, atom.Fieldset,
		atom.Figcaption, atom.Figure, atom.Footer, atom.Form, atom.H1, atom.H2, atom.H3,
		atom.H4, atom.H5, atom.H6, atom.Header, atom.Html, atom.Li, atom.Main, atom.Nav,
		atom.P, atom.Pre, atom.Section, atom.Summary, atom.Table, atom.Tbody, atom.Td,
		atom.Tfoot, atom.Th, atom.Thead, atom.Tr,
	}
	spacedElements = []atom.Atom{
		atom.Dl, atom.Figure, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6,
		atom.P, atom.Pre,
	}
)

// state is what an element's text inherits from it.
type state struct {
	bold, italic, underline bool
	fg, bg                  *rgb
	link                    string
	refused                 string // the address of a link that is not to be one
	pre                     bool
	unseen                  bool // too small to read, as hidden preheaders are
	margin                  bool // a paragraph here is spaced
	lists                   int  // how many lists this is inside
	depth                   int
}

type walker struct {
	ctx    context.Context
	inline map[string][]byte
	remote map[string][]byte // data of remote images, by address
	wanted []string          // the addresses of the remote images
	listed map[string]bool   // those in wanted

	sources  map[string]*source // of the pictures, by the address in the HTML
	pictures int                // how many are shown
	pixels   int                // decoded for them
	leftOut  bool               // there are more

	misleading map[string]bool // see Doc
}

// builder collects the blocks of one container.
type builder struct {
	blocks []block
	lines  [][]run // of the paragraph being read
	margin bool

	misleading map[string]bool // the walker's
}

// htmlBlocks is the blocks of an HTML body, and what the walk found.
func htmlBlocks(ctx context.Context, body string, inline map[string][]byte, opts TextOptions) ([]block, *walker, error) {
	w := &walker{ctx: ctx, inline: inline, remote: opts.Remote, listed: map[string]bool{}, sources: map[string]*source{}, misleading: map[string]bool{}}
	doc, err := html.ParseWithOptions(strings.NewReader(body), html.ParseOptionEnableScripting(false))
	if err != nil {
		return nil, w, err
	}
	b := builder{misleading: w.misleading}
	w.children(doc, state{}, &b)
	b.flush()
	return b.blocks, w, nil
}

func (w *walker) children(n *html.Node, st state, b *builder) {
	for c := range n.ChildNodes() {
		w.node(c, st, b)
	}
}

func (w *walker) node(n *html.Node, st state, b *builder) {
	if w.ctx.Err() != nil {
		return
	}
	switch n.Type {
	case html.TextNode:
		if !st.unseen {
			w.text(n.Data, st, b)
		}
	case html.ElementNode:
		w.element(n, st, b)
	default:
		w.children(n, st, b)
	}
}

func (w *walker) element(n *html.Node, st state, b *builder) {
	css := styleOf(n)
	st.depth++
	if slices.Contains(skipped, n.DataAtom) || hidden(n, css) || st.depth > maxNesting {
		return
	}
	isBlock := slices.Contains(blocks, n.DataAtom) || css["display"] == "block"
	st = st.enter(n, css, isBlock)

	switch n.DataAtom {
	case atom.Br:
		if len(b.lines) == 0 {
			b.lines = [][]run{nil}
		}
		b.lines = append(b.lines, nil)
	case atom.Hr:
		b.add(rule{})
	case atom.Ul, atom.Ol:
		w.list(n, st, b)
	case atom.Img:
		w.image(n, css, st, b)
	case atom.Table:
		w.table(n, st, b)
	default:
		switch {
		case quoted(n):
			inside := builder{misleading: w.misleading}
			w.children(n, st, &inside)
			inside.flush()
			b.add(quote{inside.blocks})
		case isBlock:
			b.flush()
			w.children(n, st, b)
			b.flush()
		default:
			w.children(n, st, b)
		}
	}
}

// quoted reports whether n holds a quoted message. Gmail also wraps the line
// that introduces a quote in a gmail_quote element, around the blockquote.
func quoted(n *html.Node) bool {
	if n.DataAtom == atom.Blockquote {
		return true
	}
	if !slices.Contains(strings.Fields(attr(n, "class")), "gmail_quote") {
		return false
	}
	for c := range n.Descendants() {
		if c.DataAtom == atom.Blockquote {
			return false
		}
	}
	return true
}

// enter is the state inside n.
func (st state) enter(n *html.Node, css map[string]string, isBlock bool) state {
	if isBlock {
		st.margin = slices.Contains(spacedElements, n.DataAtom)
	}
	switch n.DataAtom {
	case atom.B, atom.Strong, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6, atom.Th:
		st.bold = true
	case atom.I, atom.Em, atom.Cite, atom.Var:
		st.italic = true
	case atom.U, atom.Ins:
		st.underline = true
	case atom.A:
		st.link, st.refused = hyperlink(attr(n, "href"))
	case atom.Pre:
		st.pre = true
	case atom.Mark:
		st.bg = &rgb{255, 255, 0}
	}

	switch w := css["font-weight"]; {
	case w == "bold" || w == "bolder" || w >= "600" && w <= "900":
		st.bold = true
	case w == "normal" || w == "400":
		st.bold = false
	}
	switch css["font-style"] {
	case "italic", "oblique":
		st.italic = true
	case "normal":
		st.italic = false
	}
	if strings.Contains(css["text-decoration"], "underline") {
		st.underline = true
	}
	if strings.HasPrefix(css["white-space"], "pre") {
		st.pre = true
	}
	if size, ok := css["font-size"]; ok {
		number := strings.TrimRight(size, "abcdefghijklmnopqrstuvwxyz% ")
		v, err := strconv.ParseFloat(number, 64)
		st.unseen = err == nil && (v == 0 || v <= 1 && strings.HasSuffix(size, "px"))
	}

	if c := parseColor(attr(n, "color")); c != nil && n.DataAtom == atom.Font {
		st.fg = c
	}
	if c := parseColor(css["color"]); c != nil {
		st.fg = c
	}
	// A background is kept on a run of words or a button. Behind a whole part
	// of the page it would paint stripes across the terminal.
	if c := background(n, css); c != nil && !c.neutral() && (!isBlock || button(n)) {
		st.bg = c
	}
	return st
}

func background(n *html.Node, css map[string]string) *rgb {
	if c := parseColor(css["background-color"]); c != nil {
		return c
	}
	for _, word := range strings.Fields(css["background"]) {
		if c := parseColor(word); c != nil {
			return c
		}
	}
	return parseColor(attr(n, "bgcolor"))
}

// button reports whether n is a few linked words, as the buttons that mail
// builds out of table cells are.
func button(n *html.Node) bool {
	length, linked := 0, false
	for c := range n.Descendants() {
		switch {
		case c.Type == html.TextNode:
			length += len(strings.TrimSpace(c.Data))
		case c.DataAtom == atom.A:
			linked = true
		}
		if length > 40 {
			return false
		}
	}
	return linked
}

func (st state) style() term.Style {
	s := term.Style{Bold: st.bold, Italic: st.italic, Underline: st.underline || st.link != ""}
	switch {
	case st.bg != nil:
		fg := st.fg
		if fg == nil || contrast(*fg, *st.bg) < readable {
			fg = &white
			if contrast(white, *st.bg) < readable {
				fg = &black
			}
		}
		s.FG, s.BG = fg.term(), st.bg.term()
	case st.fg != nil && contrast(*st.fg, darkPage) >= readable:
		s.FG = st.fg.term()
	}
	return s
}

// styleOf reads an element's style attribute.
func styleOf(n *html.Node) map[string]string {
	css := map[string]string{}
	for declaration := range strings.SplitSeq(attr(n, "style"), ";") {
		property, value, ok := strings.Cut(declaration, ":")
		if !ok {
			continue
		}
		value, _, _ = strings.Cut(strings.ToLower(value), "!")
		css[strings.ToLower(strings.TrimSpace(property))] = strings.TrimSpace(value)
	}
	return css
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func hidden(n *html.Node, css map[string]string) bool {
	zero := func(property string) bool {
		v := css[property]
		return v == "0" || v == "0px"
	}
	return slices.ContainsFunc(n.Attr, func(a html.Attribute) bool { return a.Key == "hidden" }) ||
		css["display"] == "none" ||
		css["visibility"] == "hidden" ||
		zero("opacity") ||
		css["overflow"] == "hidden" && (zero("max-height") || zero("height") || zero("max-width"))
}

// text adds a text node to the paragraph, collapsing its white space unless it
// is preformatted.
func (w *walker) text(data string, st state, b *builder) {
	if len(b.lines) == 0 {
		b.lines = [][]run{nil}
	}
	style := st.style()
	add := func(text string) {
		if text != "" {
			w.add(b, st, run{text: text, style: style, link: st.link, refused: st.refused})
		}
	}

	if st.pre {
		for i, line := range strings.Split(data, "\n") {
			if i > 0 {
				b.lines = append(b.lines, nil)
			}
			add(term.Clean(expandTabs(line), 0))
		}
		return
	}

	text := collapse(data)
	if line := b.lines[len(b.lines)-1]; len(line) == 0 || strings.HasSuffix(line[len(line)-1].text, " ") {
		text = strings.TrimPrefix(text, " ")
	}
	add(term.Clean(text, 0))
}

// add puts a run at the end of the paragraph.
func (w *walker) add(b *builder, st state, r run) {
	if len(b.lines) == 0 {
		b.lines = [][]run{nil}
	}
	if !blank([]run{r}) {
		b.margin = st.margin
	}
	b.lines[len(b.lines)-1] = append(b.lines[len(b.lines)-1], r)
}

// collapse turns each stretch of HTML white space into one space. A no-break
// space is not white space to HTML.
func collapse(s string) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		switch r {
		case ' ', '\t', '\n', '\r', '\f':
			space = true
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteRune(r)
	}
	if space {
		b.WriteByte(' ')
	}
	return b.String()
}

// flush ends the paragraph being read. Blank lines inside it are kept, one at
// a time. Those around it become a gap, except a last <br>, which a browser
// does not show either. Spacer elements leave nothing at all.
func (b *builder) flush() {
	var lines [][]run
	blanks := 0
	for _, line := range b.lines {
		if blank(line) {
			blanks++
			continue
		}
		if blanks > 0 {
			if len(lines) > 0 {
				lines = append(lines, nil)
			} else {
				b.blocks = append(b.blocks, gap{})
			}
			blanks = 0
		}
		lines = append(lines, showDestinations(line, b.misleading))
	}
	b.lines = nil
	if len(lines) > 0 {
		b.blocks = append(b.blocks, &paragraph{lines: lines, margin: b.margin})
	}
	if blanks > 1 {
		b.blocks = append(b.blocks, gap{})
	}
}

func (b *builder) add(x block) {
	b.flush()
	b.blocks = append(b.blocks, x)
}

func (w *walker) list(n *html.Node, st state, b *builder) {
	l := &list{ordered: n.DataAtom == atom.Ol, start: 1, nested: st.lists > 0}
	if start, err := strconv.Atoi(attr(n, "start")); err == nil {
		l.start = start
	}
	st.lists++
	st.margin = false
	for c := range n.ChildNodes() {
		item := builder{misleading: w.misleading}
		w.node(c, st, &item)
		item.flush()
		switch {
		case len(item.blocks) == 0:
		case c.DataAtom == atom.Li || len(l.items) == 0:
			l.items = append(l.items, item.blocks)
		default: // a list put beside the items, not inside one
			l.items[len(l.items)-1] = append(l.items[len(l.items)-1], item.blocks...)
		}
	}
	b.add(l)
}
