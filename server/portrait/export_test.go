package portrait

import "image"

// Read is a file of the type `kind` read as roster reads one: by the decoder
// that kind names, and a lossy WebP in its own colours.
func Read(b []byte, kind string) (image.Image, error) { return decode(b, kind) }

// Strip is [strip].
func Strip(b []byte) ([]byte, string, error) { return strip(b) }

// Orientation is [orientation].
func Orientation(b []byte) int { return orientation(b) }
