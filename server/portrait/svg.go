package portrait

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lesomnus/payday/pdpb"
)

// # An SVG, read and written again
//
// An SVG is a document, and one opened by its address runs what it holds, in
// the origin that served it; roster serves pictures from its own. So what is
// kept of an SVG is not the file: it is what roster understood of the file,
// written again by roster ([SVG.Bytes]). Every element and attribute name in
// what is kept is a string of `svglists.go`, and every value is escaped here,
// so a parser that reads it later cannot read something this one did not. No
// byte range of what was handed over is kept.
//
// What is wrong with a file is said, not mended: a thing that runs, reaches
// outside the file, or is not on the lists is a finding that names it and its
// line, every one of them met in one reading ([SVGError]). What says nothing
// of the drawing -- an editor's own elements and attributes, `metadata`,
// `title`, `desc`, comments -- is left out without a word, as a photograph's
// metadata is.
//
// It is read by `encoding/xml`, strictly, with no entities but XML's five and
// no other encoding than UTF-8, and with the names it hands over carrying
// their namespace, so what an element is, is decided by its namespace and
// not by the prefix a file gave it. `encoding/xml` holds a document to less
// than XML does in two places, and they are held here: an attribute named
// twice, and a second element after the root, are each not well-formed.
//
// # How large it is, and its crop
//
// An SVG has no pixels: its root says the box it draws, and what is kept says
// it one way -- a `viewBox`, and a `width` and a `height` that are its two
// sides -- so what an `img` takes as its size and what a crop is fractions of
// are the same rectangle. A crop is roster's to apply, as it is for pixels
// ([SVG.Variant]): the kept drawing inside an outer `svg` that shows what the
// crop keeps, turned as `image.proto` says.
//
// # What it costs whoever looks at it
//
// Every browser that shows it draws it, so what it draws is bounded: at most
// [MaxSVGBytes] handed over, at most 64 elements deep, and at most
// [MaxSVGShapes] elements once each `use` is followed to what it draws. A
// `use` that draws itself, or nothing, is refused.
//
// The count is of what `use` repeats, and of nothing a `url(#…)` names: a
// marker drawn at each vertex, a pattern, a mask, a clip, a filter. What
// bounds those is the file's 256 KiB, and that a pattern or a filter is
// drawn over the pixels shown, not once for each shape.

const (
	// MaxSVGBytes is the most an SVG may weigh.
	MaxSVGBytes = 256 << 10

	// MaxSVGShapes is the most elements an SVG may draw once its `use`
	// elements are followed: an element is one and the sum of its children,
	// and a `use` is one and what the element it names comes to.
	MaxSVGShapes = 20000
)

const (
	// svgDeepest is how deep elements may be nested, the root one deep.
	svgDeepest = 64

	// svgSaid is how many findings an [SVGError] says.
	svgSaid = 8

	// svgCountCap is where counting what is drawn stops adding: far past
	// [MaxSVGShapes], and short of overflowing.
	svgCountCap = 1 << 62
)

// ErrSVG is an SVG roster does not take. The error is a [*SVGError].
var ErrSVG = errors.New("an SVG roster does not take")

// SVGError is an SVG refused, and why.
type SVGError struct {
	Findings []SVGFinding // the first eight, in the order they were met
	More     int          // how many more there were
}

// SVGFinding is one thing wrong with an SVG.
type SVGFinding struct {
	Line int    // where in the file, from 1; 0 where it is of the whole file
	What string // what it is
}

func (e *SVGError) Error() string {
	parts := make([]string, 0, len(e.Findings)+1)
	for _, f := range e.Findings {
		if f.Line > 0 {
			parts = append(parts, fmt.Sprintf("line %d: %s", f.Line, f.What))
		} else {
			parts = append(parts, f.What)
		}
	}
	if e.More > 0 {
		parts = append(parts, fmt.Sprintf("and %d more", e.More))
	}

	return strings.Join(parts, "; ")
}

func (e *SVGError) Is(err error) bool { return err == ErrSVG }

// SVG is a drawing as roster understood it: what [ReadSVG] kept of a file.
type SVG struct {
	root *svgNode

	// box is the root's `viewBox`: x, y, width and height.
	box [4]float64

	// xlink is whether an `xlink:href` is kept, and so declared.
	xlink bool

	// written is the document again, as [SVG.Bytes] answers it.
	written []byte
}

