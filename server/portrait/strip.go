package portrait

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
)

// # What is kept of what was handed over
//
// The original is the file as it was handed over, less what says nothing of
// the image (#783): [strip] walks its container and copies what is on a list,
// and decodes no pixel. So nothing is encoded again to keep it, no detail
// goes and no file grows, and what is taken out is what a camera, an editor
// or a phone writes about the picture -- where it was taken, by whom, with
// what, a thumbnail of what it was before it was cropped.
//
// What a file is, is read from its first bytes ([kindOf]), and nowhere else.
// Per kind, what is kept:
//
//   - JPEG, from SOI, segment by segment, through every scan, to EOI: every
//     marker segment that is not `APPn` or `COM`; `APP0` that is JFIF,
//     `APP2` that is an ICC profile (every chunk of it), `APP14` that is
//     Adobe's colour marker. Out: every other `APPn` (EXIF, XMP, JFXX, MPF,
//     IPTC, content credentials), `COM`, and everything after EOI. What Go's
//     decoder and libjpeg pass over between segments is passed over and not
//     kept: bytes that are not `FF` where a marker should begin, and `FF 00`
//     outside a scan.
//   - PNG, from the signature, chunk by chunk to `IEND`: the critical
//     chunks; `tRNS`, `gAMA`, `cHRM`, `sRGB`, `iCCP`, `cICP`, `mDCV`,
//     `cLLI`, `sBIT`, `bKGD`, `pHYs`, `hIST`, `sPLT`; an animation's `acTL`,
//     `fcTL` and `fdAT`; each copied whole, its CRC with it. Out: text of
//     every kind, `tIME`, `eXIf`, every chunk not on the list, and
//     everything after `IEND`.
//   - GIF, the header, the screen and its colour table, then block by block
//     to the trailer: every image, every graphic control extension, and the
//     application extensions `NETSCAPE2.0`, `ANIMEXTS1.0` (the loop count)
//     and `ICCRGBG1012`. Out: comments, plain text, every other application
//     extension, and everything after the trailer. One that ends early, or
//     meets a block that is none, after at least one whole image, is kept
//     as far as its last whole block and nothing is added to it: an
//     animation cut off inside its third frame keeps its first two. It is
//     left with no trailer, since Go's decoder and a browser read the first
//     frame of one without it, and [strip] only ever takes out. A control
//     block left with no image after it is not kept.
//   - WebP, the RIFF header, then chunk by chunk within the length it says:
//     `VP8 `, `VP8L`, `VP8X`, `ALPH`, `ICCP`, `ANIM`, `ANMF`. Out: `EXIF`,
//     `XMP `, every chunk not on the list, and everything after the RIFF's
//     own length; `VP8X`'s flags say what is so after, and the RIFF's length
//     is written again.
//
// What cannot be walked to its end -- a segment or a chunk that runs past
// the file, no EOI, no `IEND`, a JPEG that ends while it is passed over, a
// GIF with no whole image before it ends or meets a block that is none -- is
// [ErrNotAnImage].
//
// # The orientation is kept, alone
//
// A phone held upright stores its photograph on its side, with an EXIF tag
// that says to turn it (`orient.go`). Turning the pixels of a JPEG is
// encoding it again, which is what this does not do, and dropping the tag
// lays the picture on its side. So where the tag says 2 to 8, the EXIF block
// is written again as the least that says it ([orientationTIFF]): in a JPEG
// an `APP1` where the first EXIF segment was, in a PNG an `eXIf` chunk where
// it was, in a WebP an `EXIF` chunk where it was, `VP8X`'s flag left set.
// Where it is 1, absent or unreadable, no EXIF is kept at all.
//
// That block is 26 bytes of TIFF, the least a TIFF holding the tag can be.
// Where the block it would replace is shorter -- one cut short that
// [tiffOrientation] reads all the same -- no EXIF is kept, and the image is
// upright as stored. So what is kept is never heavier than what was handed
// over, and [strip] of what [strip] kept is the same bytes.

// The kinds of file an original is, as [strip] answers them.
const (
	kindJPEG = "image/jpeg"
	kindPNG  = "image/png"
	kindGIF  = "image/gif"
	kindWebP = WebP
)

