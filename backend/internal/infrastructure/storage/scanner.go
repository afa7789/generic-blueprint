package storage

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

// ErrMalware is returned by a Scanner when it identifies the object as
// malicious. Callers must treat it as a refusal, not as a transient failure.
var ErrMalware = errors.New("storage: malware detected")

// IsMalware reports whether err is, or wraps, ErrMalware.
func IsMalware(err error) bool { return errors.Is(err, ErrMalware) }

// DefaultScanTimeout bounds one scan exchange with the scanner daemon.
const DefaultScanTimeout = 30 * time.Second

// clamAVChunkSize is the payload carried by one INSTREAM frame. clamd caps a
// stream at StreamMaxLength (25 MiB by default), so the frame size only trades
// syscalls for memory; 32 KiB keeps the buffer trivial.
const clamAVChunkSize = 32 * 1024

// ScanConfig configures the malware scanner (FEAT-017). An empty Addr disables
// scanning, which is what development and tests want: no ClamAV daemon, no
// failure, every upload accepted.
type ScanConfig struct {
	// Addr is the clamd TCP address, e.g. "localhost:3310" (CLAMAV_ADDR).
	Addr string
	// Timeout bounds the whole scan exchange; zero selects DefaultScanTimeout.
	Timeout time.Duration
}

// NewScanner returns the scanner cfg asks for: ClamAV over TCP when an address
// is configured, NoOpScanner otherwise.
func NewScanner(cfg ScanConfig) Scanner {
	addr := strings.TrimSpace(cfg.Addr)
	if addr == "" {
		return NoOpScanner{}
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultScanTimeout
	}
	return &ClamAVScanner{addr: addr, timeout: timeout}
}

// Scanner inspects the bytes of an uploaded object before the upload is
// committed. Scan returns nil for a clean object, an error wrapping ErrMalware
// for a rejected one, and any other error when the scanner itself failed —
// a failure is never silently read as "clean".
type Scanner interface {
	Scan(ctx context.Context, r io.Reader) error
}

// NoOpScanner accepts every object. It is the scanner used when none is
// configured, so the upload path stays uniform: it always runs a scanner, and
// that scanner is a no-op.
type NoOpScanner struct{}

// Scan always reports the object as clean.
func (NoOpScanner) Scan(context.Context, io.Reader) error { return nil }

// ClamAVScanner scans through clamd's INSTREAM command over TCP: the daemon
// stays a sidecar, the API binary never links libclamav. Build it with
// NewScanner.
type ClamAVScanner struct {
	addr    string
	timeout time.Duration
}

// Scan streams r to clamd and returns nil when clamd reports OK, an error
// wrapping ErrMalware when it reports FOUND, and an error otherwise.
func (s *ClamAVScanner) Scan(ctx context.Context, r io.Reader) error {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", s.addr)
	if err != nil {
		return fmt.Errorf("clamav: dial %s: %w", s.addr, err)
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(s.timeout)); err != nil {
		return fmt.Errorf("clamav: set deadline: %w", err)
	}
	if _, err := conn.Write([]byte("zINSTREAM\x00")); err != nil {
		return fmt.Errorf("clamav: start INSTREAM: %w", err)
	}
	if err := streamToClamAV(conn, r); err != nil {
		return err
	}
	reply, err := bufio.NewReader(conn).ReadString(0)
	if err != nil {
		return fmt.Errorf("clamav: read verdict: %w", err)
	}
	return clamAVVerdict(strings.Trim(reply, "\x00\r\n"))
}

// streamToClamAV writes r as INSTREAM frames (4-byte big-endian length + bytes)
// terminated by a zero-length frame.
func streamToClamAV(conn net.Conn, r io.Reader) error {
	buf := make([]byte, clamAVChunkSize)
	var size [4]byte
	for {
		n, readErr := r.Read(buf)
		if n > 0 {
			binary.BigEndian.PutUint32(size[:], uint32(n))
			if _, err := conn.Write(size[:]); err != nil {
				return fmt.Errorf("clamav: send frame size: %w", err)
			}
			if _, err := conn.Write(buf[:n]); err != nil {
				return fmt.Errorf("clamav: send frame: %w", err)
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return fmt.Errorf("clamav: read upload: %w", readErr)
		}
	}
	binary.BigEndian.PutUint32(size[:], 0)
	if _, err := conn.Write(size[:]); err != nil {
		return fmt.Errorf("clamav: end INSTREAM: %w", err)
	}
	return nil
}

// clamAVVerdict maps a clamd reply to the Scan contract. "stream: OK" is
// clean; "stream: <signature> FOUND" is malware; anything else (ERROR, a size
// limit, a protocol surprise) is a scanner failure the caller must not read as
// clean.
func clamAVVerdict(reply string) error {
	switch {
	case strings.HasSuffix(reply, "OK"):
		return nil
	case strings.HasSuffix(reply, "FOUND"):
		return fmt.Errorf("clamav: %s: %w", strings.TrimPrefix(reply, "stream: "), ErrMalware)
	default:
		return fmt.Errorf("clamav: unexpected verdict %q", reply)
	}
}
