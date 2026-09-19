package etl

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

// latin1 encodes a string the way a legacy export does: every rune below 0x100
// becomes its single byte. Fixtures written this way are genuinely invalid
// UTF-8 once they carry an accent.
func latin1(t *testing.T, text string) []byte {
	t.Helper()
	out := make([]byte, 0, len(text))
	for _, r := range text {
		if r > 0xFF {
			t.Fatalf("rune %q is not representable in latin-1", r)
		}
		out = append(out, byte(r))
	}
	return out
}

func detect(t *testing.T, data []byte) (Encoding, error) {
	t.Helper()
	return DetectEncoding(bufio.NewReader(bytes.NewReader(data)))
}

func TestDetectEncoding(t *testing.T) {
	tests := []struct {
		name string
		data []byte
		want Encoding
	}{
		{"ascii", []byte("id,nome\n1,Ana\n"), UTF8},
		{"utf8 accented", []byte("id,nome\n1,João\n"), UTF8},
		{"utf8 with bom", append([]byte{0xEF, 0xBB, 0xBF}, []byte("id,nome\n")...), UTF8BOM},
		{"latin1 accented", latin1(t, "id,nome\n1,João\n"), Windows1252},
		{"windows1252 quote", []byte{0x93, 'h', 'i', 0x94}, Windows1252},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := detect(t, tc.data)
			if err != nil {
				t.Fatalf("DetectEncoding: %v", err)
			}
			if got != tc.want {
				t.Errorf("encoding = %q, want %q", got, tc.want)
			}
		})
	}
}

// A UTF-8 rune split by the probe boundary must not turn the whole file into
// a Windows-1252 read: the detector validates the probe without its partial
// tail.
func TestDetectEncodingIgnoresProbeBoundary(t *testing.T) {
	data := append(bytes.Repeat([]byte{'a'}, probeSize-1), []byte("é")...)
	got, err := detect(t, data)
	if err != nil {
		t.Fatalf("DetectEncoding: %v", err)
	}
	if got != UTF8 {
		t.Errorf("encoding = %q, want %q", got, UTF8)
	}
}

func TestDetectEncodingRejectsUTF16(t *testing.T) {
	_, err := detect(t, []byte{0xFF, 0xFE, 'a', 0x00})
	if !errors.Is(err, ErrUnsupportedEncoding) {
		t.Fatalf("error = %v, want ErrUnsupportedEncoding", err)
	}
}

func TestDecode(t *testing.T) {
	tests := []struct {
		name     string
		encoding Encoding
		data     []byte
		want     string
	}{
		{"windows1252 accents", Windows1252, latin1(t, "João Gonçalves, Conceição, José Ávila"), "João Gonçalves, Conceição, José Ávila"},
		{"windows1252 high range", Windows1252, []byte{0x93, 'x', 0x94, 0x80, 0xE7}, "“x”€ç"},
		{"utf8 passes through", UTF8, []byte("João"), "João"},
		{"utf8 bom is stripped", UTF8BOM, append([]byte{0xEF, 0xBB, 0xBF}, []byte("id,nome")...), "id,nome"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reader := bufio.NewReader(bytes.NewReader(tc.data))
			got, err := io.ReadAll(Decode(reader, tc.encoding))
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			if string(got) != tc.want {
				t.Errorf("decoded %q, want %q", got, tc.want)
			}
		})
	}
}

// Windows-1252 accepts every byte, so the decoder can never reject a source;
// it must also keep the source's line structure intact for the CSV reader.
func TestDecodeWindows1252PreservesLines(t *testing.T) {
	reader := bufio.NewReader(bytes.NewReader(latin1(t, "id,nome\n1,João\n2,Ana\n")))
	got, err := io.ReadAll(Decode(reader, Windows1252))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if lines := strings.Count(string(got), "\n"); lines != 3 {
		t.Errorf("decoded %d lines, want 3 (%q)", lines, got)
	}
}
