package portrait_test

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	xwebp "golang.org/x/image/webp"

	"github.com/lesomnus/roster/server/portrait"
)

// What each file built here carries that is not the image, each a string no
// encoder writes of its own, so that what is kept is searched for it.
const (
	xmpMark     = "xmp-of-the-editor-that-saved-it"
	iptcMark    = "iptc-of-the-agency-that-sold-it"
	commentMark = "a-comment-the-camera-wrote"
	privateMark = "a-chunk-of-a-writer-of-its-own"
	trailerMark = "bytes-after-the-end-of-the-image"
	iccMark     = "icc-profile-of-the-display-it-was-made-on"
)

// thumbnail is the small JPEG a camera keeps in its EXIF block.
func thumbnail(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, jpeg.Encode(&b, quarters(16, 8), &jpeg.Options{Quality: 50}))

	return b.Bytes()
}

// cameraTIFF is the EXIF block a camera writes: an IFD0 of the orientation
// `o` and a GPS IFD's offset, a GPS IFD of where it was taken, and an IFD1
// of a thumbnail, `thumb`, after it.
func cameraTIFF(o uint16, thumb []byte) []byte {
	be := binary.BigEndian
	ascii := append([]byte(gpsMark), 0)
	if len(ascii)%2 == 1 {
		ascii = append(ascii, 0)
	}
	const ifd0 = 8
	const gps = ifd0 + 2 + 2*12 + 4
	const text = gps + 2 + 12 + 4
	ifd1 := text + len(ascii)
	data := ifd1 + 2 + 2*12 + 4

	b := []byte{'M', 'M'}
	b = be.AppendUint16(b, 42)
	b = be.AppendUint32(b, ifd0)
	b = be.AppendUint16(b, 2)
	b = be.AppendUint16(b, 0x0112) // Orientation, a SHORT
	b = be.AppendUint16(b, 3)
	b = be.AppendUint32(b, 1)
	b = be.AppendUint16(b, o)
	b = be.AppendUint16(b, 0)
	b = be.AppendUint16(b, 0x8825) // the GPS IFD, a LONG
	b = be.AppendUint16(b, 4)
	b = be.AppendUint32(b, 1)
	b = be.AppendUint32(b, gps)
	b = be.AppendUint32(b, uint32(ifd1))
	b = be.AppendUint16(b, 1)
	b = be.AppendUint16(b, 0x001b) // GPSProcessingMethod, as ASCII
	b = be.AppendUint16(b, 2)
	b = be.AppendUint32(b, uint32(len(gpsMark)+1))
	b = be.AppendUint32(b, text)
	b = be.AppendUint32(b, 0)
	b = append(b, ascii...)
	b = be.AppendUint16(b, 2)
	b = be.AppendUint16(b, 0x0201) // JPEGInterchangeFormat
	b = be.AppendUint16(b, 4)
	b = be.AppendUint32(b, 1)
	b = be.AppendUint32(b, uint32(data))
	b = be.AppendUint16(b, 0x0202) // JPEGInterchangeFormatLength
	b = be.AppendUint16(b, 4)
	b = be.AppendUint32(b, 1)
	b = be.AppendUint32(b, uint32(len(thumb)))
	b = be.AppendUint32(b, 0)

	return append(b, thumb...)
}

// jpegSegment is a JPEG marker segment.
func jpegSegment(marker byte, body ...[]byte) []byte {
	all := bytes.Join(body, nil)
	b := binary.BigEndian.AppendUint16([]byte{0xff, marker}, uint16(2+len(all)))

	return append(b, all...)
}

// cameraJPEG is `m` as a JPEG a camera and an editor have both written to:
// JFIF, an EXIF block of the orientation `o` (its TIFF `tiff`, or a
// camera's), XMP, an ICC profile in two chunks, IPTC, Adobe's colour marker,
// a comment, and bytes after the end of the image.
func cameraJPEG(t *testing.T, m image.Image, tiff []byte) []byte {
	t.Helper()
	var raw bytes.Buffer
	require.NoError(t, jpeg.Encode(&raw, m, &jpeg.Options{Quality: 95}))
	half := len(iccMark) / 2

	b := []byte{0xff, 0xd8}
	b = append(b, jpegSegment(0xe0, []byte("JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00"))...)
	b = append(b, jpegSegment(0xe1, []byte("Exif\x00\x00"), tiff)...)
	b = append(b, jpegSegment(0xe1, []byte("http://ns.adobe.com/xap/1.0/\x00"), []byte(xmpMark))...)
	b = append(b, jpegSegment(0xe2, []byte("ICC_PROFILE\x00\x01\x02"), []byte(iccMark[:half]))...)
	b = append(b, jpegSegment(0xe2, []byte("ICC_PROFILE\x00\x02\x02"), []byte(iccMark[half:]))...)
	b = append(b, jpegSegment(0xed, []byte("Photoshop 3.0\x00"), []byte(iptcMark))...)
	b = append(b, jpegSegment(0xee, []byte("Adobe\x00\x64\x00\x00\x00\x00\x01"))...)
	b = append(b, jpegSegment(0xfe, []byte(commentMark))...)
	b = append(b, raw.Bytes()[2:]...)

	return append(b, trailerMark...)
}

