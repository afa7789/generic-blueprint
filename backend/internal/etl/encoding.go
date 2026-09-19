package etl

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"
)

// Encoding identifies how the bytes of a source map to text. Only the two
// families a legacy export actually ships are listed: UTF-8 (with or without
// a byte order mark) and Windows-1252, the practical superset of ISO-8859-1
// that spreadsheet and ERP exports emit.
type Encoding string

const (
	// EncodingAuto asks Import to detect the encoding from the stream.
	EncodingAuto Encoding = ""
	// UTF8 is UTF-8 without a byte order mark.
	UTF8 Encoding = "utf-8"
	// UTF8BOM is UTF-8 with a leading byte order mark.
	UTF8BOM Encoding = "utf-8-bom"
	// Windows1252 is the single byte encoding decoded when the probe is not
	// valid UTF-8. It accepts every byte, so no input is rejected for being
	// unreadable, and it agrees with ISO-8859-1 on the accented letters that
	// dominate Latin text.
	Windows1252 Encoding = "windows-1252"
)

// ErrUnsupportedEncoding reports a stream whose encoding this package
// recognises but does not decode, so the importer fails loudly instead of
// transcoding it into mojibake.
var ErrUnsupportedEncoding = errors.New("etl: unsupported encoding")

// probeSize is how many bytes the detector looks at before deciding. A UTF-8
// multi-byte sequence anywhere in the first block separates the two
// encodings; a block that is pure ASCII decodes identically either way.
const probeSize = 8 << 10

// DetectEncoding reports how the head of r is encoded without consuming it.
//
// The order matters: a byte order mark is explicit, so it wins; otherwise a
// probe that is valid UTF-8 (after dropping a rune the probe boundary cut in
// half) is UTF-8; anything else is the single byte fallback.
func DetectEncoding(r *bufio.Reader) (Encoding, error) {
	probe, err := r.Peek(probeSize)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, bufio.ErrBufferFull) {
		return EncodingAuto, fmt.Errorf("probe source: %w", err)
	}
	switch {
	case bytes.HasPrefix(probe, []byte{0xEF, 0xBB, 0xBF}):
		return UTF8BOM, nil
	case bytes.HasPrefix(probe, []byte{0xFF, 0xFE}), bytes.HasPrefix(probe, []byte{0xFE, 0xFF}):
		// ponytail: UTF-16 is detected and refused rather than transcoded, so
		// it fails loudly instead of importing mojibake; add a decoder when a
		// source ships UTF-16.
		return EncodingAuto, fmt.Errorf("%w: utf-16 byte order mark", ErrUnsupportedEncoding)
	case utf8.Valid(probe), utf8.Valid(dropPartialRune(probe)):
		return UTF8, nil
	default:
		return Windows1252, nil
	}
}

// dropPartialRune removes the trailing bytes of a multi-byte sequence the
// probe cut in half, so a UTF-8 file is not mistaken for Windows-1252 just
// because the boundary landed inside a character.
func dropPartialRune(p []byte) []byte {
	for i := len(p) - 1; i >= 0 && i > len(p)-utf8.UTFMax; i-- {
		if p[i]&0xC0 != 0x80 {
			return p[:i]
		}
	}
	return p
}

// Decode returns a reader that yields UTF-8 for the given encoding. A UTF-8
// stream is returned as is except for a stripped byte order mark, which would
// otherwise become part of the first header field.
func Decode(r *bufio.Reader, encoding Encoding) io.Reader {
	switch encoding {
	case UTF8BOM:
		if _, err := r.Discard(len(utf8BOM)); err != nil {
			// The probe already saw the mark, so this only fails on a reader
			// that cannot deliver bytes it buffered; the caller's next read
			// reports the underlying error.
			return r
		}
		return r
	case Windows1252:
		return &windows1252Reader{src: r}
	default:
		return r
	}
}

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// cp1252High maps the code points Windows-1252 assigns to the bytes 0x80-0x9F;
// the rest of the high range is identical to ISO-8859-1 and needs no table.
// The five undefined positions decode to their C1 control code, which is what
// the encoding standard specifies.
var cp1252High = [32]rune{
	0x20AC, 0x0081, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021,
	0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0x008D, 0x017D, 0x008F,
	0x0090, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014,
	0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0x009D, 0x017E, 0x0178,
}

// windows1252Reader transcodes a single byte stream to UTF-8 in chunks, so a
// large source is never held in memory twice.
type windows1252Reader struct {
	src     io.Reader
	decoded []byte
	raw     [4096]byte
}

func (w *windows1252Reader) Read(p []byte) (int, error) {
	if len(w.decoded) == 0 {
		n, err := w.src.Read(w.raw[:])
		if n == 0 {
			return 0, err
		}
		w.decoded = w.decoded[:0]
		for _, b := range w.raw[:n] {
			if b < utf8.RuneSelf {
				w.decoded = append(w.decoded, b)
				continue
			}
			w.decoded = utf8.AppendRune(w.decoded, cp1252Rune(b))
		}
	}
	n := copy(p, w.decoded)
	w.decoded = w.decoded[n:]
	return n, nil
}

func cp1252Rune(b byte) rune {
	if b < 0xA0 {
		return cp1252High[b-0x80]
	}
	return rune(b)
}