// svgNode is an element kept, or the character data kept inside one (a node
// with no name).
type svgNode struct {
	name  string
	attrs []svgAttr
	kids  []*svgNode
	text  []byte
	line  int
}

// svgAttr is an attribute kept, by the name it is written with.
type svgAttr struct{ name, value string }

func (n *svgNode) attr(name string) (string, bool) {
	for _, a := range n.attrs {
		if a.name == name {
			return a.value, true
		}
	}

	return "", false
}

// IsSVG is whether `b` is to be read as an SVG: none of the four rasters by
// its first bytes, and, after an optional UTF-8 byte-order mark and
// whitespace, beginning with `<`.
func IsSVG(b []byte) bool {
	switch {
	case bytes.HasPrefix(b, []byte{0xFF, 0xD8, 0xFF}),
		bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")),
		bytes.HasPrefix(b, []byte("GIF87a")),
		bytes.HasPrefix(b, []byte("GIF89a")),
		len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return false
	}
	b = bytes.TrimLeft(bytes.TrimPrefix(b, svgBOM), " \t\r\n")

	return len(b) > 0 && b[0] == '<'
}

var svgBOM = []byte("\xEF\xBB\xBF")

// ReadSVG reads an SVG and holds it to the lists: what it answers is what it
// understood, and [SVG.Bytes] writes it. More than [MaxSVGBytes] is
// [ErrTooLarge] before anything is read; anything else refused is [ErrSVG],
// saying every finding.
func ReadSVG(b []byte) (*SVG, error) {
	if len(b) > MaxSVGBytes {
		return nil, fmt.Errorf("%w: %d bytes, and the most an SVG may weigh is %d", ErrTooLarge, len(b), MaxSVGBytes)
	}

	r := svgReader{}
	r.read(bytes.TrimPrefix(b, svgBOM))
	if r.err() != nil {
		return nil, r.err()
	}

	s := &SVG{root: r.root, box: r.box, xlink: r.xlink}
	s.written = s.write()

	return s, nil
}

// Bytes is the document again, as roster writes it: the same every time for
// the same file, and read again by [ReadSVG] to the same bytes.
func (s *SVG) Bytes() []byte { return bytes.Clone(s.written) }

// Box is the rectangle the drawing is of, in its own units: its `viewBox`.
// A crop is fractions of its sides.
func (s *SVG) Box() (x, y, w, h float64) { return s.box[0], s.box[1], s.box[2], s.box[3] }

// Variant is what is drawn of the SVG for a crop: the document, the two
// sides of what it shows, and the crop it is. `square` is a portrait's: the
// largest centred square of what the crop keeps, as a raster's is.
//
// Where that is the whole box, unturned, it is [SVG.Bytes] itself and the
// crop answered is nil. Otherwise it is the kept document inside an outer
// `svg` whose box is what the crop keeps, turned as `image.proto` says: a
// point `p` of the box, from its top left, is seen at R(θ)·(p − c) plus half
// the sides kept, where `c` is the middle of what is kept and R(θ) is a turn
// clockwise, which is SVG's `rotate(θ)`.
//
// The clip and the turn are roster's own, and hold whatever the drawing says
// of itself. A sheet inside the drawing matches roster's elements too (`g`,
// `svg`, `*`), a property a sheet sets outranks an attribute, and a root that
// says `overflow="visible"` does not clip. So the turn is said twice on the
// `g` -- as an attribute, for what reads no CSS, and as its `style`, which
// outranks a sheet -- and the clip is an `svg` of roster's between it and the
// kept root, `overflow` hidden the same two ways, the box's size, inside
// which the kept root draws the box at its own size. What a turn shows
// beyond the box is nothing.
//
// What still reaches roster's three elements -- a sheet's `!important`, or
// another property set on every `g` or `svg` (an opacity, a filter) -- is the
// drawing's own doing, and is drawn twice over: once on roster's elements,
// once on its own.
func (s *SVG) Variant(crop *pdpb.ImageCrop, square bool) ([]byte, float64, float64, *pdpb.ImageCrop, error) {
	if err := CheckCrop(crop); err != nil {
		return nil, 0, 0, nil, err
	}
	bw, bh := s.box[2], s.box[3]
	c := cropped(crop)
	if square {
		c = squareOfBox(crop, bw, bh)
	}
	if c == nil {
		return s.Bytes(), bw, bh, nil, nil
	}

	r := regionOfBox(c, bw, bh)
	var b bytes.Buffer
	b.WriteString(`<svg xmlns="` + svgNS + `"`)
	if s.xlink {
		b.WriteString(` xmlns:xlink="` + xlinkNS + `"`)
	}
	b.WriteString(` viewBox="0 0 ` + svgNum(r.w) + ` ` + svgNum(r.h) + `" width="` + svgNum(r.w) + `" height="` + svgNum(r.h) + `">`)
	tx, ty, deg, ux, uy := svgNum(r.w/2), svgNum(r.h/2), svgNum(c.GetRotation()), svgNum(-r.cx), svgNum(-r.cy)
	b.WriteString(`<g transform="translate(` + tx + ` ` + ty + `) rotate(` + deg + `) translate(` + ux + ` ` + uy + `)"`)
	b.WriteString(` style="transform:translate(` + tx + `px,` + ty + `px) rotate(` + deg + `deg) translate(` + ux + `px,` + uy + `px);transform-origin:0 0;transform-box:view-box">`)
	b.WriteString(`<svg width="` + svgNum(bw) + `" height="` + svgNum(bh) + `" viewBox="0 0 ` + svgNum(bw) + ` ` + svgNum(bh) + `" overflow="hidden" style="overflow:hidden">`)
	b.Write(s.written)
	b.WriteString(`</svg></g></svg>`)

	return b.Bytes(), r.w, r.h, c, nil
}