// pngChunk is a PNG chunk, summed.
func pngChunk(kind string, body ...[]byte) []byte {
	all := append([]byte(kind), bytes.Join(body, nil)...)
	b := binary.BigEndian.AppendUint32(nil, uint32(len(all)-4))
	b = append(b, all...)

	return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(all))
}

// cameraPNG is `m` as a PNG an editor has written to: an ICC profile, text
// of two kinds, a time, a chunk of a writer of its own, an EXIF block (its
// TIFF `tiff`), and bytes after `IEND`.
func cameraPNG(t *testing.T, m image.Image, tiff []byte) []byte {
	t.Helper()
	raw := encoded(t, m)
	var icc bytes.Buffer
	z := zlib.NewWriter(&icc)
	_, err := z.Write([]byte(iccMark))
	require.NoError(t, err)
	require.NoError(t, z.Close())

	// After the signature and IHDR, which is 8 + 25 bytes.
	at := 8 + 25
	b := append([]byte{}, raw[:at]...)
	b = append(b, pngChunk("iCCP", []byte("display\x00\x00"), icc.Bytes())...)
	b = append(b, pngChunk("tEXt", []byte("Comment\x00"+commentMark))...)
	b = append(b, pngChunk("iTXt", []byte("XML:com.adobe.xmp\x00\x00\x00\x00\x00"+xmpMark))...)
	b = append(b, pngChunk("tIME", []byte{0x07, 0xea, 12, 22, 10, 30, 0})...)
	b = append(b, pngChunk("prVt", []byte(privateMark))...)
	b = append(b, pngChunk("eXIf", tiff)...)
	b = append(b, raw[at:]...)

	return append(b, trailerMark...)
}

// cameraGIF is two frames as a GIF that loops, with a comment, plain text,
// an application's XMP, and bytes after the trailer.
func cameraGIF(t *testing.T) []byte {
	t.Helper()
	frame := func(i uint8) *image.Paletted {
		m := image.NewPaletted(image.Rect(0, 0, 40, 20), color.Palette{orientRed, orientBlue, orientGreen})
		for p := range m.Pix {
			m.Pix[p] = (i + uint8(p%3)) % 3
		}
		return m
	}
	var raw bytes.Buffer
	require.NoError(t, gif.EncodeAll(&raw, &gif.GIF{Image: []*image.Paletted{frame(0), frame(1)}, Delay: []int{10, 20}, LoopCount: 3}))
	r := raw.Bytes()

	at := 13
	if r[10]&0x80 != 0 {
		at += 3 << ((r[10] & 0x07) + 1)
	}
	sub := func(s string) []byte { return append(append([]byte{byte(len(s))}, s...), 0) }
	b := append([]byte{}, r[:at]...)
	b = append(b, append([]byte{0x21, 0xfe}, sub(commentMark)...)...)
	b = append(b, append(append([]byte{0x21, 0xff, 11}, "XMP DataXMP"...), sub(xmpMark)...)...)
	b = append(b, append(append([]byte{0x21, 0x01, 12}, make([]byte, 12)...), sub(privateMark)...)...)
	b = append(b, r[at:]...)

	return append(b, trailerMark...)
}

// webpChunk is a WebP chunk, padded to an even length.
func webpChunk(kind string, body []byte) []byte {
	b := append([]byte(kind), binary.LittleEndian.AppendUint32(nil, uint32(len(body)))...)
	b = append(b, body...)
	if len(body)%2 == 1 {
		b = append(b, 0)
	}

	return b
}

// webpChunks is the chunks of the WebP `b`, by kind.
func webpChunks(t *testing.T, b []byte) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	end := 8 + int(binary.LittleEndian.Uint32(b[4:]))
	for at := 12; at+8 <= end; {
		n := int(binary.LittleEndian.Uint32(b[at+4:]))
		out[string(b[at:at+4])] = b[at+8 : at+8+n]
		at += 8 + n + n%2
	}

	return out
}

