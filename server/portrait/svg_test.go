package portrait_test

import (
	"encoding/xml"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/server/portrait"
)

// svgTaken is `src` read, and what it wrote read again to the same bytes.
func svgTaken(t *testing.T, src string) *portrait.SVG {
	t.Helper()
	x := require.New(t)
	s, err := portrait.ReadSVG([]byte(src))
	x.NoError(err)
	again, err := portrait.ReadSVG(s.Bytes())
	x.NoError(err, "what was written is refused: %s", s.Bytes())
	x.Equal(string(s.Bytes()), string(again.Bytes()), "what was written is read again to other bytes")

	return s
}

// svgRefused is what `src` is refused for.
func svgRefused(t *testing.T, src string) *portrait.SVGError {
	t.Helper()
	x := require.New(t)
	_, err := portrait.ReadSVG([]byte(src))
	x.ErrorIs(err, portrait.ErrSVG)
	var e *portrait.SVGError
	x.True(errors.As(err, &e))

	return e
}

// svgDoc is a document of `inner` in a box ten a side.
func svgDoc(inner string) string {
	return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10">` + inner + `</svg>`
}

// svgKept is what roster writes of [svgDoc].
func svgKept(inner string) string {
	return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10" width="10" height="10">` + inner + `</svg>`
}

// TestWhatSaysNothingOfTheDrawingIsLeftOutAndTheRestDrawnAsItWas: an
// editor's elements and attributes, metadata, a title, a description,
// comments, `data-*` and a DOCTYPE with no subset are left out without a
// word, and everything else is written as it was read.
func TestWhatSaysNothingOfTheDrawingIsLeftOutAndTheRestDrawnAsItWas(t *testing.T) {
	const rect = `<rect width="10" height="10" fill="red"/>`
	for _, c := range []struct {
		name string
		src  string
		want string
	}{
		{
			"a comment",
			svgDoc(`<!-- drawn by hand -->` + rect),
			svgKept(rect),
		},
		{
			"metadata with RDF in it",
			svgDoc(`<metadata><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>x</dc:title></rdf:RDF></metadata>` + rect),
			svgKept(rect),
		},
		{
			"a title and a description",
			svgDoc(`<title>A square</title><desc>Red, <tspan>ten</tspan> a side</desc>` + rect),
			svgKept(rect),
		},
		{
			"an editor's element, with what is in it",
			`<svg xmlns="http://www.w3.org/2000/svg" xmlns:sodipodi="http://sodipodi.sourceforge.net/DTD/sodipodi-0.dtd" xmlns:inkscape="http://www.inkscape.org/namespaces/inkscape" viewBox="0 0 10 10">` +
				`<sodipodi:namedview pagecolor="#ffffff" inkscape:zoom="1"><inkscape:grid type="xygrid"/><rect width="1" height="1"/></sodipodi:namedview>` + rect + `</svg>`,
			svgKept(rect),
		},
		{
			"an editor's attribute",
			`<svg xmlns="http://www.w3.org/2000/svg" xmlns:inkscape="http://www.inkscape.org/namespaces/inkscape" viewBox="0 0 10 10"><g inkscape:label="Layer 1" inkscape:groupmode="layer">` + rect + `</g></svg>`,
			svgKept(`<g>` + rect + `</g>`),
		},
		{
			"data-name, aria-label, role and what old exports say",
			svgDoc(`<g data-name="Layer 1" aria-label="square" role="img" tabindex="0" requiredFeatures="x" systemLanguage="en">` + rect + `</g>`),
			svgKept(`<g>` + rect + `</g>`),
		},
		{
			"a DOCTYPE with no subset, and the declaration",
			`<?xml version="1.0" encoding="UTF-8" standalone="no"?>` + "\n" +
				`<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd">` + "\n" +
				svgDoc(rect),
			svgKept(rect),
		},
		{
			"a byte-order mark",
			"\uFEFF" + svgDoc(rect),
			svgKept(rect),
		},
		{
			"an attribute of another namespace, and of a prefix nothing declares",
			`<svg xmlns="http://www.w3.org/2000/svg" xmlns:e="urn:editor" viewBox="0 0 10 10"><rect e:onclick="x" e:href="https://example.com/" width="10" height="10" fill="red"/></svg>`,
			svgKept(rect),
		},
		{
			"XLink's others, and XML's others",
			`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 10 10"><rect xlink:title="t" xml:id="r" width="10" height="10" fill="red"/></svg>`,
			svgKept(rect),
		},
		{
			"the space between elements, and text outside text",
			svgDoc("\n  <g>\n    stray\n    " + rect + "\n  </g>\n"),
			svgKept(`<g>` + rect + `</g>`),
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			require.Equal(t, c.want, string(svgTaken(t, c.src).Bytes()))
		})
	}
}

