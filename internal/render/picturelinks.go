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

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"rex-mail/internal/remote"
)

// maxLinkRects is how many rectangles of links are looked at in one page.
const maxLinkRects = 2000

// linkScript writes into the page where the links of the message show. It
// measures again and again, for images move the links as they load.
//
// A rectangle counts if the link is what is there at one of 9 points in it, so
// that links which are hidden, clipped, covered or cut off are left out. An
// element of the message can take the place of a method by its name, so the
// methods are taken from the prototypes.
var linkScript = `(()=>{const out=document.querySelector("pre"),frame=document.querySelector("div").shadowRoot.querySelector("iframe"),D=Document.prototype,E=Element.prototype;
const measure=()=>{const d=frame.contentDocument,found=[];let left=` + strconv.Itoa(maxLinkRects) + `;
for(const a of D.querySelectorAll.call(d,"a[href]")){if(left<=0)break;
const href=E.getAttribute.call(a,"href"),rects=[];if(href.length>` + strconv.Itoa(remote.MaxLinkBytes) + `)continue;
for(const e of [a,...E.querySelectorAll.call(a,"*")]){if(left<=0)break;
for(const r of E.getClientRects.call(e)){if(left<=0)break;left--;
if(r.width<1||r.height<1)continue;
if([.5,.1,.9].some(y=>[.5,.1,.9].some(x=>a.contains(D.elementFromPoint.call(d,r.x+r.width*x,r.y+r.height*y)))))rects.push([r.x,r.y,r.right,r.bottom])}}
if(rects.length)found.push({href,rects})}
out.textContent=JSON.stringify(found)};
setInterval(measure,1000)})()`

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
		slices.SortFunc(areas, func(a, b image.Rectangle) int {
			return cmp.Or(a.Min.Y-b.Min.Y, a.Min.X-b.Min.X)
		})
		links = append(links, PictureLink{URL: url, Areas: areas})
	}
	return links
}
