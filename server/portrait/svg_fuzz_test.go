package portrait

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/pdpb"
)

// The rules a value is held to, written again here as the brief for them
// says, so the fuzzer holds what is written to them and not to the code that
// wrote it.
var (
	svgFuzzFragment = regexp.MustCompile(`^#[^\s#%()'"<>\\/?&;,]+$`)
	svgFuzzURL      = regexp.MustCompile(`(?i)url\(`)
	svgFuzzToHere   = regexp.MustCompile(`^[ \t\n\r\f]*['"]?#`)
	svgFuzzCSS      = regexp.MustCompile(`(?i)\\|@import|expression\(|javascript:`)
)

// svgFuzzValue is whether a value of `name` keeps the rules.
func svgFuzzValue(name, v string) bool {
	if (name == "href" || name == "xlink:href") && !svgFuzzFragment.MatchString(v) {
		return false
	}
	for _, at := range svgFuzzURL.FindAllStringIndex(v, -1) {
		if !svgFuzzToHere.MatchString(v[at[1]:]) {
			return false
		}
	}

	if regexp.MustCompile(`(?i)image-set\(`).MatchString(v) || strings.Contains(v, `\`) {
		return false
	}

	return name != "style" || !svgFuzzCSS.MatchString(v)
}

// svgFuzzPlain reads what was written with a plain decoder, and holds every
// element and attribute to the lists and every value to the rules: nothing
// but elements, attributes and text inside the elements that hold it.
func svgFuzzPlain(t *testing.T, b []byte) {
	t.Helper()
	d := xml.NewDecoder(bytes.NewReader(b))
	var open []string
	roots := 0
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		require.NoError(t, err, "%s", b)
		switch tok := tok.(type) {
		case xml.StartElement:
			if len(open) == 0 {
				roots++
				require.Equal(t, 1, roots, "a second root: %s", b)
				require.Equal(t, "svg", tok.Name.Local)
			}
			require.Equal(t, svgNS, tok.Name.Space, "%s", b)
			require.Contains(t, svgElements, tok.Name.Local)
			for _, a := range tok.Attr {
				var name string
				switch {
				case a.Name.Space == "" && a.Name.Local == "xmlns":
					require.Equal(t, svgNS, a.Value)
					continue
				case a.Name.Space == "xmlns":
					require.Equal(t, "xlink", a.Name.Local)
					require.Equal(t, xlinkNS, a.Value)
					continue
				case a.Name.Space == xlinkNS:
					require.Equal(t, "href", a.Name.Local)
					name = "xlink:href"
				case a.Name.Space == xmlNS:
					require.Contains(t, []string{"space", "lang"}, a.Name.Local)
					name = "xml:" + a.Name.Local
				default:
					require.Empty(t, a.Name.Space, "%s", b)
					require.Contains(t, svgAttributes, a.Name.Local)
					require.False(t, strings.HasPrefix(strings.ToLower(a.Name.Local), "on"))
					name = a.Name.Local
				}
				require.True(t, svgFuzzValue(name, a.Value), "%s=%q in %s", name, a.Value, b)
			}
			open = append(open, tok.Name.Local)
		case xml.EndElement:
			open = open[:len(open)-1]
		case xml.CharData:
			require.NotEmpty(t, open, "text outside the root: %s", b)
			require.Contains(t, svgText, open[len(open)-1], "text in <%s>: %s", open[len(open)-1], b)
		default:
			require.Failf(t, "not an element, an attribute or text", "%#v in %s", tok, b)
		}
	}
	require.Equal(t, 1, roots)

	// And the CSS of each style element.
	d = xml.NewDecoder(bytes.NewReader(b))
	for {
		tok, err := d.Token()
		if err != nil {
			break
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "style" {
			var css struct {
				Text string `xml:",chardata"`
			}
			require.NoError(t, d.DecodeElement(&css, &se))
			require.True(t, svgFuzzValue("style", css.Text), "%q in %s", css.Text, b)
		}
	}
}

// svgFuzzSeeds are the files of the repository and one of each kind of
// thing refused or left out.
func svgFuzzSeeds(f *testing.F) [][]byte {
	seeds := [][]byte{}
	dir, err := os.Getwd()
	require.NoError(f, err)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			break
		}
		dir = filepath.Dir(dir)
	}
	if out, err := exec.Command("git", "-C", dir, "ls-files", "*.svg").Output(); err == nil {
		for _, name := range strings.Fields(string(out)) {
			b, err := os.ReadFile(filepath.Join(dir, name))
			require.NoError(f, err)
			seeds = append(seeds, b)
		}
	}

	doc := func(inner string) []byte {
		return []byte(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 10 10">` + inner + `</svg>`)
	}
	for _, inner := range []string{
		`<script>alert(1)</script>`,
		`<foreignObject><div xmlns="http://www.w3.org/1999/xhtml">x</div></foreignObject>`,
		`<image href="x.png"/>`,
		`<a href="#x"><rect/></a>`,
		`<rect><animate attributeName="x"/></rect>`,
		`<rect onclick="x" ONLOAD="y" cursor="p"/>`,
		`<g xml:base="https://example.com/" xml:space="preserve" xml:lang="en"/>`,
		`<use href="https://example.com/#x"/><use xlink:href="javascript:x"/>`,
		`<rect fill="url(https://example.com/)" stroke="url( '#a')" style="fill: url(#b)"/>`,
		`<style>@import "x"; .a { fill: url(#a) } .b{c:"\"}</style>`,
		`<?xml-stylesheet href="x"?><!-- c --><text x="1">a<tspan>b</tspan>&amp;<![CDATA[<c>]]>&#13;</text>`,
		`<metadata><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"/></metadata><title>t</title><desc>d</desc>`,
		`<g xmlns:i="http://www.inkscape.org/namespaces/inkscape" i:label="l" data-name="n"><i:x/></g>`,
		`<defs><symbol id="a"><rect/></symbol><symbol id="b"><use href="#a"/><use href="#a"/></symbol></defs><use href="#b"/><use href="#c"/><use id="d" href="#d"/>`,
		`<text font-family="&quot;A&quot;" class="a	b
c"/>`,
		`<g><rect></g>`,
		`<text>&nbsp;</text>`,
		`<rect fill="a" fill="b"/>`,
	} {
		seeds = append(seeds, doc(inner))
	}
	seeds = append(seeds,
		[]byte("<!DOCTYPE svg [<!ENTITY a \"b\">]><svg/>"),
		[]byte(`<?xml version="1.0" encoding="latin1"?><svg/>`),
		[]byte("\uFEFF<svg xmlns=\"http://www.w3.org/2000/svg\" width=\"10px\" height=\"5\"/>"),
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10%" height="5"/>`),
		[]byte(`<svg viewBox="0 0 1 1"/>`),
		[]byte(`<s:svg xmlns:s="http://www.w3.org/2000/svg" viewBox="1,2,3,4"/><s:svg/>`),
	)

	return seeds
}