// TestWhatIsKeptIsWrittenByNameFromTheListsAndEscaped: elements by their
// local name whatever prefix the file gave them, attributes in the order
// read, `xlink:href`, `xml:space` and `xml:lang` by those names and XLink
// declared on the root only where one is kept, text inside `text` as it
// was, a CDATA section as text, an element with nothing in it closing
// itself, and every value and text escaped here.
func TestWhatIsKeptIsWrittenByNameFromTheListsAndEscaped(t *testing.T) {
	for _, c := range []struct {
		name string
		src  string
		want string
	}{
		{
			"a prefix of SVG's namespace",
			`<s:svg xmlns:s="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><s:g><s:rect fill="red" width="1"></s:rect></s:g></s:svg>`,
			svgKept(`<g><rect fill="red" width="1"/></g>`),
		},
		{
			"XLink, by another prefix",
			`<svg xmlns="http://www.w3.org/2000/svg" xmlns:l="http://www.w3.org/1999/xlink" viewBox="0 0 10 10"><defs><rect id="r" width="1" height="1"/></defs><use l:href="#r" x="2"/></svg>`,
			`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 10 10" width="10" height="10"><defs><rect id="r" width="1" height="1"/></defs><use xlink:href="#r" x="2"/></svg>`,
		},
		{
			"XML's space and lang",
			svgDoc(`<text xml:space="preserve" xml:lang="en">  a  </text>`),
			svgKept(`<text xml:space="preserve" xml:lang="en">  a  </text>`),
		},
		{
			"text, with what is in it",
			svgDoc("<text x=\"1\">One <tspan fill=\"red\">two</tspan>\n three <![CDATA[<four> & five]]></text>"),
			svgKept("<text x=\"1\">One <tspan fill=\"red\">two</tspan>\n three &lt;four&gt; &amp; five</text>"),
		},
		{
			"a style element",
			svgDoc("<style>\n.a { fill: red }\n.b > .c { fill: url(#g) }\n</style>"),
			svgKept("<style>\n.a { fill: red }\n.b &gt; .c { fill: url(#g) }\n</style>"),
		},
		{
			"values",
			svgDoc("<text font-family=\"&quot;A &amp; B&quot;, 'C' &lt;D&gt;\" class=\"a\tb\nc\r\nd&#13;e\"/>"),
			svgKept("<text font-family=\"&quot;A &amp; B&quot;, 'C' &lt;D&gt;\" class=\"a&#9;b&#10;c&#10;d&#13;e\"/>"),
		},
		{
			"a carriage return written as a reference in text",
			svgDoc("<text>a&#13;b\r\nc</text>"),
			svgKept("<text>a&#13;b\nc</text>"),
		},
		{
			"the root's own, as they were, and its x and y left out",
			`<svg x="5" y="5" xmlns="http://www.w3.org/2000/svg" fill="red" viewBox="0,0 , 10 10" preserveAspectRatio="xMidYMid slice" width="100%" style="display: block"/>`,
			`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10" width="10" height="10" fill="red" preserveAspectRatio="xMidYMid slice" style="display: block"/>`,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			require.Equal(t, c.want, string(svgTaken(t, c.src).Bytes()))
		})
	}
}