// pngSignature is the eight bytes a PNG begins with.
var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// kindOf is which of the four `b` is, read from its first bytes, or "" for
// none of them.
func kindOf(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte{0xff, 0xd8, 0xff}):
		return kindJPEG
	case bytes.HasPrefix(b, pngSignature):
		return kindPNG
	case bytes.HasPrefix(b, []byte("GIF87a")), bytes.HasPrefix(b, []byte("GIF89a")):
		return kindGIF
	case len(b) >= 12 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return kindWebP
	}

	return ""
}

// strip is `b` less what is not the image, and the kind of file it is: the
// file comment above says what is kept of each.
func strip(b []byte) (kept []byte, kind string, err error) {
	kind = kindOf(b)
	switch kind {
	case kindJPEG:
		kept, err = stripJPEG(b)
	case kindPNG:
		kept, err = stripPNG(b)
	case kindGIF:
		kept, err = stripGIF(b)
	case kindWebP:
		kept, err = stripWebP(b)
	default:
		err = ErrNotAnImage
	}
	if err != nil {
		return nil, "", err
	}

	return kept, kind, nil
}

// orientationTIFF is the least TIFF that says orientation `o`: a big-endian
// header, one IFD of one entry -- tag 0x0112, a SHORT, one of it -- and no
// next IFD. 26 bytes.
func orientationTIFF(o int) []byte {
	b := []byte{'M', 'M', 0, 42, 0, 0, 0, 8, 0, 1}
	b = binary.BigEndian.AppendUint16(b, 0x0112)
	b = binary.BigEndian.AppendUint16(b, 3)
	b = binary.BigEndian.AppendUint32(b, 1)
	b = binary.BigEndian.AppendUint16(b, uint16(o))
	b = append(b, 0, 0)

	return binary.BigEndian.AppendUint32(b, 0)
}

// keptOrientation is the TIFF an EXIF block `tiff` is written again as: the
// orientation alone, where it says 2 to 8 and the block is no shorter than
// what replaces it; nil, for no EXIF at all, otherwise.
func keptOrientation(tiff []byte) []byte {
	o := tiffOrientation(tiff)
	if o < 2 || o > 8 {
		return nil
	}
	t := orientationTIFF(o)
	if len(tiff) < len(t) {
		return nil
	}

	return t
}

// The JPEG markers [stripJPEG] reads by name.
const (
	jpegSOI  = 0xd8
	jpegEOI  = 0xd9
	jpegSOS  = 0xda
	jpegTEM  = 0x01
	jpegRST0 = 0xd0
	jpegRST7 = 0xd7
	jpegAPP0 = 0xe0
	jpegAPP1 = 0xe1
	jpegAPP2 = 0xe2
	jpegAPPE = 0xee
	jpegAPPF = 0xef
	jpegCOM  = 0xfe
)

// stripJPEG is [strip] of a JPEG.
func stripJPEG(b []byte) ([]byte, error) {
	out := make([]byte, 0, len(b))
	out = append(out, 0xff, jpegSOI)
	at := 2
	exif := false // the first EXIF segment is behind
	scanned := false
	for {
		// A marker, after any number of fill bytes. What is not `FF` where
		// a marker should begin is passed over to the next `FF`, as Go's
		// decoder and libjpeg pass it over, and is not kept.
		if at < len(b) && b[at] != 0xff {
			i := bytes.IndexByte(b[at:], 0xff)
			if i < 0 {
				return nil, ErrNotAnImage
			}
			at += i
		}
		for at < len(b) && b[at] == 0xff {
			at++
		}
		if at >= len(b) {
			return nil, ErrNotAnImage
		}
		marker := b[at]
		at++

		switch {
		case marker == jpegEOI:
			return append(out, 0xff, jpegEOI), nil
		case marker == jpegTEM || (marker >= jpegRST0 && marker <= jpegRST7):
			// Markers that stand alone.
			out = append(out, 0xff, marker)
			continue
		case marker == 0:
			// `FF 00` outside a scan is extraneous: passed over, as a
			// decoder passes it over, and not kept.
			continue
		case marker == jpegSOI:
			return nil, ErrNotAnImage
		}

		if at+2 > len(b) {
			return nil, ErrNotAnImage
		}
		n := int(binary.BigEndian.Uint16(b[at:]))
		if n < 2 || at+n > len(b) {
			return nil, ErrNotAnImage
		}
		seg := b[at-2 : at+n]
		body := b[at+2 : at+n]
		at += n

		switch {
		case marker >= jpegAPP0 && marker <= jpegAPPF || marker == jpegCOM:
			switch {
			case marker == jpegAPP0 && bytes.HasPrefix(body, []byte("JFIF\x00")),
				marker == jpegAPP2 && bytes.HasPrefix(body, []byte("ICC_PROFILE\x00")),
				marker == jpegAPPE && bytes.HasPrefix(body, []byte("Adobe")):
				out = append(out, seg...)
			case marker == jpegAPP1 && !exif && !scanned && bytes.HasPrefix(body, []byte("Exif\x00\x00")):
				// The first EXIF segment, which `orient.go` reads the tag
				// from: the tag alone, or nothing.
				exif = true
				if t := keptOrientation(body[6:]); t != nil {
					out = append(out, 0xff, jpegAPP1)
					out = binary.BigEndian.AppendUint16(out, uint16(2+6+len(t)))
					out = append(out, "Exif\x00\x00"...)
					out = append(out, t...)
				}
			}

		case marker == jpegSOS:
			out = append(out, seg...)
			scanned = true

			// The scan's data runs to the next marker that is neither a
			// byte stuffed (FF00) nor a restart (RSTn).
			from := at
			for {
				i := bytes.IndexByte(b[at:], 0xff)
				if i < 0 || at+i+1 >= len(b) {
					return nil, ErrNotAnImage
				}
				at += i
				next := b[at+1]
				if next == 0 || (next >= jpegRST0 && next <= jpegRST7) {
					at += 2
					continue
				}

				break
			}
			out = append(out, b[from:at]...)

		default:
			out = append(out, seg...)
		}
	}
}

