package storage_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/afa/blueprint/backend/internal/infrastructure/storage"
)

// startFakeClamd answers one INSTREAM exchange with reply and records the
// payload clamd would have scanned.
func startFakeClamd(t *testing.T, reply string) (addr string, payload func() []byte) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	var (
		mu   sync.Mutex
		seen []byte
	)
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		r := bufio.NewReader(conn)
		cmd := make([]byte, len("zINSTREAM\x00"))
		if _, err := io.ReadFull(r, cmd); err != nil {
			return
		}
		for {
			var size [4]byte
			if _, err := io.ReadFull(r, size[:]); err != nil {
				return
			}
			n := binary.BigEndian.Uint32(size[:])
			if n == 0 {
				break
			}
			chunk := make([]byte, n)
			if _, err := io.ReadFull(r, chunk); err != nil {
				return
			}
			mu.Lock()
			seen = append(seen, chunk...)
			mu.Unlock()
		}
		_, _ = conn.Write([]byte(reply))
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		<-done
	})
	return ln.Addr().String(), func() []byte {
		mu.Lock()
		defer mu.Unlock()
		return bytes.Clone(seen)
	}
}

func TestClamAVScanner_FlagsKnownSignature(t *testing.T) {
	addr, payload := startFakeClamd(t, "stream: Eicar-Test-Signature FOUND\x00")
	// Larger than one INSTREAM frame, so the framing is exercised too.
	body := bytes.Repeat([]byte("EICAR-STANDARD-ANTIVIRUS-TEST-FILE"), 4096)

	err := storage.NewScanner(storage.ScanConfig{Addr: addr, Timeout: 5 * time.Second}).
		Scan(context.Background(), bytes.NewReader(body))

	if !errors.Is(err, storage.ErrMalware) {
		t.Fatalf("flagged payload: got %v, want ErrMalware", err)
	}
	if got := payload(); !bytes.Equal(got, body) {
		t.Errorf("clamd received %d bytes, want %d", len(got), len(body))
	}
}

func TestClamAVScanner_AcceptsCleanObject(t *testing.T) {
	addr, _ := startFakeClamd(t, "stream: OK\x00")

	err := storage.NewScanner(storage.ScanConfig{Addr: addr, Timeout: 5 * time.Second}).
		Scan(context.Background(), bytes.NewReader([]byte("clean bytes")))

	if err != nil {
		t.Fatalf("clean payload: got %v, want nil", err)
	}
}

// A daemon error is not a clean verdict: the upload must not be committed on a
// failed scan.
func TestClamAVScanner_ScannerFailureIsNotClean(t *testing.T) {
	addr, _ := startFakeClamd(t, "INSTREAM size limit exceeded. ERROR\x00")

	err := storage.NewScanner(storage.ScanConfig{Addr: addr, Timeout: 5 * time.Second}).
		Scan(context.Background(), bytes.NewReader([]byte("bytes")))

	if err == nil {
		t.Fatal("scanner failure reported as clean")
	}
	if storage.IsMalware(err) {
		t.Errorf("scanner failure reported as malware: %v", err)
	}
}

// No address configured (dev/test) means no daemon to talk to and no failure:
// the scanner is a no-op, not a skipped check.
func TestNewScanner_WithoutAddrIsNoOp(t *testing.T) {
	err := storage.NewScanner(storage.ScanConfig{}).
		Scan(context.Background(), bytes.NewReader([]byte("anything")))

	if err != nil {
		t.Fatalf("disabled scanner: got %v, want nil", err)
	}
}