// TestEachThingThatRunsReachesOutOrIsOffTheListIsAFindingWithItsLine: each
// kind of finding, said with the line it is on.
func TestEachThingThatRunsReachesOutOrIsOffTheListIsAFindingWithItsLine(t *testing.T) {
	// on is `inner` on the third line of a document.
	on := func(inner string) string {
		return `<svg xmlns="http://www.w3.org/2000/svg"` + "\n" + `viewBox="0 0 10 10">` + "\n" + inner + "\n</svg>"
	}
	for _, c := range []struct {
		name string
		src  string
		want []portrait.SVGFinding
	}{
		{"a script", on(`<script>alert(1)</script>`), []portrait.SVGFinding{{3, "a <script> element, which runs"}}},
		{"a foreignObject", on(`<foreignObject><div xmlns="http://www.w3.org/1999/xhtml">x</div></foreignObject>`), []portrait.SVGFinding{{3, "a <foreignObject> element, which holds a page"}}},
		{"a script of XHTML", on(`<h:script xmlns:h="http://www.w3.org/1999/xhtml">alert(1)</h:script>`), []portrait.SVGFinding{{3, "a <script> element, which holds a page"}}},
		{"an image", on(`<image href="#x"/>`), []portrait.SVGFinding{{3, "a <image> element, a picture inside the picture: draw it as shapes, or send that picture itself"}}},
		{"a feImage", on(`<filter><feImage href="#x"/></filter>`), []portrait.SVGFinding{{3, "a <feImage> element, a picture inside the picture: draw it as shapes, or send that picture itself"}}},
		{"a link", on(`<a href="#x"><rect/></a>`), []portrait.SVGFinding{{3, "an <a> element, a link"}}},
		{"an animation", on(`<rect><animate attributeName="x" to="5"/></rect>`), []portrait.SVGFinding{{3, "a <animate> element, which moves: a picture is still"}}},
		{"a set", on(`<set attributeName="x" to="5"/>`), []portrait.SVGFinding{{3, "a <set> element, which moves: a picture is still"}}},
		{"an element off the list", on(`<view viewBox="0 0 1 1"/>`), []portrait.SVGFinding{{3, "a <view> element, which is not one a picture is made of"}}},
		{"onclick", on(`<rect onclick="alert(1)"/>`), []portrait.SVGFinding{{3, "an onclick attribute, which runs"}}},
		{"ONLOAD", on(`<g ONLOAD="alert(1)"/>`), []portrait.SVGFinding{{3, "an ONLOAD attribute, which runs"}}},
		{"an attribute off the list", on(`<rect cursor="pointer"/>`), []portrait.SVGFinding{{3, "an attribute cursor on <rect>, which is not one a picture is made of"}}},
		{"xml:base", on(`<g xml:base="https://example.com/"/>`), []portrait.SVGFinding{{3, "an xml:base attribute, which moves what a reference means"}}},
		{"an href to another site", on(`<use href="https://example.com/a.svg#x"/>`), []portrait.SVGFinding{{3, `a reference that is not to something in the file (href="https://example.com/a.svg#x")`}}},
		{
			"an xlink:href that runs",
			on(`<use xmlns:xlink="http://www.w3.org/1999/xlink" xlink:href="javascript:alert(document.domain)//aaaaaaaaaaaaaaaa"/>`),
			[]portrait.SVGFinding{{3, `a reference that is not to something in the file (xlink:href="javascript:alert(document.domain)//aaaaa")`}},
		},
		{"an href that is a fragment and more", on(`<use href="#a b"/>`), []portrait.SVGFinding{{3, `a reference that is not to something in the file (href="#a b")`}}},
		{"a fill of another site", on(`<rect fill="url(https://example.com/p.svg#g)"/>`), []portrait.SVGFinding{{3, "a url() that is not to something in the file, in fill"}}},
		{"a fill of a data address", on(`<rect fill="URL( 'data:image/svg+xml,x')"/>`), []portrait.SVGFinding{{3, "a url() that is not to something in the file, in fill"}}},
		{"a second url() that reaches out", on(`<rect style="fill: url(#a); stroke: url(http://example.com/)"/>`), []portrait.SVGFinding{{3, "a url() that is not to something in the file, in style"}}},
		{"CSS that imports, in an attribute", on(`<rect style="@IMPORT 'x.css'; fill: red"/>`), []portrait.SVGFinding{{3, "CSS that imports"}}},
		{"CSS with an escape, in an attribute", on(`<rect style="fill: u\72l(http://example.com/)"/>`), []portrait.SVGFinding{{3, "an escape in its CSS"}}},
		{"CSS that reaches out, in an attribute", on(`<rect style="fill: url(http://example.com/)"/>`), []portrait.SVGFinding{{3, "a url() that is not to something in the file, in style"}}},
		{"CSS that runs, in an attribute", on(`<rect style="width: Expression(alert(1))"/>`), []portrait.SVGFinding{{3, "CSS that runs"}}},
		{"an escape in a presentation attribute", on(`<rect fill="u\72l(https://example.com/)"/>`), []portrait.SVGFinding{{3, "an escape in fill"}}},
		{"an image-set() in an attribute", on(`<rect style="cursor: Image-Set(&quot;https://example.com/c.png&quot; 1x)"/>`), []portrait.SVGFinding{{3, "an image-set(), which fetches, in style"}}},
		{"an image-set() in an element", on(`<style>.a { mask: -webkit-image-set("https://example.com/m.png" 1x) }</style>`), []portrait.SVGFinding{{3, "an image-set(), which fetches, in <style>"}}},
		{"CSS that imports, in an element", on(`<style>@import url(#x);</style>`), []portrait.SVGFinding{{3, "CSS that imports"}}},
		{"CSS with an escape, in an element", on(`<style>.a { fill: red; content: "\""; }</style>`), []portrait.SVGFinding{{3, "an escape in its CSS"}}},
		{"CSS that reaches out, in an element", on("<style>\n@font-face { src: url(\"https://example.com/f.woff\") }\n</style>"), []portrait.SVGFinding{{3, "a url() that is not to something in the file, in <style>"}}},
		{"CSS that runs, in an element", on(`<style>.a { background: JavaScript:x }</style>`), []portrait.SVGFinding{{3, "CSS that runs"}}},
		{"a processing instruction", on(`<?xml-stylesheet href="x.css"?>`), []portrait.SVGFinding{{3, "a processing instruction <?xml-stylesheet?>"}}},
		{"a declaration that is not first", "\n" + `<?xml version="1.0"?>` + svgDoc(""), []portrait.SVGFinding{{2, "a processing instruction <?xml?>"}}},
		{
			"a DOCTYPE that declares entities, and the entity",
			"<!DOCTYPE svg [\n<!ENTITY a \"b\">\n]>\n" + `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><text>&a;</text></svg>`,
			[]portrait.SVGFinding{{1, "a DOCTYPE that declares entities"}, {4, "it is not well-formed XML: invalid character entity &a;"}},
		},
		{"another declaration", on(`<!ELEMENT x ANY>`), []portrait.SVGFinding{{3, "a declaration <!ELEMENT>"}}},
		{"an entity nothing declares", on(`<text>&nbsp;</text>`), []portrait.SVGFinding{{3, "it is not well-formed XML: invalid character entity &nbsp;"}}},
		{"not well-formed", on(`<g><rect></g>`), []portrait.SVGFinding{{3, "it is not well-formed XML: element <rect> closed by </g>"}}},
		{"an attribute twice", on(`<rect fill="red" fill="url(https://example.com/)"/>`), []portrait.SVGFinding{{3, "it is not well-formed XML: the attribute fill is on <rect> twice"}, {3, "a url() that is not to something in the file, in fill"}}},
		{"an element after the root", svgDoc("") + "\n<svg/>", []portrait.SVGFinding{{2, "it is not well-formed XML: an element after the root"}}},
		{"not UTF-8 by its bytes", svgDoc("<text>caf\xe9</text>"), []portrait.SVGFinding{{0, "it is not UTF-8"}}},
		{"not UTF-8 by what it says", `<?xml version="1.0" encoding="ISO-8859-1"?>` + svgDoc(""), []portrait.SVGFinding{{0, "it is not UTF-8"}}},
		{"no box", `<svg xmlns="http://www.w3.org/2000/svg"><rect/></svg>`, []portrait.SVGFinding{{1, "it does not say how large it is: a viewBox, or a width and a height as plain numbers"}}},
		{"a root of no namespace", `<svg viewBox="0 0 1 1"/>`, []portrait.SVGFinding{{1, `its root is not SVG's <svg>: a picture begins <svg xmlns="http://www.w3.org/2000/svg">`}}},
		{"a root that is a page", `<html xmlns="http://www.w3.org/1999/xhtml"><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"/></html>`, []portrait.SVGFinding{{1, `its root is not SVG's <svg>: a picture begins <svg xmlns="http://www.w3.org/2000/svg">`}}},
		{"nothing", ``, []portrait.SVGFinding{{0, `its root is not SVG's <svg>: a picture begins <svg xmlns="http://www.w3.org/2000/svg">`}}},
		{"too deep", svgDoc(strings.Repeat("<g>", 64) + strings.Repeat("</g>", 64)), []portrait.SVGFinding{{1, "elements nested more than 64 deep"}}},
		{"what is inside an element refused says nothing more", on(`<foreignObject><script>x</script><g onload="x"/></foreignObject><rect onclick="x"/>`), []portrait.SVGFinding{{3, "a <foreignObject> element, which holds a page"}, {3, "an onclick attribute, which runs"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := svgRefused(t, c.src)
			require.Equal(t, c.want, e.Findings)
			require.Zero(t, e.More)
		})
	}

	t.Run("sixty-four deep is taken", func(t *testing.T) {
		svgTaken(t, svgDoc(strings.Repeat("<g>", 63)+strings.Repeat("</g>", 63)))
	})
}

// TestMoreThanEightFindingsAreEightAndACount: everything wrong is collected
// in one reading, the first eight said in the order met, and the rest
// counted.
func TestAFindingSaysNoMoreOfAFileThanToSayWhereToLook(t *testing.T) {
	// A name as long as a file may make it, eight times over.
	long := strings.Repeat("n", 20<<10)
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1">`)
	for range 8 {
		b.WriteString("<" + long + "/>")
	}
	b.WriteString(`</svg>`)

	_, err := portrait.ReadSVG([]byte(b.String()))
	var se *portrait.SVGError
	require.ErrorAs(t, err, &se)
	require.Len(t, se.Findings, 8)
	for _, f := range se.Findings {
		require.LessOrEqual(t, len(f.What), 200)
		require.True(t, strings.HasPrefix(f.What, "a <nnnn"), f.What)
	}
	require.Less(t, len(err.Error()), 2<<10)
}

func TestMoreThanEightFindingsAreEightAndACount(t *testing.T) {
	x := require.New(t)
	var inner strings.Builder
	for i := range 12 {
		fmt.Fprintf(&inner, "\n<rect onclick=\"%d\"/>", i)
	}
	e := svgRefused(t, svgDoc(inner.String()))
	x.Len(e.Findings, 8)
	x.Equal(4, e.More)
	for i, f := range e.Findings {
		x.Equal(portrait.SVGFinding{Line: i + 2, What: "an onclick attribute, which runs"}, f)
	}
	x.Equal("line 2: an onclick attribute, which runs; line 3: an onclick attribute, which runs; "+
		"line 4: an onclick attribute, which runs; line 5: an onclick attribute, which runs; "+
		"line 6: an onclick attribute, which runs; line 7: an onclick attribute, which runs; "+
		"line 8: an onclick attribute, which runs; line 9: an onclick attribute, which runs; and 4 more", e.Error())
}

// TestWhatItsUseElementsDrawIsCounted: an element is one and the sum of its
// children, and a use is one and what it names comes to. Thirty symbols each
// using the one before twice is refused saying how many it draws, at once;
// so is one that is a shape over the most, and a use that reaches itself or
// names nothing.
func TestWhatItsUseElementsDrawIsCounted(t *testing.T) {
	t.Run("thirty symbols each using the one before twice", func(t *testing.T) {
		x := require.New(t)
		var b strings.Builder
		b.WriteString(`<defs><symbol id="s0"><rect width="1" height="1"/></symbol>`)
		n := uint64(2) // s0 and its rect
		for i := 1; i < 30; i++ {
			fmt.Fprintf(&b, `<symbol id="s%d"><use href="#s%d"/><use href="#s%d" x="1"/></symbol>`, i, i-1, i-1)
			n = 1 + 2*(1+n)
		}
		b.WriteString(`</defs><use href="#s29"/>`)
		// The root, its defs, the thirty symbols' own count, and the use.
		total := 1 + (1 + 2 + func() uint64 {
			var sum, m uint64 = 0, 2
			for i := 1; i < 30; i++ {
				m = 1 + 2*(1+m)
				sum += m
			}
			return sum
		}()) + (1 + n)

		began := time.Now()
		e := svgRefused(t, svgDoc(b.String()))
		x.Less(time.Since(began), 2*time.Second)
		x.Equal([]portrait.SVGFinding{{0, fmt.Sprintf("it draws %d shapes once its use elements are followed, and the most is 20000", total)}}, e.Findings)
	})

	t.Run("the most is taken and one more is not", func(t *testing.T) {
		// The root, a defs, a g of 99 rects, and uses of the g, each 1
		// and the g's 100.
		var b strings.Builder
		b.WriteString(`<defs><g id="g">` + strings.Repeat(`<rect/>`, 99) + `</g></defs>`)
		b.WriteString(strings.Repeat(`<use href="#g"/>`, 198))
		e := svgRefused(t, svgDoc(b.String()))
		require.Equal(t, []portrait.SVGFinding{{0, "it draws 20100 shapes once its use elements are followed, and the most is 20000"}}, e.Findings)

		b.Reset()
		b.WriteString(`<defs><g id="g">` + strings.Repeat(`<rect/>`, 99) + `</g></defs>`)
		b.WriteString(strings.Repeat(`<use href="#g"/>`, 197)) // 1 + 1 + 100 + 197*101 = 19999
		b.WriteString(`<rect/>`)
		svgTaken(t, svgDoc(b.String()))
		e = svgRefused(t, svgDoc(b.String()+`<rect/>`))
		require.Equal(t, []portrait.SVGFinding{{0, "it draws 20001 shapes once its use elements are followed, and the most is 20000"}}, e.Findings)
	})

	t.Run("a use of itself", func(t *testing.T) {
		e := svgRefused(t, svgDoc("\n"+`<use id="u" href="#u"/>`))
		require.Equal(t, []portrait.SVGFinding{{2, "a use that draws itself"}}, e.Findings)
	})

	t.Run("a use of what holds it, through another", func(t *testing.T) {
		e := svgRefused(t, svgDoc(`<g id="a"><use href="#b"/></g>`+"\n"+`<g id="b"><use xmlns:xlink="http://www.w3.org/1999/xlink" xlink:href="#a"/></g>`))
		require.Equal(t, []portrait.SVGFinding{{2, "a use that draws itself"}}, e.Findings)
	})

	t.Run("a use of nothing", func(t *testing.T) {
		e := svgRefused(t, svgDoc("\n"+`<metadata><rect id="r"/></metadata><use href="#r"/>`))
		require.Equal(t, []portrait.SVGFinding{{2, "a use of #r, which names nothing in the file"}}, e.Findings)
	})

	t.Run("a use names what is first of an id, by href before xlink:href", func(t *testing.T) {
		// Were the second `r` or `xlink:href` followed, it would draw
		// itself.
		svgTaken(t, svgDoc(`<rect id="r"/><g id="r"><use href="#r" xmlns:xlink="http://www.w3.org/1999/xlink" xlink:href="#r"/></g>`))
	})
}

// TestTheBoxIsTheRootsViewBoxOrItsWidthAndHeight: the box from a `viewBox`,
// from a `width` and a `height` with no unit or `px`, the `viewBox` where
// it has both; and what is written says it as a `viewBox` and the box's two
// sides.
func TestTheBoxIsTheRootsViewBoxOrItsWidthAndHeight(t *testing.T) {
	for _, c := range []struct {
		name  string
		attrs string
		box   [4]float64
		root  string
	}{
		{"a viewBox", `viewBox="0 0 24 24"`, [4]float64{0, 0, 24, 24}, `viewBox="0 0 24 24" width="24" height="24"`},
		{"a viewBox away from the origin, with commas", "viewBox=\"-5.5,10 ,1e2\t.5\"", [4]float64{-5.5, 10, 100, 0.5}, `viewBox="-5.5 10 100 0.5" width="100" height="0.5"`},
		{"a width and a height", `width="98" height="96.5"`, [4]float64{0, 0, 98, 96.5}, `viewBox="0 0 98 96.5" width="98" height="96.5"`},
		{"in px", `width="98px" height=" 96px "`, [4]float64{0, 0, 98, 96}, `viewBox="0 0 98 96" width="98" height="96"`},
		{"both, and the viewBox wins", `width="200" height="100" viewBox="0 0 20 10"`, [4]float64{0, 0, 20, 10}, `viewBox="0 0 20 10" width="20" height="10"`},
		{"a viewBox that is none, and a width and a height", `viewBox="0 0 20" width="2" height="1"`, [4]float64{0, 0, 2, 1}, `viewBox="0 0 2 1" width="2" height="1"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := require.New(t)
			s := svgTaken(t, `<svg xmlns="http://www.w3.org/2000/svg" `+c.attrs+`/>`)
			bx, by, bw, bh := s.Box()
			x.Equal(c.box, [4]float64{bx, by, bw, bh})
			x.Equal(`<svg xmlns="http://www.w3.org/2000/svg" `+c.root+`/>`, string(s.Bytes()))
		})
	}

	for _, attrs := range []string{
		`width="100%" height="100%"`,
		`width="10em" height="10em"`,
		`width="10" height="10pt"`,
		`width="10"`,
		`width="0" height="10"`,
		`width="-1" height="10"`,
		`width="1e999" height="10"`,
		`width="0x10" height="10"`,
		`width="Inf" height="10"`,
		`width="10." height="10"`,
		`viewBox="0 0 0 10"`,
		`viewBox="0 0 10 -1"`,
		`viewBox="0 0 10 10 10"`,
		`viewBox="0 0 10 1e400"`,
		`viewBox="0 0 10 NaN"`,
		`viewBox="0 0 10,,10"`,
	} {
		t.Run("refused with "+attrs, func(t *testing.T) {
			e := svgRefused(t, `<svg xmlns="http://www.w3.org/2000/svg" `+attrs+`/>`)
			require.Equal(t, []portrait.SVGFinding{{1, "it does not say how large it is: a viewBox, or a width and a height as plain numbers"}}, e.Findings)
		})
	}
}

// TestAnSVGOverItsWeightIsRefusedBeforeItIsRead: more than [MaxSVGBytes]
// is too large, whatever it holds, and as much is read.
func TestAnSVGOverItsWeightIsRefusedBeforeItIsRead(t *testing.T) {
	x := require.New(t)
	pad := func(n int) string {
		doc := svgDoc(`<text></text>`)
		return strings.Replace(doc, "<text>", "<text>"+strings.Repeat("a", n-len(doc)), 1)
	}
	_, err := portrait.ReadSVG([]byte(pad(portrait.MaxSVGBytes)))
	x.NoError(err)
	_, err = portrait.ReadSVG([]byte(pad(portrait.MaxSVGBytes + 1)))
	x.ErrorIs(err, portrait.ErrTooLarge)
	x.NotErrorIs(err, portrait.ErrSVG)
}

// TestAFileMadeToBeSlowToReadIsReadInTime: an element of twenty thousand
// attributes, and a text broken by a comment between every two letters, are
// each read in a time their length says.
func TestAFileMadeToBeSlowToReadIsReadInTime(t *testing.T) {
	var attrs strings.Builder
	for i := range 20000 {
		fmt.Fprintf(&attrs, ` x%d=""`, i)
	}
	text := strings.Repeat("a<!---->", 30000)
	for name, src := range map[string]string{
		"attributes": svgDoc(`<rect` + attrs.String() + `/>`),
		"text":       svgDoc(`<text>` + text + `</text>`),
	} {
		t.Run(name, func(t *testing.T) {
			began := time.Now()
			_, _ = portrait.ReadSVG([]byte(src))
			require.Less(t, time.Since(began), 2*time.Second)
		})
	}
}

// TestWhichFilesAreSVGs: none of the four rasters by their first bytes, and
// beginning with `<` after a byte-order mark and whitespace.
func TestWhichFilesAreSVGs(t *testing.T) {
	for _, c := range []struct {
		b    string
		want bool
	}{
		{svgDoc(""), true},
		{"\uFEFF \n\t<?xml version=\"1.0\"?><svg/>", true},
		{"  <!-- a comment --><svg/>", true},
		{"<", true},
		{"\xFF\xD8\xFF\xE0<svg/>", false},
		{"\x89PNG\r\n\x1a\n<svg/>", false},
		{"GIF87a<svg/>", false},
		{"GIF89a<svg/>", false},
		{"RIFF\x00\x00\x00\x00WEBPVP8 ", false},
		{"", false},
		{"svg", false},
		{"\uFEFF\uFEFF<svg/>", false},
		{"\xFE\xFF\x00<\x00s", false},
	} {
		require.Equal(t, c.want, portrait.IsSVG([]byte(c.b)), "%q", c.b)
	}
}

// TestACropOfAnSVGIsItInsideAnOuterSVGThatShowsWhatTheCropKeeps: a crop of
// the whole box, unturned, is the document itself; a quarter is the outer
// box of that quarter; a turn is said as SVG's `rotate`; and a portrait of a
// wide box is its centred square. Each is an SVG roster takes.
func TestACropOfAnSVGIsItInsideAnOuterSVGThatShowsWhatTheCropKeeps(t *testing.T) {
	inner := `<rect width="200" height="100" fill="red"/>`
	s := svgTaken(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="10 20 200 100">`+inner+`</svg>`)
	kept := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="10 20 200 100" width="200" height="100">` + inner + `</svg>`
	require.Equal(t, kept, string(s.Bytes()))

	for _, c := range []struct {
		name   string
		crop   [5]float64
		square bool
		want   string
		w, h   float64
		as     *[5]float64
	}{
		{"none", [5]float64{}, false, kept, 200, 100, nil},
		{"of zeros, and a whole turn", [5]float64{0, 0, 0, 0, 360}, false, kept, 200, 100, nil},
		{
			"a quarter", [5]float64{0.5, 0, 0, 0.5, 0}, false,
			svgCropOf(kept, "100", "50", "0", "-150", "-25", "200", "100"),
			100, 50, &[5]float64{0.5, 0, 0, 0.5, 0},
		},
		{
			"a turn", [5]float64{0, 0, 0, 0, -90}, false,
			svgCropOf(kept, "200", "100", "270", "-100", "-50", "200", "100"),
			200, 100, &[5]float64{0, 0, 0, 0, 270},
		},
		{
			"a portrait of a wide box", [5]float64{}, true,
			svgCropOf(kept, "100", "100", "0", "-100", "-50", "200", "100"),
			100, 100, &[5]float64{0.25, 0, 0.25, 0, 0},
		},
		{
			"a portrait of a tall crop, turned", [5]float64{0.75, 0, 0, 0, 30}, true,
			svgCropOf(kept, "50", "50", "30", "-175", "-50", "200", "100"),
			50, 50, &[5]float64{0.75, 0.25, 0, 0.25, 30},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := require.New(t)
			b, w, h, got, err := s.Variant(crop(c.crop[0], c.crop[1], c.crop[2], c.crop[3], c.crop[4]), c.square)
			x.NoError(err)
			x.Equal(c.want, string(b))
			x.Equal([2]float64{c.w, c.h}, [2]float64{w, h})
			if c.as == nil {
				x.Nil(got)
			} else {
				x.Equal(*c.as, [5]float64{got.GetLeft(), got.GetTop(), got.GetRight(), got.GetBottom(), got.GetRotation()})
			}
			svgTaken(t, string(b))
		})
	}

	t.Run("read back, it is roster's turn, roster's clip, and the kept root", func(t *testing.T) {
		x := require.New(t)
		b, _, _, _, err := s.Variant(crop(0.1, 0.2, 0.3, 0.05, 30), false)
		x.NoError(err)
		type el struct {
			XMLName xml.Name
			Attrs   []xml.Attr `xml:",any,attr"`
			Inner   []byte     `xml:",innerxml"`
		}
		attrs := func(e el) map[string]string {
			m := map[string]string{}
			for _, a := range e.Attrs {
				m[a.Name.Local] = a.Value
			}
			return m
		}
		var outer el
		x.NoError(xml.Unmarshal(b, &outer))
		x.Equal("svg", outer.XMLName.Local)
		var g el
		x.NoError(xml.Unmarshal(outer.Inner, &g))
		x.Equal("g", g.XMLName.Local)
		ga := attrs(g)
		var tx, ty, deg, ux, uy float64
		_, err = fmt.Sscanf(ga["transform"], "translate(%g %g) rotate(%g) translate(%g %g)", &tx, &ty, &deg, &ux, &uy)
		x.NoError(err, ga["transform"])
		x.Equal(fmt.Sprintf("transform:translate(%gpx,%gpx) rotate(%gdeg) translate(%gpx,%gpx);transform-origin:0 0;transform-box:view-box", tx, ty, deg, ux, uy), ga["style"])
		var clip el
		x.NoError(xml.Unmarshal(g.Inner, &clip))
		x.Equal("svg", clip.XMLName.Local)
		x.Equal(map[string]string{"width": "200", "height": "100", "viewBox": "0 0 200 100", "overflow": "hidden", "style": "overflow:hidden"}, attrs(clip))
		x.Equal(kept, string(clip.Inner))
		svgTaken(t, string(b))
	})

	t.Run("a portrait of a square box, whole, is the document", func(t *testing.T) {
		x := require.New(t)
		sq := svgTaken(t, svgDoc(`<rect width="10" height="10"/>`))
		b, w, h, got, err := sq.Variant(nil, true)
		x.NoError(err)
		x.Equal(sq.Bytes(), b)
		x.Equal([2]float64{10, 10}, [2]float64{w, h})
		x.Nil(got)
	})

	t.Run("XLink is declared outside where it is inside", func(t *testing.T) {
		x := require.New(t)
		xl := svgTaken(t, `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 10 10"><rect id="r"/><use xlink:href="#r"/></svg>`)
		b, _, _, _, err := xl.Variant(crop(0.5, 0, 0, 0, 0), false)
		x.NoError(err)
		x.True(strings.HasPrefix(string(b), `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 5 10"`), "%s", b)
	})

	t.Run("a crop that makes no rectangle is refused at its field", func(t *testing.T) {
		_, _, _, _, err := s.Variant(crop(0.5, 0, 0.5, 0, 0), false)
		require.ErrorIs(t, err, portrait.ErrCrop)
		_, _, _, _, err = s.Variant(crop(0, 0, 0, 0, math.NaN()), true)
		require.ErrorIs(t, err, portrait.ErrCrop)
	})
}