// webpKinds is the kinds of the chunks of the WebP `b`, in order.
func webpKinds(b []byte) []string {
	out := []string{}
	end := min(len(b), 8+int(binary.LittleEndian.Uint32(b[4:])))
	for at := 12; at+8 <= end; {
		n := int(binary.LittleEndian.Uint32(b[at+4:]))
		out = append(out, string(b[at:at+4]))
		at += 8 + n + n%2
	}

	return out
}

// riff is a WebP of the chunks `chunks`, each already a chunk.
func riff(chunks ...[]byte) []byte {
	body := append([]byte("WEBP"), bytes.Join(chunks, nil)...)

	return append(append([]byte("RIFF"), binary.LittleEndian.AppendUint32(nil, uint32(len(body)))...), body...)
}

// vp8x is a `VP8X` chunk of the flags `flags`, of a canvas `w` by `h`.
func vp8x(flags byte, w, h int) []byte {
	b := []byte{flags, 0, 0, 0}
	b = append(b, byte(w-1), byte((w-1)>>8), byte((w-1)>>16))
	b = append(b, byte(h-1), byte((h-1)>>8), byte((h-1)>>16))

	return webpChunk("VP8X", b)
}

// cameraWebP is `m`, which has some transparency, as a WebP an editor has
// written to: an ICC profile, its alpha and its pixels, an EXIF block (its
// TIFF `tiff`), XMP, a chunk of a writer of its own, and bytes after the
// RIFF's length.
func cameraWebP(t *testing.T, m image.Image, tiff []byte) []byte {
	t.Helper()
	c := webpChunks(t, webpOf(t, m))
	require.Contains(t, c, "ALPH", "the image to be sent has no transparency")
	r := m.Bounds()

	b := riff(
		vp8x(0x20|0x10|0x08|0x04, r.Dx(), r.Dy()),
		webpChunk("ICCP", []byte(iccMark)),
		webpChunk("ALPH", c["ALPH"]),
		webpChunk("VP8 ", c["VP8 "]),
		webpChunk("EXIF", tiff),
		webpChunk("XMP ", []byte(xmpMark)),
		webpChunk("prVt", []byte(privateMark)),
	)

	return append(b, trailerMark...)
}

// halfClear is an image in four quarters of colour whose top left is half
// transparent.
func halfClear(w, h int) *image.NRGBA {
	return bannerCorners(w, h, color.NRGBA{0xff, 0, 0, 0x80}, orientGreen, orientBlue, orientYellow)
}

// handedOver is a file of each kind as a camera or an editor writes one,
// stored as orientation `o` says.
func handedOver(t *testing.T, o uint16) map[string][]byte {
	t.Helper()
	tiff := cameraTIFF(o, thumbnail(t))

	return map[string][]byte{
		"image/jpeg": cameraJPEG(t, quarters(40, 24), tiff),
		"image/png":  cameraPNG(t, quarters(40, 24), tiff),
		"image/gif":  cameraGIF(t),
		"image/webp": cameraWebP(t, halfClear(40, 24), tiff),
	}
}