// FuzzReadSVG: for anything [ReadSVG] takes, what [SVG.Bytes] wrote is read
// by a plain decoder to elements and attributes all on the lists, with
// values that all keep the rules, and read by [ReadSVG] again to the same
// bytes; and a crop of it is held to the lists and the rules too. Anything it refuses is [ErrSVG] or
// [ErrTooLarge].
func FuzzReadSVG(f *testing.F) {
	for _, s := range svgFuzzSeeds(f) {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		s, err := ReadSVG(b)
		if err != nil {
			if !errors.Is(err, ErrSVG) && !errors.Is(err, ErrTooLarge) {
				t.Fatalf("refused as neither: %v", err)
			}
			var e *SVGError
			if errors.As(err, &e) {
				require.NotEmpty(t, e.Findings)
				require.LessOrEqual(t, len(e.Findings), 8)
			}
			return
		}

		w := s.Bytes()
		svgFuzzPlain(t, w)
		again, err := ReadSVG(w)
		require.NoError(t, err, "%s", w)
		require.Equal(t, string(w), string(again.Bytes()))

		v, _, _, _, err := s.Variant(pdpb.ImageCrop_builder{Left: 0.25, Top: 0.1, Rotation: 33}.Build(), true)
		require.NoError(t, err)
		svgFuzzPlain(t, v)
	})
}
