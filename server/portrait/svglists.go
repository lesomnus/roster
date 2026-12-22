package portrait

import "strings"

// # What an SVG may hold
//
// The lists [ReadSVG] holds a drawing to (`svg.go` says why a list): every
// element and attribute name in what roster keeps of an SVG is one of these
// strings, written by this package, and never a name read from the file.

// The namespaces an SVG is read in.
const (
	svgNS   = "http://www.w3.org/2000/svg"
	xlinkNS = "http://www.w3.org/1999/xlink"
	xhtmlNS = "http://www.w3.org/1999/xhtml"
	xmlNS   = "http://www.w3.org/XML/1998/namespace"
)

// svgElements are SVG's elements a picture is made of: shapes, text, paint,
// what clips and masks them, and the filters. Nothing on it runs, links,
// moves, or holds a page or another picture.
var svgElements = svgSet(
	"svg", "g", "defs", "symbol", "use",
	"path", "rect", "circle", "ellipse", "line", "polyline", "polygon",
	"text", "tspan", "textPath",
	"linearGradient", "radialGradient", "stop", "pattern",
	"clipPath", "mask", "marker",
	"filter", "feBlend", "feColorMatrix", "feComponentTransfer", "feFuncR", "feFuncG", "feFuncB",
	"feFuncA", "feComposite", "feConvolveMatrix", "feDiffuseLighting", "feDisplacementMap",
	"feDistantLight", "feDropShadow", "feFlood", "feGaussianBlur", "feMerge", "feMergeNode",
	"feMorphology", "feOffset", "fePointLight", "feSpecularLighting", "feSpotLight", "feTile",
	"feTurbulence",
	"style",
)

// svgSilent are SVG's elements that say nothing of the drawing, and are left
// out with everything in them.
var svgSilent = svgSet("metadata", "title", "desc")

// svgText are the elements whose character data is kept, as it is.
var svgText = svgSet("text", "tspan", "textPath", "style")

// svgAttributes are the attributes, of no namespace, a picture is made of.
// One list for every element: which attribute means something on which
// element is the browser's to say, and an attribute that means nothing where
// it is does nothing.
var svgAttributes = svgSet(
	"id", "class", "style", "lang", "version", "baseProfile",
	"x", "y", "width", "height", "viewBox", "preserveAspectRatio", "transform", "transform-origin",
	"transform-box",
	"opacity", "display", "visibility", "overflow", "clip", "clip-path", "clip-rule", "mask", "filter",
	"color", "color-interpolation", "color-interpolation-filters", "color-rendering",
	"enable-background", "isolation", "mix-blend-mode", "paint-order", "pointer-events",
	"shape-rendering", "image-rendering", "text-rendering", "vector-effect",
	"fill", "fill-opacity", "fill-rule", "stroke", "stroke-dasharray", "stroke-dashoffset",
	"stroke-linecap", "stroke-linejoin", "stroke-miterlimit", "stroke-opacity",
	"stroke-width", "marker", "marker-start", "marker-mid", "marker-end",
	"stop-color", "stop-opacity", "flood-color", "flood-opacity", "lighting-color",
	"d", "points", "cx", "cy", "r", "rx", "ry", "x1", "y1", "x2", "y2", "pathLength",
	"dx", "dy", "rotate", "textLength", "lengthAdjust", "startOffset", "method", "spacing", "side",
	"gradientUnits", "gradientTransform", "spreadMethod", "fx", "fy", "fr", "offset",
	"patternUnits", "patternContentUnits", "patternTransform",
	"clipPathUnits", "maskUnits", "maskContentUnits", "mask-type",
	"markerUnits", "markerWidth", "markerHeight", "refX", "refY", "orient",
	"font", "font-family", "font-size", "font-size-adjust", "font-stretch", "font-style",
	"font-variant", "font-weight", "font-kerning", "font-feature-settings",
	"font-variation-settings", "letter-spacing", "word-spacing", "text-anchor",
	"text-decoration", "dominant-baseline", "alignment-baseline", "baseline-shift",
	"direction", "unicode-bidi", "writing-mode", "glyph-orientation-horizontal",
	"glyph-orientation-vertical", "kerning", "white-space", "line-height",
	"filterUnits", "primitiveUnits", "in", "in2", "result", "stdDeviation", "edgeMode", "mode", "type",
	"values", "tableValues", "slope", "intercept", "amplitude", "exponent", "operator",
	"k1", "k2", "k3", "k4", "order", "kernelMatrix", "divisor", "bias", "targetX", "targetY",
	"kernelUnitLength", "preserveAlpha", "surfaceScale", "diffuseConstant",
	"specularConstant", "specularExponent", "azimuth", "elevation", "z",
	"pointsAtX", "pointsAtY", "pointsAtZ", "limitingConeAngle", "scale",
	"xChannelSelector", "yChannelSelector", "radius", "baseFrequency", "numOctaves", "seed",
	"stitchTiles", "filterRes",
	"href", "media",
)

// svgSilentAttributes are attributes of no namespace that mean nothing to a
// picture drawn by an `img`, and are left out: what a page reads of an
// element (`role`, `tabindex`, and `data-*` and `aria-*`, [silentAttribute])
// and what old exports say of a document a browser no longer asks.
var svgSilentAttributes = svgSet(
	"role", "tabindex",
	"zoomAndPan", "contentScriptType", "contentStyleType", "externalResourcesRequired",
	"requiredFeatures", "requiredExtensions", "systemLanguage",
)

// silentAttribute is whether an attribute of no namespace is left out
// without a word.
func silentAttribute(name string) bool {
	return svgSilentAttributes[name] != "" || strings.HasPrefix(name, "data-") || strings.HasPrefix(name, "aria-")
}

// elementRefused is what a finding says of an element that is not kept and
// not left out: SVG's off the list, or any of XHTML's.
func elementRefused(space, name string) string {
	switch {
	case space == xhtmlNS, name == "foreignObject":
		return "a <" + name + "> element, which holds a page"
	case name == "script":
		return "a <script> element, which runs"
	case name == "image", name == "feImage":
		return "a <" + name + "> element, a picture inside the picture: draw it as shapes, or send that picture itself"
	case name == "a":
		return "an <a> element, a link"
	case name == "animate", name == "set", name == "animateMotion", name == "animateTransform", name == "mpath", name == "discard":
		return "a <" + name + "> element, which moves: a picture is still"
	default:
		return "a <" + name + "> element, which is not one a picture is made of"
	}
}

// svgSet is a list as a map from each name to itself, so what is written is
// the list's own string.
func svgSet(names ...string) map[string]string {
	m := make(map[string]string, len(names))
	for _, n := range names {
		m[n] = n
	}

	return m
}