// svgCropOf is what [portrait.SVG.Variant] writes of `kept` for a crop
// that keeps `kw` by `kh`, turned `deg`, its middle at minus `ux`, `uy`,
// of a box `bw` by `bh`.
func svgCropOf(kept, kw, kh, deg, ux, uy, bw, bh string) string {
	half := func(v string) string {
		var f float64
		fmt.Sscan(v, &f)
		return fmt.Sprint(f / 2)
	}
	tx, ty := half(kw), half(kh)

	return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ` + kw + ` ` + kh + `" width="` + kw + `" height="` + kh + `">` +
		`<g transform="translate(` + tx + ` ` + ty + `) rotate(` + deg + `) translate(` + ux + ` ` + uy + `)"` +
		` style="transform:translate(` + tx + `px,` + ty + `px) rotate(` + deg + `deg) translate(` + ux + `px,` + uy + `px);transform-origin:0 0;transform-box:view-box">` +
		`<svg width="` + bw + `" height="` + bh + `" viewBox="0 0 ` + bw + ` ` + bh + `" overflow="hidden" style="overflow:hidden">` +
		kept + `</svg></g></svg>`
}

// svgRoot is the repository's root, found by walking up to `go.mod`.
func svgRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	require.NoError(t, err)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		up := filepath.Dir(dir)
		require.NotEqual(t, dir, up, "no go.mod above the test")
		dir = up
	}
}