// pngKept is every chunk of a PNG [stripPNG] keeps.
var pngKept = map[string]bool{
	"IHDR": true, "PLTE": true, "IDAT": true, "IEND": true,
	"tRNS": true, "gAMA": true, "cHRM": true, "sRGB": true, "iCCP": true,
	"cICP": true, "mDCV": true, "cLLI": true, "sBIT": true, "bKGD": true,
	"pHYs": true, "hIST": true, "sPLT": true,
	"acTL": true, "fcTL": true, "fdAT": true,
}

// stripPNG is [strip] of a PNG.
func stripPNG(b []byte) ([]byte, error) {
	out := make([]byte, 0, len(b))
	out = append(out, pngSignature...)
	at := len(pngSignature)
	exif := false
	for {
		if at+12 > len(b) {
			return nil, ErrNotAnImage
		}
		n := int(binary.BigEndian.Uint32(b[at:]))
		if n < 0 || n > len(b)-at-12 {
			return nil, ErrNotAnImage
		}
		kind := string(b[at+4 : at+8])
		chunk := b[at : at+12+n]
		at += 12 + n

		switch {
		case kind == "eXIf" && !exif:
			exif = true
			if t := keptOrientation(chunk[8 : 8+n]); t != nil {
				out = binary.BigEndian.AppendUint32(out, uint32(len(t)))
				body := append([]byte("eXIf"), t...)
				out = append(out, body...)
				out = binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(body))
			}
		case pngKept[kind]:
			out = append(out, chunk...)
		}
		if kind == "IEND" {
			return out, nil
		}
	}
}

// gifApplications is every application extension of a GIF [stripGIF] keeps,
// by its identifier and authentication code.
var gifApplications = map[string]bool{
	"NETSCAPE2.0": true, // the loop count
	"ANIMEXTS1.0": true, // the same, as another writer names it
	"ICCRGBG1012": true, // the ICC profile
}

// The blocks of a GIF [stripGIF] reads by name.
const (
	gifImage       = 0x2c
	gifExtension   = 0x21
	gifTrailer     = 0x3b
	gifControl     = 0xf9
	gifApplication = 0xff
)