// TestWhatIsKeptOfAFileIsTheImageAndNothingThatIsNotIt: per format, what
// [portrait.Strip] keeps and what it takes out, of a file a camera and an
// editor have both written to.
func TestWhatIsKeptOfAFileIsTheImageAndNothingThatIsNotIt(t *testing.T) {
	sent := handedOver(t, 1)
	carried := map[string][]string{
		"image/jpeg": {gpsMark, xmpMark, iptcMark, commentMark, trailerMark},
		"image/png":  {gpsMark, xmpMark, commentMark, privateMark, trailerMark},
		"image/gif":  {xmpMark, commentMark, privateMark, trailerMark},
		"image/webp": {gpsMark, xmpMark, privateMark, trailerMark},
	}

	for kind, b := range sent {
		t.Run(kind, func(t *testing.T) {
			x := require.New(t)
			kept, k, err := portrait.Strip(b)
			x.NoError(err)
			x.Equal(kind, k)
			for _, s := range carried[kind] {
				x.Contains(string(b), s, "the file to be sent carries nothing to take out")
				x.NotContains(string(kept), s)
			}
			x.NotContains(string(kept), string(thumbnail(t)), "the EXIF thumbnail is kept")
			x.NotContains(string(kept), "Exif", "an orientation of 1 is kept as EXIF")
			x.Equal(1, portrait.Orientation(kept))
		})
	}

	t.Run("a JPEG keeps JFIF, its ICC profile whole and Adobe's marker", func(t *testing.T) {
		x := require.New(t)
		kept, _, err := portrait.Strip(sent["image/jpeg"])
		x.NoError(err)
		x.Contains(string(kept), "JFIF\x00")
		x.Contains(string(kept), "ICC_PROFILE\x00\x01\x02"+iccMark[:len(iccMark)/2])
		x.Contains(string(kept), "ICC_PROFILE\x00\x02\x02"+iccMark[len(iccMark)/2:])
		x.Contains(string(kept), "Adobe\x00\x64")
		x.True(bytes.HasSuffix(kept, []byte{0xff, 0xd9}), "a JPEG kept does not end at its EOI")
	})

	t.Run("a PNG keeps its ICC profile and ends at IEND", func(t *testing.T) {
		x := require.New(t)
		kept, _, err := portrait.Strip(sent["image/png"])
		x.NoError(err)
		x.Contains(string(kept), "iCCPdisplay\x00")
		for _, k := range []string{"tEXt", "iTXt", "tIME", "prVt", "eXIf"} {
			x.NotContains(string(kept), k)
		}
		x.True(bytes.HasSuffix(kept, pngChunk("IEND")), "a PNG kept does not end at IEND")
	})

	t.Run("a GIF keeps both its frames and its loop", func(t *testing.T) {
		x := require.New(t)
		kept, _, err := portrait.Strip(sent["image/gif"])
		x.NoError(err)
		all, err := gif.DecodeAll(bytes.NewReader(kept))
		x.NoError(err)
		x.Len(all.Image, 2)
		x.Equal([]int{10, 20}, all.Delay)
		x.Equal(3, all.LoopCount)
		x.Contains(string(kept), "NETSCAPE2.0")
		x.NotContains(string(kept), "XMP DataXMP")
		x.Equal(byte(0x3b), kept[len(kept)-1])
	})

	t.Run("a WebP keeps its ICC profile, its alpha and its pixels, and says so", func(t *testing.T) {
		x := require.New(t)
		kept, _, err := portrait.Strip(sent["image/webp"])
		x.NoError(err)
		x.Equal([]string{"VP8X", "ICCP", "ALPH", "VP8 "}, webpKinds(kept))
		x.Equal(byte(0x20|0x10), webpChunks(t, kept)["VP8X"][0], "VP8X's flags say an EXIF or XMP chunk that is not there")
		x.Equal(len(kept)-8, int(binary.LittleEndian.Uint32(kept[4:])), "the RIFF's length is not what is kept")
		x.Contains(string(kept), iccMark)
	})
}

// TestThePixelsReadOfWhatIsKeptAreThePixelsReadOfWhatWasSent, exactly, by
// the decoder of each kind.
func TestThePixelsReadOfWhatIsKeptAreThePixelsReadOfWhatWasSent(t *testing.T) {
	for _, o := range []uint16{1, 6} {
		for kind, b := range handedOver(t, o) {
			t.Run(fmt.Sprintf("%s, %d", kind, o), func(t *testing.T) {
				x := require.New(t)
				kept, _, err := portrait.Strip(b)
				x.NoError(err)
				want, err := portrait.Read(b, kind)
				x.NoError(err)
				got, err := portrait.Read(kept, kind)
				x.NoError(err)
				samePixels(t, want, got)
			})
		}
	}
}

// TestTheOrientationIsKeptAloneAsTheLeastEXIFThatSaysIt: in a JPEG, a PNG
// and a WebP, an orientation of 2 to 8 is kept as an EXIF block of 26 bytes
// of TIFF that holds it and nothing else, where the EXIF was; a WebP's
// `VP8X` still says it has one. An orientation of 1, or none, is no EXIF.
func TestTheOrientationIsKeptAloneAsTheLeastEXIFThatSaysIt(t *testing.T) {
	for o := uint16(1); o <= 8; o++ {
		for kind, b := range handedOver(t, o) {
			if kind == "image/gif" {
				continue
			}
			t.Run(fmt.Sprintf("%s, %d", kind, o), func(t *testing.T) {
				x := require.New(t)
				x.Equal(int(o), portrait.Orientation(b))
				kept, _, err := portrait.Strip(b)
				x.NoError(err)
				x.Equal(int(o), portrait.Orientation(kept))
				least := orientTIFF(binary.BigEndian, o)
				x.Len(least, 26)
				switch {
				case o == 1:
					x.NotContains(string(kept), string(least[:8]), "an orientation of 1 is kept")
				case kind == "image/jpeg":
					x.Contains(string(kept), string(jpegSegment(0xe1, []byte("Exif\x00\x00"), least)))
				case kind == "image/png":
					x.Contains(string(kept), string(pngChunk("eXIf", least)))
				case kind == "image/webp":
					x.Equal([]string{"VP8X", "ICCP", "ALPH", "VP8 ", "EXIF"}, webpKinds(kept))
					x.Equal(least, webpChunks(t, kept)["EXIF"])
					x.Equal(byte(0x20|0x10|0x08), webpChunks(t, kept)["VP8X"][0])
				}
				x.NotContains(string(kept), gpsMark)
			})
		}
	}
}