// svgFiles is every `.svg` the repository tracks, by its path from the root.
func svgFiles(t *testing.T) map[string][]byte {
	t.Helper()
	root := svgRoot(t)
	out, err := exec.Command("git", "-C", root, "ls-files", "*.svg").Output()
	if err != nil {
		t.Skipf("git ls-files: %v", err)
	}
	files := map[string][]byte{}
	for _, name := range strings.Fields(string(out)) {
		b, err := os.ReadFile(filepath.Join(root, name))
		require.NoError(t, err)
		files[name] = b
	}

	return files
}

// TestEverySVGInTheRepositoryIsTaken: the marks and the sandbox's people the
// pages draw are real exports, from a design tool and from icon sets, and
// each is taken, and written to bytes it reads again the same.
func TestEverySVGInTheRepositoryIsTaken(t *testing.T) {
	files := svgFiles(t)
	require.Len(t, files, 14, "an SVG was added or taken out of the repository; say here whether it is taken")
	for name, b := range files {
		t.Run(name, func(t *testing.T) {
			require.True(t, portrait.IsSVG(b))
			svgTaken(t, string(b))
		})
	}
}

// TestAnSVGIsRenderedAsAPictureOfItsOwnKind: an SVG handed over as a
// portrait or a banner is kept as roster wrote it again, its sides the box's
// rounded; a portrait is one variant answered as both sizes, the centred
// square; a banner the variant as it is, fitted to no box in pixels; and a new
// crop of the original kept renders from it.
func TestAnSVGIsRenderedAsAPictureOfItsOwnKind(t *testing.T) {
	src := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 4000.4 100.6"><!-- c --><rect width="4000" height="100"/></svg>`)
	s, err := portrait.ReadSVG(src)
	require.NoError(t, err)

	t.Run("a portrait", func(t *testing.T) {
		x := require.New(t)
		p, err := portrait.RenderCrop(t.Context(), src, nil)
		x.NoError(err)
		x.Equal(portrait.SVGType, p.MediaType)
		x.Equal(portrait.Original{Image: s.Bytes(), MediaType: portrait.SVGType, Width: 4000, Height: 101}, p.Original)
		x.Equal(p.Small, p.Large)
		v, side, _, c, err := s.Variant(nil, true)
		x.NoError(err)
		x.Equal(portrait.Rendition{Side: 101, Image: v}, p.Small)
		x.Equal(int(math.Round(side)), p.Small.Side)
		x.Equal(c, p.Crop)

		k, err := portrait.RenderKept(t.Context(), p.Original.Image, crop(0, 0, 0.5, 0, 90))
		x.NoError(err)
		x.Equal(portrait.SVGType, k.MediaType)
		x.Equal(portrait.Original{}, k.Original)
		x.Equal(90.0, k.Crop.GetRotation())
	})

	t.Run("a banner", func(t *testing.T) {
		x := require.New(t)
		v, err := portrait.RenderBannerCrop(t.Context(), src, nil)
		x.NoError(err)
		x.Equal(portrait.SVGType, v.MediaType)
		x.Equal(s.Bytes(), v.Image, "the whole box unturned is the original itself")
		x.Equal(v.Original.Image, v.Image)
		x.Equal([2]int{4000, 101}, [2]int{v.Width, v.Height}, "fitted to a box in pixels")
		x.Nil(v.Crop)

		k, err := portrait.RenderBannerKept(t.Context(), v.Original.Image, crop(0.75, 0, 0, 0, 0))
		x.NoError(err)
		x.Equal(portrait.SVGType, k.MediaType)
		x.Equal([2]int{1000, 101}, [2]int{k.Width, k.Height})
		x.Equal(0.75, k.Crop.GetLeft())
	})
}

