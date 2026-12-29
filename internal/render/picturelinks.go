package render

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"math"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"rex-mail/internal/remote"
	"rex-mail/internal/term"
)

const (
	// maxLinkRects is how many rectangles of links are looked at in one page.
	maxLinkRects = 2000
	// maxLinkAreas is how many areas a link has. One with more has the area
	// around them all.
	maxLinkAreas = 32
	// maxLinkWords is how much of the words of a link is read.
	maxLinkWords = 2000
)

// linkScript writes into the page where the links of the message show. It does
// so just before the page is drawn, for images move the links as they load. The
// browser's clock waits for what is loading.
//
// A rectangle counts as far as the link is what is there, so that links which
// are hidden, clipped, covered or cut off are left out or cut to what shows. If
// the link is not at all of 5 points in it, 8 by 8 tiles of it are tried.
//
// The browser's clock stands still while a script runs, so the time is bounded
// by counting: looking up a point can take as long as the page has elements.
// Points and boxes are taken to whole pixels, so those by the edges are 2 in.
//
// An element of the message can take the place of a method by its name, so the
// methods are taken from the prototypes.
//
// The words of a link are those that show, where the browser can tell. Reading
// them counts against the work too.
var linkScript = `(()=>{const out=document.querySelector("pre"),frame=document.querySelector("div").shadowRoot.querySelector("iframe"),D=Document.prototype,E=Element.prototype;
setTimeout(()=>{const d=frame.contentDocument,found=[],size=D.querySelectorAll.call(d,"*").length;let left=` + strconv.Itoa(maxLinkRects) + `,work=3e7;
for(const a of D.querySelectorAll.call(d,"a[href]")){if(left<=0||work<=0)break;
const href=E.getAttribute.call(a,"href"),rects=[];if(href.length>` + strconv.Itoa(remote.MaxLinkBytes) + `)continue;
const hit=(x,y)=>{work-=size;return a.contains(D.elementFromPoint.call(d,x,y))};
const inside=E.querySelectorAll.call(a,"*");work-=100*inside.length;
for(const e of [a,...inside]){if(left<=0||work<=0)break;
for(const r of E.getClientRects.call(e)){if(left<=0||work<=0)break;left--;
const x=Math.max(r.x,0),y=Math.max(r.y,0),w=Math.min(r.right,frame.clientWidth)-x,h=Math.min(r.bottom,frame.clientHeight)-y;
if(!(w>=1&&h>=1))continue;
const m=Math.min(Math.max(w/10,2),w/2),n=Math.min(Math.max(h/10,2),h/2);
if([[x+w/2,y+h/2],[x+m,y+n],[x+w-m,y+n],[x+m,y+h-n],[x+w-m,y+h-n]].every(([i,j])=>hit(i,j))){rects.push([x,y,x+w,y+h]);continue}
let x0=8,y0=8,x1=0,y1=0;
for(let j=0;j<8;j++)for(let i=0;i<8;i++)if(hit(x+w*(i+.5)/8,y+h*(j+.5)/8)){x0=Math.min(x0,i);y0=Math.min(y0,j);x1=Math.max(x1,i+1);y1=Math.max(y1,j+1)}
if(x1>0)rects.push([x+w*x0/8,y+h*y0/8,x+w*x1/8,y+h*y1/8])}}
if(rects.length){const words=String(a.innerText??a.textContent).trim().slice(0,` + strconv.Itoa(maxLinkWords) + `);work-=words.length;found.push({href,words,rects})}}
out.textContent=JSON.stringify(found)},` + strconv.Itoa(virtualTime-100) + `)})()`

// linkScriptHash lets linkScript, and no other, run.
var linkScriptHash = func() string {
	sum := sha256.Sum256([]byte(linkScript))
	return base64.StdEncoding.EncodeToString(sum[:])
}()

// readLinks reads what linkScript left in the dump of a page, as links of its
// picture. It returns none if that cannot be read.
func readLinks(dump []byte, scale float64, picture []byte) []PictureLink {
	config, err := png.DecodeConfig(bytes.NewReader(picture))
	if err != nil {
		return nil
	}
	document, err := html.Parse(bytes.NewReader(dump))
	if err != nil {
		return nil
	}
	var found []struct {
		Href  string
		Words string
		Rects [][4]float64 // left, top, right, bottom in CSS pixels
	}
	for n := range document.Descendants() {
		if n.DataAtom == atom.Pre && n.FirstChild != nil {
			if json.Unmarshal([]byte(n.FirstChild.Data), &found) != nil {
				return nil
			}
			break
		}
	}

	bounds := image.Rect(0, 0, config.Width, config.Height)
	var links []PictureLink
	for _, f := range found {
		url, _ := hyperlink(f.Href)
		if url == "" {
			continue
		}
		var areas []image.Rectangle
		for _, r := range f.Rects {
			area := image.Rect(
				int(math.Floor(r[0]*scale)), int(math.Floor(r[1]*scale)),
				int(math.Ceil(r[2]*scale)), int(math.Ceil(r[3]*scale)),
			).Intersect(bounds)
			if area.Empty() || slices.ContainsFunc(areas, area.In) {
				continue
			}
			areas = append(slices.DeleteFunc(areas, func(a image.Rectangle) bool { return a.In(area) }), area)
		}
		if len(areas) == 0 {
			continue
		}
		if len(areas) > maxLinkAreas {
			var around image.Rectangle
			for _, a := range areas {
				around = around.Union(a)
			}
			areas = []image.Rectangle{around}
		}
		slices.SortFunc(areas, func(a, b image.Rectangle) int {
			return cmp.Or(a.Min.Y-b.Min.Y, a.Min.X-b.Min.X)
		})
		// Each line is judged by itself, as in the text.
		misled := slices.ContainsFunc(strings.Split(f.Words, "\n"), func(line string) bool {
			return misleading(strings.TrimSpace(term.Clean(line, 0)), url)
		})
		links = append(links, PictureLink{URL: url, Areas: areas, Misleading: misled})
	}
	return links
}