// regionOfBox is [regionOf] on sides that are not whole numbers: the
// rectangle `c` keeps of a box `w` by `h`.
func regionOfBox(c *pdpb.ImageCrop, w, h float64) region {
	l, t, r, b := c.GetLeft(), c.GetTop(), c.GetRight(), c.GetBottom()

	return region{
		cx:    (l + 1 - r) * w / 2,
		cy:    (t + 1 - b) * h / 2,
		w:     (1 - l - r) * w,
		h:     (1 - t - b) * h,
		theta: c.GetRotation() * math.Pi / 180,
	}
}

// squareOfBox is [squareOf] on sides that are not whole numbers: the crop
// of the largest centred square of what `c` keeps of a box `w` by `h`, with
// its turn; nil where that is the whole of a square box, unturned.
func squareOfBox(c *pdpb.ImageCrop, w, h float64) *pdpb.ImageCrop {
	c = cropped(c)
	r := regionOfBox(c, w, h)
	l, t, ri, b := c.GetLeft(), c.GetTop(), c.GetRight(), c.GetBottom()
	switch {
	case r.w > r.h:
		grow := (r.w - r.h) / 2 / w
		l, ri = l+grow, ri+grow
	case r.h > r.w:
		grow := (r.h - r.w) / 2 / h
		t, b = t+grow, b+grow
	}

	return cropped(pdpb.ImageCrop_builder{Left: l, Top: t, Right: ri, Bottom: b, Rotation: c.GetRotation()}.Build())
}

// svgNum is a number as it is written: shortest, without an exponent.
func svgNum(v float64) string {
	if v == 0 {
		// Not "-0".
		v = 0
	}

	return strconv.FormatFloat(v, 'f', -1, 64)
}

// svgReader is one reading of a file: what is kept so far, and what was
// found wrong.
type svgReader struct {
	findings []SVGFinding
	more     int

	// open are the elements being kept that are not yet closed, the root
	// first.
	open []*svgNode

	// skip is how deep inside an element that is not kept the reading is.
	skip int

	root   *svgNode
	rooted bool
	broken bool
	box    [4]float64
	xlink  bool
}

// svgSaidMost is the most bytes one finding says.
const svgSaidMost = 200

func (r *svgReader) find(line int, what string) {
	if len(r.findings) < svgSaid {
		// A finding names what it found in the file's own words -- an
		// element's name, a decoder's complaint -- and a name is as long as
		// whoever wrote the file made it. A refusal says where to look, and
		// does not carry the file back.
		r.findings = append(r.findings, SVGFinding{Line: line, What: svgFirst(what, svgSaidMost)})
	} else {
		r.more++
	}
}

func (r *svgReader) err() error {
	if len(r.findings) == 0 {
		return nil
	}

	return &SVGError{Findings: r.findings, More: r.more}
}