// TestAnSVGIsRefusedInARastersOrderAndHeldToItsOwnBounds: too many bytes
// first, saying an SVG's own number and not a raster's; then what it is,
// every finding; then the crop, held to [portrait.CheckCrop] alone -- a crop
// that keeps less than one unit of the box is a vector's to keep.
func TestAnSVGIsRefusedInARastersOrderAndHeldToItsOwnBounds(t *testing.T) {
	bad := crop(0.5, 0, 0.5, 0, 0)
	big := []byte(svgDoc(`<text>` + strings.Repeat("a", portrait.MaxSVGBytes) + `</text><script/>`))
	for name, f := range map[string]func(b []byte, c *pdpb.ImageCrop) error{
		"a portrait": func(b []byte, c *pdpb.ImageCrop) error { _, err := portrait.RenderCrop(t.Context(), b, c); return err },
		"a banner": func(b []byte, c *pdpb.ImageCrop) error {
			_, err := portrait.RenderBannerCrop(t.Context(), b, c)
			return err
		},
		"a portrait kept": func(b []byte, c *pdpb.ImageCrop) error {
			_, err := portrait.RenderKept(t.Context(), b, c)
			return err
		},
		"a banner kept": func(b []byte, c *pdpb.ImageCrop) error {
			_, err := portrait.RenderBannerKept(t.Context(), b, c)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			err := f(big, bad)
			x.ErrorIs(err, portrait.ErrTooLarge)
			x.Contains(err.Error(), fmt.Sprint(portrait.MaxSVGBytes))
			x.Less(len(big), portrait.MaxBytes)

			err = f([]byte(svgDoc(`<script/>`)), bad)
			x.ErrorIs(err, portrait.ErrSVG)

			err = f([]byte(svgDoc(``)), bad)
			x.ErrorIs(err, portrait.ErrCrop)

			x.NoError(f([]byte(svgDoc(``)), crop(0.99, 0, 0, 0.99, 0)), "a tenth of a unit of the box is refused as less than a pixel")
		})
	}
	require.Contains(t, portrait.ErrNotAnImage.Error(), "SVG")
}