// TestAPhotographOnItsSideIsRenderedUprightFromWhatWasKept: the original of
// a photograph stored on its side is rendered again, later, from what was
// kept alone, the way up it is seen, in each format that carries the tag.
func TestAPhotographOnItsSideIsRenderedUprightFromWhatWasKept(t *testing.T) {
	r, g, b, y := orientRed, orientGreen, orientBlue, orientYellow
	tiff := cameraTIFF(6, thumbnail(t))
	stored := bannerCorners(32, 64, g, y, r, b)
	for kind, f := range map[string][]byte{
		"image/jpeg": cameraJPEG(t, stored, tiff),
		"image/png":  cameraPNG(t, stored, tiff),
		"image/webp": cameraWebP(t, bannerCorners(32, 64, g, y, r, color.NRGBA{0, 0, 0xff, 0x80}), tiff),
	} {
		t.Run(kind, func(t *testing.T) {
			x := require.New(t)
			v, err := portrait.RenderBanner(t.Context(), f)
			x.NoError(err)
			x.Equal([]int{64, 32}, []int{v.Original.Width, v.Original.Height})

			again, err := portrait.RenderBannerKept(t.Context(), v.Original.Image, nil)
			x.NoError(err)
			x.Equal([]int{64, 32}, []int{again.Width, again.Height})
			got := seen(bannerRead(t, again))
			near(t, r, got[0])
			near(t, g, got[1])
			near(t, y, got[3])
		})
	}
}

// TestStripOfWhatStripKeptIsTheSameBytes, per format and per orientation.
func TestStripOfWhatStripKeptIsTheSameBytes(t *testing.T) {
	for _, o := range []uint16{1, 3, 6, 8} {
		for kind, b := range handedOver(t, o) {
			t.Run(fmt.Sprintf("%s, %d", kind, o), func(t *testing.T) {
				x := require.New(t)
				once, k, err := portrait.Strip(b)
				x.NoError(err)
				twice, k2, err := portrait.Strip(once)
				x.NoError(err)
				x.Equal(k, k2)
				x.Equal(once, twice)
			})
		}
	}
}

// TestWhatIsKeptIsNeverHeavierThanWhatWasHandedOver: of every file built
// here, and of the one edge where the orientation would make it heavier --
// an EXIF block cut short, of less than the 26 bytes the least TIFF holding
// the tag is, that is read all the same. Then no EXIF is kept, and the
// image is kept upright as it is stored.
func TestWhatIsKeptIsNeverHeavierThanWhatWasHandedOver(t *testing.T) {
	for o := uint16(1); o <= 8; o++ {
		for kind, b := range handedOver(t, o) {
			kept, _, err := portrait.Strip(b)
			require.NoError(t, err)
			require.LessOrEqual(t, len(kept), len(b), "%s, %d", kind, o)
		}
	}

	// The TIFF of one entry and no next IFD's offset: 22 bytes, which the
	// tag is read from.
	short := orientTIFF(binary.BigEndian, 6)[:22]
	m := halfClear(40, 24)
	var raw bytes.Buffer
	require.NoError(t, jpeg.Encode(&raw, m, nil))
	for kind, b := range map[string][]byte{
		"image/jpeg": append(append([]byte{0xff, 0xd8}, jpegSegment(0xe1, []byte("Exif\x00\x00"), short)...), raw.Bytes()[2:]...),
		"image/png":  orientPNGOf(t, m, short),
		"image/webp": cameraWebP(t, m, short),
	} {
		t.Run("cut short, "+kind, func(t *testing.T) {
			x := require.New(t)
			x.Equal(6, portrait.Orientation(b), "the block cut short is not read, so it proves nothing")
			kept, _, err := portrait.Strip(b)
			x.NoError(err)
			x.LessOrEqual(len(kept), len(b))
			x.Equal(1, portrait.Orientation(kept))
			x.NotContains(string(kept), "Exif")
			x.NotContains(string(kept), "eXIf")
			x.NotContains(string(kept), "EXIF")
		})
	}
}

// orientPNGOf is `m` as a PNG with the EXIF block `tiff` before its pixels.
func orientPNGOf(t *testing.T, m image.Image, tiff []byte) []byte {
	t.Helper()
	raw := encoded(t, m)
	at := 8 + 25

	return append(append(append([]byte{}, raw[:at]...), pngChunk("eXIf", tiff)...), raw[at:]...)
}