func (r *svgReader) read(b []byte) {
	if !utf8.Valid(b) {
		r.find(0, "it is not UTF-8")
		return
	}

	d := xml.NewDecoder(bytes.NewReader(b))
	d.Strict = true
	for first := true; ; first = false {
		line, _ := d.InputPos()
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			r.broke(err, line)
			break
		}

		switch t := tok.(type) {
		case xml.StartElement:
			r.twice(t, line)
			if r.skip > 0 {
				r.skip++
				continue
			}
			r.start(t, line)
		case xml.EndElement:
			if r.skip > 0 {
				r.skip--
				continue
			}
			r.end()
		case xml.CharData:
			if r.skip == 0 {
				r.chars(t)
			}
		case xml.ProcInst:
			// The declaration is read by the decoder, which refuses
			// one that names another encoding.
			if r.skip == 0 && (!first || t.Target != "xml") {
				r.find(line, "a processing instruction <?"+t.Target+"?>")
			}
		case xml.Directive:
			if r.skip == 0 {
				r.directive(t, line)
			}
		case xml.Comment:
		}
	}
	if r.broken {
		return
	}
	if !r.rooted {
		r.find(0, svgNotRoot)
		return
	}
	if r.root != nil {
		r.count()
	}
}

// broke is the decoder's error, where it stopped reading.
func (r *svgReader) broke(err error, line int) {
	r.broken = true
	var syn *xml.SyntaxError
	switch {
	case errors.As(err, &syn):
		r.find(syn.Line, "it is not well-formed XML: "+syn.Msg)
	case strings.Contains(err.Error(), "CharsetReader"):
		// Its declaration names an encoding other than UTF-8.
		r.find(0, "it is not UTF-8")
	default:
		r.find(line, "it is not well-formed XML: "+strings.TrimPrefix(err.Error(), "xml: "))
	}
}

// twice is an attribute named twice on one element, which XML says is not
// well-formed and `encoding/xml` does not refuse: by namespace and name, so
// two prefixes of one namespace are one.
func (r *svgReader) twice(t xml.StartElement, line int) {
	seen := make(map[xml.Name]bool, len(t.Attr))
	for _, a := range t.Attr {
		if seen[a.Name] {
			name := a.Name.Local
			if a.Name.Space != "" {
				name = a.Name.Space + " " + name
			}
			r.find(line, "it is not well-formed XML: the attribute "+name+" is on <"+t.Name.Local+"> twice")
			return
		}
		seen[a.Name] = true
	}
}

const svgNotRoot = `its root is not SVG's <svg>: a picture begins <svg xmlns="` + svgNS + `">`

func (r *svgReader) start(t xml.StartElement, line int) {
	if len(r.open) == 0 {
		if r.rooted {
			r.find(line, "it is not well-formed XML: an element after the root")
			r.skip = 1
			return
		}
		r.rooted = true
		if t.Name.Space != svgNS || t.Name.Local != "svg" {
			r.find(line, svgNotRoot)
			r.skip = 1
			return
		}
	}
	if len(r.open) >= svgDeepest {
		r.find(line, fmt.Sprintf("elements nested more than %d deep", svgDeepest))
		r.skip = 1
		return
	}

	name, kept := "", false
	switch t.Name.Space {
	case svgNS:
		name, kept = svgElements[t.Name.Local]
		if !kept && svgSilent[t.Name.Local] == "" {
			r.find(line, elementRefused(svgNS, t.Name.Local))
		}
	case xhtmlNS:
		r.find(line, elementRefused(xhtmlNS, t.Name.Local))
	}
	if !kept {
		r.skip = 1
		return
	}

	n := &svgNode{name: name, line: line}
	for _, a := range t.Attr {
		if kept, ok := r.attr(n, a, line); ok {
			n.attrs = append(n.attrs, kept)
		}
	}

	if len(r.open) == 0 {
		r.root = n
		r.rootBox(n)
	} else {
		p := r.open[len(r.open)-1]
		p.kids = append(p.kids, n)
	}
	r.open = append(r.open, n)
}

