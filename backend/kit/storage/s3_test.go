package storage

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

// TestS3ClientsAreSeparate pins FEAT-028's requirement that the internal API
// client and the presign client are distinct objects.
func TestS3ClientsAreSeparate(t *testing.T) {
	s, err := NewS3Store(S3Config{
		Bucket:          "bucket",
		Region:          "us-east-1",
		AccessKeyID:     "AKID",
		SecretAccessKey: "SECRET",
		Endpoint:        "http://127.0.0.1:9000",
		UsePathStyle:    true,
	})
	if err != nil {
		t.Fatalf("NewS3Store: %v", err)
	}
	internal, presign := s.InternalClient(), s.PresignClient()
	if internal == nil || presign == nil {
		t.Fatalf("clients must be non-nil: internal=%v presign=%v", internal, presign)
	}
	if any(internal) == any(presign) {
		t.Fatalf("internal and presign clients are the same object")
	}
}

// TestPresignQueryIsDeterministicAndSigned checks the SigV4 query signer
// without a network round trip: same inputs, same signature; the request
// carries every required X-Amz-* parameter.
func TestPresignQueryIsDeterministicAndSigned(t *testing.T) {
	u, err := url.Parse("http://127.0.0.1:9000/bucket/public/ab/deadbeef")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	at := time.Unix(1_700_000_000, 0).UTC()
	first := presignQuery("PUT", u, "AKID", "SECRET", "us-east-1", 15*time.Minute, at)
	second := presignQuery("PUT", u, "AKID", "SECRET", "us-east-1", 15*time.Minute, at)
	if first != second {
		t.Fatalf("presign not deterministic:\n%s\n%s", first, second)
	}
	for _, want := range []string{
		"X-Amz-Algorithm=AWS4-HMAC-SHA256",
		"X-Amz-Credential=AKID%2F",
		"X-Amz-Expires=900",
		"X-Amz-SignedHeaders=host",
		"X-Amz-Signature=",
	} {
		if !strings.Contains(first, want) {
			t.Fatalf("presigned query missing %q: %s", want, first)
		}
	}
}

func TestS3ConfigRequiresBucketAndCredentials(t *testing.T) {
	if _, err := NewS3Store(S3Config{AccessKeyID: "a", SecretAccessKey: "b"}); !IsInvalidInput(err) {
		t.Fatalf("missing bucket = %v, want ErrInvalidInput", err)
	}
	if _, err := NewS3Store(S3Config{Bucket: "b"}); !IsInvalidInput(err) {
		t.Fatalf("missing credentials = %v, want ErrInvalidInput", err)
	}
}