// TestWhatCannotBeWalkedToItsEndIsNotAnImage: every file cut short, of each
// format -- no EOI, no IEND, a RIFF longer than the file, a GIF before its
// first whole image -- and a segment or a chunk that says it runs past the
// end. (A GIF cut short after a whole image is kept as far as it goes:
// `TestAGIFCutShortAfterAWholeImageIsKeptAsFarAsItGoes`.)
func TestWhatCannotBeWalkedToItsEndIsNotAnImage(t *testing.T) {
	for kind, b := range handedOver(t, 6) {
		kept, _, err := portrait.Strip(b)
		require.NoError(t, err)
		t.Run(kind, func(t *testing.T) {
			if kind == "image/gif" {
				kept = kept[:gifFirstImageEnd(t, kept)]
			}
			for n := range len(kept) {
				_, _, err := portrait.Strip(kept[:n])
				require.ErrorIs(t, err, portrait.ErrNotAnImage, "%d bytes of %d were walked", n, len(kept))
			}
		})
	}

	t.Run("a length past the end", func(t *testing.T) {
		x := require.New(t)
		j := handedOver(t, 1)["image/jpeg"]
		long := append([]byte{}, j...)
		binary.BigEndian.PutUint16(long[4:], 0xffff) // the JFIF segment
		_, _, err := portrait.Strip(long[:min(len(long), 0xffff)])
		x.ErrorIs(err, portrait.ErrNotAnImage)

		p := encoded(t, quarters(8, 8))
		binary.BigEndian.PutUint32(p[8:], 1<<30) // IHDR
		_, _, err = portrait.Strip(p)
		x.ErrorIs(err, portrait.ErrNotAnImage)

		w := riff(webpChunk("VP8 ", make([]byte, 10)))
		binary.LittleEndian.PutUint32(w[16:], 11)
		_, _, err = portrait.Strip(w)
		x.ErrorIs(err, portrait.ErrNotAnImage)

		_, _, err = portrait.Strip([]byte("GIF89a\x01\x00\x01\x00\x00\x00\x00\x2c"))
		x.ErrorIs(err, portrait.ErrNotAnImage)
	})

	t.Run("and none of them is rendered", func(t *testing.T) {
		j := handedOver(t, 1)["image/jpeg"]
		_, err := portrait.Render(t.Context(), j[:len(j)-len(trailerMark)-2])
		require.ErrorIs(t, err, portrait.ErrNotAnImage)
	})
}

// gifFirstImageEnd is where the first whole image of the GIF `b` ends: the
// least of its lengths [portrait.Strip] keeps.
func gifFirstImageEnd(t *testing.T, b []byte) int {
	t.Helper()
	for n := range len(b) {
		if _, _, err := portrait.Strip(b[:n]); err == nil {
			return n
		}
	}
	require.FailNow(t, "no length of the GIF short of the whole is kept")

	return 0
}

// TestAJPEGIsWalkedPastWhatADecoderPassesOver: bytes that begin no marker
// between two segments, and `FF 00` between two segments, are passed over by
// Go's decoder and by libjpeg, so the file is read; and `strip` walks it,
// keeps none of them, and keeps the same pixels. One that ends while they are
// passed over is no image.
func TestAJPEGIsWalkedPastWhatADecoderPassesOver(t *testing.T) {
	sent := handedOver(t, 6)["image/jpeg"]
	clean, _, err := portrait.Strip(sent)
	require.NoError(t, err)
	// After SOI and the JFIF segment.
	at := 4 + int(binary.BigEndian.Uint16(sent[4:]))

	for name, stray := range map[string][]byte{
		"bytes that begin no marker": []byte("\x12\x34\x00\x56"),
		"FF 00":                      {0xff, 0x00},
		"both, twice":                {0x01, 0x02, 0xff, 0x00, 0x03, 0xff, 0x00},
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			b := append(append(append([]byte{}, sent[:at]...), stray...), sent[at:]...)
			want, err := portrait.Read(b, "image/jpeg")
			x.NoError(err, "a decoder does not read it, so this proves nothing")

			kept, kind, err := portrait.Strip(b)
			x.NoError(err)
			x.Equal("image/jpeg", kind)
			x.Equal(clean, kept, "what was passed over is kept")
			x.LessOrEqual(len(kept), len(b))
			got, err := portrait.Read(kept, kind)
			x.NoError(err)
			samePixels(t, want, got)

			twice, _, err := portrait.Strip(kept)
			x.NoError(err)
			x.Equal(kept, twice)

			_, _, err = portrait.Strip(b[:at+len(stray)])
			x.ErrorIs(err, portrait.ErrNotAnImage, "a file that ends while it is passed over")
		})
	}
}