// stripGIF is [strip] of a GIF.
func stripGIF(b []byte) ([]byte, error) {
	// The header, and the screen's descriptor.
	if len(b) < 13 {
		return nil, ErrNotAnImage
	}
	at := 13
	if flags := b[10]; flags&0x80 != 0 {
		at += 3 << ((flags & 0x07) + 1)
	}
	if at > len(b) {
		return nil, ErrNotAnImage
	}
	out := make([]byte, 0, len(b))
	out = append(out, b[:at]...)

	// subBlocks is where the sub-blocks from `at` end, past their
	// terminator, or -1 where they run past the file.
	subBlocks := func(at int) int {
		for {
			if at >= len(b) {
				return -1
			}
			n := int(b[at])
			at++
			if n == 0 {
				return at
			}
			at += n
		}
	}

	// images is how many whole images are kept; waiting, where in `out`
	// each control block that waits for its image is.
	images := 0
	var waiting [][2]int

	// short is a GIF that ends early or meets a block that is none: kept as
	// far as its last whole block, where it has a whole image, and nothing
	// added -- no trailer, which Go's decoder and a browser read the first
	// frame without, so what is kept is never heavier; a control block with
	// no image after it is not kept. With no whole image, it is no image.
	short := func() ([]byte, error) {
		if images == 0 {
			return nil, ErrNotAnImage
		}
		for i := len(waiting) - 1; i >= 0; i-- {
			out = append(out[:waiting[i][0]], out[waiting[i][1]:]...)
		}
		return out, nil
	}

	for {
		if at >= len(b) {
			return short()
		}
		switch b[at] {
		case gifTrailer:
			return append(out, gifTrailer), nil

		case gifImage:
			from := at
			if at+10 > len(b) {
				return short()
			}
			flags := b[at+9]
			at += 10
			if flags&0x80 != 0 {
				at += 3 << ((flags & 0x07) + 1)
			}
			// The LZW code size, then the data.
			at++
			if at > len(b) {
				return short()
			}
			if at = subBlocks(at); at < 0 {
				return short()
			}
			out = append(out, b[from:at]...)
			images++
			waiting = waiting[:0]

		case gifExtension:
			from := at
			if at+2 > len(b) {
				return short()
			}
			label := b[at+1]
			end := subBlocks(at + 2)
			if end < 0 {
				return short()
			}
			at = end
			switch label {
			case gifControl:
				waiting = append(waiting, [2]int{len(out), len(out) + end - from})
				out = append(out, b[from:end]...)
			case gifApplication:
				// The first sub-block is the identifier and the code.
				if id := b[from+2:]; len(id) >= 12 && id[0] == 11 && gifApplications[string(id[1:12])] {
					out = append(out, b[from:end]...)
				}
			}

		default:
			return short()
		}
	}
}

// webpKept is every chunk of a WebP [stripWebP] keeps.
var webpKept = map[string]bool{
	"VP8 ": true, "VP8L": true, "VP8X": true, "ALPH": true,
	"ICCP": true, "ANIM": true, "ANMF": true,
}

// The flags of `VP8X` that say a chunk [stripWebP] reads is there.
const (
	webpEXIF = 1 << 3
	webpXMP  = 1 << 2
)

// stripWebP is [strip] of a WebP.
func stripWebP(b []byte) ([]byte, error) {
	size := int64(binary.LittleEndian.Uint32(b[4:]))
	if size < 4 || size > int64(len(b)-8) {
		return nil, ErrNotAnImage
	}
	end := 8 + int(size)
	out := make([]byte, 12, len(b))
	copy(out, b[:12])
	vp8x := -1 // where in `out` VP8X's flags are
	exif, kept := false, false
	for at := 12; at < end; {
		if at+8 > end {
			return nil, ErrNotAnImage
		}
		kind := string(b[at : at+4])
		n := int64(binary.LittleEndian.Uint32(b[at+4:]))
		// A chunk is padded to an even length, and the padding is within
		// the RIFF; a last chunk of odd length some writers leave unpadded.
		padded := n + n%2
		if n > int64(end-at-8) {
			return nil, ErrNotAnImage
		}
		if padded > int64(end-at-8) {
			padded = n
		}
		chunk := b[at : at+8+int(padded)]
		at += 8 + int(padded)

		switch {
		case kind == "EXIF" && !exif:
			exif = true
			tiff := chunk[8 : 8+n]
			if rest, ok := bytes.CutPrefix(tiff, []byte("Exif\x00\x00")); ok {
				tiff = rest
			}
			if t := keptOrientation(tiff); t != nil {
				kept = true
				out = append(out, "EXIF"...)
				out = binary.LittleEndian.AppendUint32(out, uint32(len(t)))
				out = append(out, t...)
			}
		case kind == "VP8X" && vp8x < 0 && n >= 1:
			vp8x = len(out) + 8
			out = append(out, chunk...)
		case webpKept[kind]:
			out = append(out, chunk...)
		}
	}
	if vp8x >= 0 {
		out[vp8x] &^= webpXMP
		if !kept {
			out[vp8x] &^= webpEXIF
		}
	}
	binary.LittleEndian.PutUint32(out[4:], uint32(len(out)-8))

	return out, nil
}