// attr is what is kept of an attribute of a kept element, if anything, and
// its findings.
func (r *svgReader) attr(n *svgNode, a xml.Attr, line int) (svgAttr, bool) {
	space, local := a.Name.Space, a.Name.Local
	var name string
	switch {
	case space == "xmlns", space == "" && local == "xmlns":
		// Read by the decoder; what is written declares its own.
		return svgAttr{}, false
	case space == xlinkNS:
		if local != "href" {
			return svgAttr{}, false
		}
		name = "xlink:href"
	case space == xmlNS:
		switch local {
		case "space":
			name = "xml:space"
		case "lang":
			name = "xml:lang"
		case "base":
			r.find(line, "an xml:base attribute, which moves what a reference means")
			return svgAttr{}, false
		default:
			return svgAttr{}, false
		}
	case space != "":
		// Another namespace, or a prefix nothing declares.
		return svgAttr{}, false
	case len(local) >= 2 && strings.EqualFold(local[:2], "on"):
		r.find(line, "an "+local+" attribute, which runs")
		return svgAttr{}, false
	case silentAttribute(local):
		return svgAttr{}, false
	default:
		var ok bool
		if name, ok = svgAttributes[local]; !ok {
			r.find(line, "an attribute "+local+" on <"+n.name+">, which is not one a picture is made of")
			return svgAttr{}, false
		}
	}

	v := a.Value
	if name == "href" || name == "xlink:href" {
		if !svgFragment(v) {
			r.find(line, `a reference that is not to something in the file (`+name+`="`+svgFirst(v, 40)+`")`)
		} else if name == "xlink:href" {
			r.xlink = true
		}
	}
	if !svgURLsToFragments(v) {
		r.find(line, "a url() that is not to something in the file, in "+name)
	}
	if svgImageSet(v) {
		r.find(line, "an image-set(), which fetches, in "+name)
	}
	if name == "style" {
		for _, f := range svgCSS(v) {
			r.find(line, f)
		}
	} else if strings.Contains(v, `\`) {
		// A browser reads a presentation attribute as CSS, where `u\72l(`
		// is `url(`.
		r.find(line, "an escape in "+name)
	}

	return svgAttr{name: name, value: v}, true
}

func (r *svgReader) end() {
	n := r.open[len(r.open)-1]
	r.open = r.open[:len(r.open)-1]
	if n.name != "style" {
		return
	}

	// Its text, and any text of what is inside it, which nothing of a
	// style element should be: whichever a browser reads as its sheet is
	// read here.
	var css strings.Builder
	var text func(*svgNode)
	text = func(n *svgNode) {
		css.Write(n.text)
		for _, k := range n.kids {
			text(k)
		}
	}
	text(n)
	if !svgURLsToFragments(css.String()) {
		r.find(n.line, "a url() that is not to something in the file, in <style>")
	}
	if svgImageSet(css.String()) {
		r.find(n.line, "an image-set(), which fetches, in <style>")
	}
	for _, f := range svgCSS(css.String()) {
		r.find(n.line, f)
	}
}

// chars keeps character data inside the elements that hold text, and
// leaves it out anywhere else.
func (r *svgReader) chars(t xml.CharData) {
	if len(r.open) == 0 {
		return
	}
	p := r.open[len(r.open)-1]
	if svgText[p.name] == "" {
		return
	}
	// Appended, not added up as strings: a text broken by a comment
	// between every two letters is read in a time its length says.
	if k := len(p.kids); k > 0 && p.kids[k-1].name == "" {
		p.kids[k-1].text = append(p.kids[k-1].text, t...)
		return
	}
	p.kids = append(p.kids, &svgNode{text: bytes.Clone(t)})
}

// directive is a `<!…>`: a DOCTYPE with no internal subset says nothing, and
// one with a subset declares entities.
func (r *svgReader) directive(t xml.Directive, line int) {
	s := string(t)
	word := ""
	if f := strings.Fields(s); len(f) > 0 {
		word = f[0]
	}
	switch {
	case word == "DOCTYPE" && !strings.Contains(s, "["):
	case word == "DOCTYPE":
		r.find(line, "a DOCTYPE that declares entities")
	default:
		r.find(line, "a declaration <!"+svgFirst(word, 40)+">")
	}
}

// rootBox reads the box the root says it draws, and leaves out of what is
// written its `x` and `y`, which mean nothing on a root and would move it
// once it is inside another, and the three [SVG.write] says the box with.
func (r *svgReader) rootBox(n *svgNode) {
	vb, _ := n.attr("viewBox")
	w, _ := n.attr("width")
	h, _ := n.attr("height")
	if box, ok := svgViewBox(vb); ok {
		r.box = box
	} else if bw, ok := svgSide(w); ok {
		if bh, ok := svgSide(h); ok {
			r.box = [4]float64{0, 0, bw, bh}
		}
	}
	if r.box[2] == 0 {
		r.find(n.line, "it does not say how large it is: a viewBox, or a width and a height as plain numbers")
	}

	rest := n.attrs[:0]
	for _, a := range n.attrs {
		switch a.name {
		case "viewBox", "width", "height", "x", "y":
		default:
			rest = append(rest, a)
		}
	}
	n.attrs = rest
}

// count holds what is drawn to [MaxSVGShapes] once each `use` is followed.
func (r *svgReader) count() {
	c := svgCounter{r: r, ids: map[string]*svgNode{}, done: map[*svgNode]uint64{}, open: map[*svgNode]bool{}}
	c.index(r.root)
	n := c.of(r.root)
	switch {
	case n >= svgCountCap:
		r.find(0, fmt.Sprintf("it draws more than %d shapes once its use elements are followed, and the most is %d", uint64(svgCountCap), MaxSVGShapes))
	case n > MaxSVGShapes:
		r.find(0, fmt.Sprintf("it draws %d shapes once its use elements are followed, and the most is %d", n, MaxSVGShapes))
	}
}

type svgCounter struct {
	r    *svgReader
	ids  map[string]*svgNode
	done map[*svgNode]uint64
	open map[*svgNode]bool
}

// index is each kept element by its id, the first in the file where two
// have one: the one a browser finds.
func (c *svgCounter) index(n *svgNode) {
	if id, ok := n.attr("id"); ok {
		if _, taken := c.ids[id]; !taken {
			c.ids[id] = n
		}
	}
	for _, k := range n.kids {
		if k.name != "" {
			c.index(k)
		}
	}
}

// of is what `n` draws: one, and the sum of its children, or for a `use`
// what the element it names draws. Each element is counted once, so a use
// of a use of a use is no slower to count than to read.
func (c *svgCounter) of(n *svgNode) uint64 {
	if v, ok := c.done[n]; ok {
		return v
	}
	c.open[n] = true
	total := uint64(1)
	if n.name == "use" {
		// `href` before `xlink:href`, as SVG 2 says and browsers do.
		ref, ok := n.attr("href")
		if !ok {
			ref, ok = n.attr("xlink:href")
		}
		if ok && svgFragment(ref) {
			switch t := c.ids[ref[1:]]; {
			case t == nil:
				c.r.find(n.line, "a use of "+ref+", which names nothing in the file")
			case c.open[t]:
				c.r.find(n.line, "a use that draws itself")
			default:
				total = svgAdd(total, c.of(t))
			}
		}
	} else {
		for _, k := range n.kids {
			if k.name != "" {
				total = svgAdd(total, c.of(k))
			}
		}
	}
	delete(c.open, n)
	c.done[n] = total

	return total
}

func svgAdd(a, b uint64) uint64 { return min(a+b, svgCountCap) }

// write is the document as roster writes it.
func (s *SVG) write() []byte {
	var b bytes.Buffer
	b.WriteString(`<svg xmlns="` + svgNS + `"`)
	if s.xlink {
		b.WriteString(` xmlns:xlink="` + xlinkNS + `"`)
	}
	b.WriteString(` viewBox="` + svgNum(s.box[0]) + ` ` + svgNum(s.box[1]) + ` ` + svgNum(s.box[2]) + ` ` + svgNum(s.box[3]) + `"`)
	b.WriteString(` width="` + svgNum(s.box[2]) + `" height="` + svgNum(s.box[3]) + `"`)
	svgWriteRest(&b, s.root)

	return b.Bytes()
}

func svgWrite(b *bytes.Buffer, n *svgNode) {
	if n.name == "" {
		svgEscape(b, string(n.text), false)
		return
	}
	b.WriteString("<" + n.name)
	svgWriteRest(b, n)
}

// svgWriteRest is an element after its name: its attributes, and what is in
// it.
func svgWriteRest(b *bytes.Buffer, n *svgNode) {
	for _, a := range n.attrs {
		b.WriteString(" " + a.name + `="`)
		svgEscape(b, a.value, true)
		b.WriteByte('"')
	}
	if len(n.kids) == 0 {
		b.WriteString("/>")
		return
	}
	b.WriteByte('>')
	for _, k := range n.kids {
		svgWrite(b, k)
	}
	b.WriteString("</" + n.name + ">")
}

// svgEscape writes `s` escaped: in a value `&`, `<`, `>`, `"`, and tab,
// newline and carriage return as character references, since a parser
// reads each of those three as a space where it is written as itself; in
// text `&`, `<`, `>`, and a carriage return, which a parser reads as a
// newline where it is written as itself.
func svgEscape(b *bytes.Buffer, s string, value bool) {
	last := 0
	for i := 0; i < len(s); i++ {
		var esc string
		switch c := s[i]; {
		case c == '&':
			esc = "&amp;"
		case c == '<':
			esc = "&lt;"
		case c == '>':
			esc = "&gt;"
		case c == '\r':
			esc = "&#13;"
		case value && c == '"':
			esc = "&quot;"
		case value && c == '\t':
			esc = "&#9;"
		case value && c == '\n':
			esc = "&#10;"
		default:
			continue
		}
		b.WriteString(s[last:i])
		b.WriteString(esc)
		last = i + 1
	}
	b.WriteString(s[last:])
}

// svgFragment is whether a reference is `#` and a name, and nothing else:
// to something in the same file. A name is what XML says one is made of,
// so no space, `%`, `#` or bracket.
func svgFragment(v string) bool {
	if len(v) < 2 || v[0] != '#' {
		return false
	}
	for _, c := range v[1:] {
		if !svgNameChar(c) {
			return false
		}
	}

	return true
}

// svgNameChar is XML's NameChar.
func svgNameChar(c rune) bool {
	switch {
	case c == ':', c == '_', c == '-', c == '.', c == 0xB7,
		'A' <= c && c <= 'Z', 'a' <= c && c <= 'z', '0' <= c && c <= '9',
		0xC0 <= c && c <= 0xD6, 0xD8 <= c && c <= 0xF6, 0xF8 <= c && c <= 0x37D,
		0x37F <= c && c <= 0x1FFF, 0x200C <= c && c <= 0x200D, 0x203F <= c && c <= 0x2040,
		0x2070 <= c && c <= 0x218F, 0x2C00 <= c && c <= 0x2FEF, 0x3001 <= c && c <= 0xD7FF,
		0xF900 <= c && c <= 0xFDCF, 0xFDF0 <= c && c <= 0xFFFD, 0x10000 <= c && c <= 0xEFFFF:
		return true
	}

	return false
}

// svgURLsToFragments is whether every `url(` in a value, in any case as CSS
// reads it, is to something in the file: followed, after optional space and
// an optional quote, by `#`. A font or a picture carried in a `data:`
// address is not.
func svgURLsToFragments(v string) bool {
	low := svgLower(v)
	for i := 0; ; {
		j := strings.Index(low[i:], "url(")
		if j < 0 {
			return true
		}
		k := i + j + len("url(")
		for k < len(v) && svgCSSSpace(v[k]) {
			k++
		}
		if k < len(v) && (v[k] == '"' || v[k] == '\'') {
			k++
		}
		if k >= len(v) || v[k] != '#' {
			return false
		}
		i = k
	}
}

// svgImageSet is whether a value holds `image-set(`, in any case, which
// names what it fetches without a `url(`.
func svgImageSet(v string) bool { return strings.Contains(svgLower(v), "image-set(") }

// svgCSS is what is wrong with CSS, in a `style` attribute or element: an
// escape, which would let any word of it be written so that nothing here
// reads it; an import; and what runs. A `url()` is [svgURLsToFragments]'s.
func svgCSS(css string) []string {
	var found []string
	if strings.Contains(css, `\`) {
		found = append(found, "an escape in its CSS")
	}
	low := svgLower(css)
	if strings.Contains(low, "@import") {
		found = append(found, "CSS that imports")
	}
	if strings.Contains(low, "expression(") || strings.Contains(low, "javascript:") {
		found = append(found, "CSS that runs")
	}

	return found
}

// svgLower is `s` with its ASCII letters lower, as CSS compares its words;
// every other byte, and so its length, as it was.
func svgLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}

	return string(b)
}

func svgCSSSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }

func svgSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// svgFirst is at most the first `n` bytes of `s`, not cutting a character.
func svgFirst(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}

	return s[:n]
}

// svgViewBox is a `viewBox` of four numbers, space or a comma between, the
// last two above zero, all finite.
func svgViewBox(v string) ([4]float64, bool) {
	var box [4]float64
	s := strings.Trim(v, " \t\n\r")
	for i := range box {
		if i > 0 {
			j := 0
			for j < len(s) && svgSpace(s[j]) {
				j++
			}
			if j < len(s) && s[j] == ',' {
				j++
				for j < len(s) && svgSpace(s[j]) {
					j++
				}
			} else if j == 0 {
				return box, false
			}
			s = s[j:]
		}
		f, n, ok := svgNumber(s)
		if !ok {
			return box, false
		}
		box[i], s = f, s[n:]
	}

	return box, s == "" && box[2] > 0 && box[3] > 0
}

// svgSide is a `width` or a `height` that says a size: a number above zero,
// with no unit or `px`.
func svgSide(v string) (float64, bool) {
	s := strings.Trim(v, " \t\n\r")
	f, n, ok := svgNumber(s)
	if !ok || (s[n:] != "" && s[n:] != "px") {
		return 0, false
	}

	return f, f > 0
}

// svgNumber is the number at the start of `s`, as SVG writes one -- a sign,
// digits with a fraction or a fraction alone, and an exponent, each but the
// digits optional -- and how many bytes it is; not where it is infinite.
func svgNumber(s string) (float64, int, bool) {
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	digits := func() int {
		j := i
		for i < len(s) && '0' <= s[i] && s[i] <= '9' {
			i++
		}
		return i - j
	}
	whole := digits()
	frac := 0
	if i < len(s) && s[i] == '.' {
		i++
		if frac = digits(); frac == 0 {
			return 0, 0, false
		}
	}
	if whole == 0 && frac == 0 {
		return 0, 0, false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		if digits() == 0 {
			// Not an exponent: `e` begins what follows, as in `1em`.
			i = j
		}
	}
	f, err := strconv.ParseFloat(s[:i], 64)
	if err != nil || math.IsInf(f, 0) {
		return 0, 0, false
	}

	return f, i, true
}

// # As a picture
//
// An SVG is the fifth kind of image a picture is made of, told from the four
// rasters by [IsSVG], and none of a raster's rendering is asked of it: it is
// held to [MaxSVGBytes] and not to [MaxBytes] or [MaxSide], nothing is
// decoded to pixels, so it takes no turn ([AtOnce]) -- reading 256 KiB is
// milliseconds -- and its crop is held to [CheckCrop] alone, since a vector
// has no pixel for a crop to keep less than one of. Otherwise what is refused
// is in a raster's order: too many bytes, what it is ([SVGError]), the crop.
//
// Its original is [SVG.Bytes], and its one variant is [SVG.Variant] of the
// crop: a portrait's the square, answered as both sizes as a small raster's
// is, and a banner's as it is, fitted to no box -- [BannerWide] by
// [BannerHigh] is a size in pixels, which means nothing to what a browser
// draws at whatever size it is given. Its sides, where a size is said in
// whole numbers, are each rounded to the nearest and at least 1.
//
// A new crop of one kept reads the original again by [ReadSVG], which reads
// what roster wrote back as the same bytes.

// SVGType is what an SVG, its original and its variant, is.
const SVGType = "image/svg+xml"

// svgRead is `b` read, and the original it keeps where `handed`.
func svgRead(b []byte, handed bool) (*SVG, Original, error) {
	s, err := ReadSVG(b)
	if err != nil {
		return nil, Original{}, err
	}
	var o Original
	if handed {
		_, _, w, h := s.Box()
		o = Original{Image: s.Bytes(), MediaType: SVGType, Width: pixels(w), Height: pixels(h)}
	}

	return s, o, nil
}

// svgPortrait is [RenderCrop] and [RenderKept] of an SVG.
func svgPortrait(b []byte, crop *pdpb.ImageCrop, handed bool) (Portrait, error) {
	s, o, err := svgRead(b, handed)
	if err != nil {
		return Portrait{}, err
	}
	v, w, _, c, err := s.Variant(crop, true)
	if err != nil {
		return Portrait{}, err
	}
	r := Rendition{Side: pixels(w), Image: v}

	return Portrait{Small: r, Large: r, Original: o, Crop: c, MediaType: SVGType}, nil
}

// svgBanner is [RenderBannerCrop] and [RenderBannerKept] of an SVG.
func svgBanner(b []byte, crop *pdpb.ImageCrop, handed bool) (Banner, error) {
	s, o, err := svgRead(b, handed)
	if err != nil {
		return Banner{}, err
	}
	v, w, h, c, err := s.Variant(crop, false)
	if err != nil {
		return Banner{}, err
	}

	return Banner{Image: v, MediaType: SVGType, Width: pixels(w), Height: pixels(h), Original: o, Crop: c}, nil
}