// TestAGIFCutShortAfterAWholeImageIsKeptAsFarAsItGoes: Go's decoder reads a
// GIF's first image and no further, so one cut inside its second frame is
// read; it is kept as far as its last whole block and nothing is added, no
// trailer, so it is never heavier; its first frame's pixels are the same,
// and it is rendered. The second frame's control block, with no image after
// it, is not kept. One whole but for its trailer is kept byte for byte. One
// cut inside its first frame is no image.
func TestAGIFCutShortAfterAWholeImageIsKeptAsFarAsItGoes(t *testing.T) {
	sent := handedOver(t, 1)["image/gif"]
	whole, _, err := portrait.Strip(sent)
	require.NoError(t, err)
	first := gifFirstImageEnd(t, whole)
	want, err := portrait.Read(sent, "image/gif")
	require.NoError(t, err)

	t.Run("inside its second frame", func(t *testing.T) {
		x := require.New(t)
		// Inside the second image's data, past its control block.
		for _, n := range []int{first + 9, len(whole) - 10, len(whole) - 2} {
			cut := whole[:n]
			_, err := gif.Decode(bytes.NewReader(cut))
			x.NoError(err, "a decoder does not read it, so this proves nothing")

			kept, kind, err := portrait.Strip(cut)
			x.NoError(err, "%d bytes of %d", n, len(whole))
			x.Equal("image/gif", kind)
			x.Equal(whole[:first], kept,
				"%d bytes of %d: not its first frame alone, as it was", n, len(whole))
			x.LessOrEqual(len(kept), len(cut))

			_, err = gif.Decode(bytes.NewReader(kept))
			x.NoError(err)
			got, err := portrait.Read(kept, kind)
			x.NoError(err)
			samePixels(t, want, got)

			twice, _, err := portrait.Strip(kept)
			x.NoError(err)
			x.Equal(kept, twice)

			_, err = portrait.RenderBanner(t.Context(), cut)
			x.NoError(err)
		}
	})

	t.Run("inside its first frame", func(t *testing.T) {
		x := require.New(t)
		_, _, err := portrait.Strip(whole[:first-1])
		x.ErrorIs(err, portrait.ErrNotAnImage)
		_, err = portrait.RenderBanner(t.Context(), whole[:first-1])
		x.ErrorIs(err, portrait.ErrNotAnImage)
	})

	t.Run("at a block that is none", func(t *testing.T) {
		x := require.New(t)
		b := append(append([]byte{}, whole[:first]...), 0x99, 0x3b)
		kept, _, err := portrait.Strip(b)
		x.NoError(err)
		x.Equal(whole[:first], kept)
	})

	t.Run("whole but for its trailer", func(t *testing.T) {
		x := require.New(t)
		b := whole[:len(whole)-1]
		x.Equal(byte(0x3b), whole[len(whole)-1], "what was cut is not the trailer, so this proves nothing")
		_, err := gif.Decode(bytes.NewReader(b))
		x.NoError(err, "a decoder does not read it, so this proves nothing")

		kept, _, err := portrait.Strip(b)
		x.NoError(err)
		x.Equal(b, kept, "not kept byte for byte")
		twice, _, err := portrait.Strip(kept)
		x.NoError(err)
		x.Equal(kept, twice)
	})
}

// TestAnAnimatedWebPIsNotAnImage: `golang.org/x/image/webp` does not read
// one, so it is refused as it was; a GIF's animation is kept and drawn as its
// first frame (`TestABannerOfAGIFIsItsFirstFrame`).
func TestAnAnimatedWebPIsNotAnImage(t *testing.T) {
	x := require.New(t)
	frame := webpChunks(t, webpOf(t, quarters(16, 16)))["VP8 "]
	anmf := []byte{0, 0, 0, 0, 0, 0, 15, 0, 0, 15, 0, 0, 100, 0, 0, 0}
	anmf = append(anmf, webpChunk("VP8 ", frame)...)
	b := riff(vp8x(0x02, 16, 16), webpChunk("ANIM", make([]byte, 6)), webpChunk("ANMF", anmf), webpChunk("ANMF", anmf))

	kept, _, err := portrait.Strip(b)
	x.NoError(err)
	x.Equal(b, kept, "an animation is not kept whole")

	_, err = portrait.Render(t.Context(), b)
	x.ErrorIs(err, portrait.ErrNotAnImage)
	_, err = portrait.RenderBanner(t.Context(), b)
	x.ErrorIs(err, portrait.ErrNotAnImage)
}

// TestAWebPIsDrawnInItsOwnColours: flat patches -- black, white, a middle
// grey and the three primaries -- through a lossy WebP come back within 2 of
// what was put in. Read as Go reads a JPEG's colours, as the full range,
// black came back as 16 and white as 235.
func TestAWebPIsDrawnInItsOwnColours(t *testing.T) {
	for _, c := range []color.NRGBA{
		{0, 0, 0, 255}, {255, 255, 255, 255}, {128, 128, 128, 255},
		{255, 0, 0, 255}, {0, 255, 0, 255}, {0, 0, 255, 255},
	} {
		t.Run(fmt.Sprint(c), func(t *testing.T) {
			x := require.New(t)
			b := webpOf(t, paint(64, 64, func(int, int) color.Color { return c }))
			m, err := portrait.Read(b, portrait.WebP)
			x.NoError(err)
			got := color.NRGBAModel.Convert(m.At(32, 32)).(color.NRGBA)
			for i, d := range []int{int(got.R) - int(c.R), int(got.G) - int(c.G), int(got.B) - int(c.B)} {
				x.LessOrEqual(max(d, -d), 2, "channel %d: %v came back as %v", i, c, got)
			}
		})
	}

	t.Run("and not as Go converts a JPEG's", func(t *testing.T) {
		x := require.New(t)
		b := webpOf(t, paint(64, 64, func(int, int) color.Color { return color.Black }))
		m, err := xwebp.Decode(bytes.NewReader(b))
		x.NoError(err)
		x.IsType(&image.YCbCr{}, m)
		x.GreaterOrEqual(color.NRGBAModel.Convert(m.At(32, 32)).(color.NRGBA).R, uint8(12), "Go's own conversion reads black as black, so this proves nothing")
	})
}

// TestOddSizesAreRenderedAndReadBack: 1 by 1, 1 by 512 and 513 by 511, as a
// portrait and as a banner.
func TestOddSizesAreRenderedAndReadBack(t *testing.T) {
	for _, s := range []image.Point{{1, 1}, {1, 512}, {512, 1}, {513, 511}} {
		t.Run(fmt.Sprintf("%dx%d", s.X, s.Y), func(t *testing.T) {
			x := require.New(t)
			b := encoded(t, halfClear(s.X, s.Y))
			p, err := portrait.Render(t.Context(), b)
			x.NoError(err)
			decoded(t, p.Small)
			decoded(t, p.Large)
			v, err := portrait.RenderBanner(t.Context(), b)
			x.NoError(err)
			x.Equal([]int{s.X, s.Y}, []int{v.Width, v.Height})
			bannerRead(t, v)
		})
	}
}

// TestNothingDecodesAnImageByWhicheverDecoderIsRegistered: the WebP encoder
// roster links registers a decoder of its own, and `image.Decode` takes the
// first registered (`decode.go`). So no file of this module outside its
// tests calls `image.Decode` or `image.DecodeConfig`: each decoder is named.
func TestNothingDecodesAnImageByWhicheverDecoderIsRegistered(t *testing.T) {
	x := require.New(t)
	root := moduleRoot(t)
	fset := token.NewFileSet()

	read, named := 0, 0
	x.NoError(filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", ".git", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		read++

		f, err := parser.ParseFile(fset, p, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		local := ""
		for _, im := range f.Imports {
			if path, _ := strconv.Unquote(im.Path.Value); path == "image" {
				local = "image"
				if im.Name != nil {
					local = im.Name.Name
				}
			}
		}
		if local == "" {
			return nil
		}
		if f, err = parser.ParseFile(fset, p, nil, 0); err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			s, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if id, ok := s.X.(*ast.Ident); ok && id.Name == local {
				switch s.Sel.Name {
				case "Decode", "DecodeConfig":
					rel, _ := filepath.Rel(root, p)
					x.Failf("an image decoded by whichever decoder is registered", "%s: %s.%s; call the decoder of the kind by name",
						rel+":"+strconv.Itoa(fset.Position(s.Pos()).Line), local, s.Sel.Name)
				}
			}
			if id, ok := s.X.(*ast.Ident); ok && (id.Name == "jpeg" || id.Name == "xwebp") && s.Sel.Name == "DecodeConfig" {
				named++
			}
			return true
		})
		return nil
	}))
	x.Greater(read, 100, "the walk read too little of the module to say anything")
	x.Positive(named, "no decoder named anywhere, which roster reads images by")
}

// moduleRoot is the directory of this module's `go.mod`.
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	require.NoError(t, err)
	for range 8 {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		dir = filepath.Dir(dir)
	}
	t.Fatal("no go.mod above the working directory")

	return ""
}
