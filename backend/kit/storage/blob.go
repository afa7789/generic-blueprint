package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"regexp"
	"strings"
	"time"
)

const (
	defaultPublicPrefix     = "public"
	defaultQuarantinePrefix = "quarantine"
	defaultIncomingPrefix   = "incoming"
	defaultBlobTTL          = 15 * time.Minute
	// defaultMaxUploadSize is the ceiling on a declared upload when
	// BlobConfig.MaxUploadSize is zero.
	defaultMaxUploadSize int64 = 32 << 20
)

// sha256HexRe matches a canonical 64-character hexadecimal SHA-256 digest.
var sha256HexRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// BlobConfig names the three key namespaces BlobStore uses and the default
// ticket lifetime. Zero values fall back to the package defaults, so the
// common case is BlobConfig{}.
type BlobConfig struct {
	// PublicPrefix holds released blobs that may be served publicly.
	PublicPrefix string
	// QuarantinePrefix holds uploaded blobs not yet served publicly.
	QuarantinePrefix string
	// IncomingPrefix holds bytes uploaded by the browser before Commit.
	IncomingPrefix string
	// PresignTTL bounds how long an upload ticket stays valid.
	PresignTTL time.Duration
	// MaxUploadSize is the largest Size Initiate accepts, in bytes. It is the
	// ceiling the presigned upload path never exceeds; zero falls back to
	// defaultMaxUploadSize.
	MaxUploadSize int64
}

func (c BlobConfig) withDefaults() BlobConfig {
	if c.PublicPrefix == "" {
		c.PublicPrefix = defaultPublicPrefix
	}
	if c.QuarantinePrefix == "" {
		c.QuarantinePrefix = defaultQuarantinePrefix
	}
	if c.IncomingPrefix == "" {
		c.IncomingPrefix = defaultIncomingPrefix
	}
	if c.PresignTTL <= 0 {
		c.PresignTTL = defaultBlobTTL
	}
	if c.MaxUploadSize <= 0 {
		c.MaxUploadSize = defaultMaxUploadSize
	}
	return c
}

// UploadRequest describes one two-phase upload. Hash is the SHA-256 the client
// computed over the bytes and is the object's identity. Size is the declared
// byte count, ContentType the declared media type: Initiate refuses a Size
// above BlobConfig.MaxUploadSize, and Commit refuses staged bytes whose size —
// or, when one was declared, whose content type — disagrees with the
// declaration. Leaving ContentType empty means "do not check the stored type".
type UploadRequest struct {
	Hash        string
	Size        int64
	ContentType string
	TTL         time.Duration
}

// uploadDeclaration is what Initiate recorded for a hash: the size and content
// type Commit must find in the staged bytes. Initiate and Commit are separate
// calls, so the declaration is persisted next to the staging key.
type uploadDeclaration struct {
	Size        int64  `json:"size"`
	ContentType string `json:"content_type,omitempty"`
}

// UploadTicket is the Initiate result: where the browser PUTs its bytes. When
// AlreadyStored is true the bytes are already present (committed or released)
// and URL is empty — the client skips the transfer.
type UploadTicket struct {
	Hash          string
	Key           string
	Method        string
	URL           string
	ExpiresAt     time.Time
	AlreadyStored bool
	Quarantined   bool
}

// Blob is a stored content-addressed artifact.
type Blob struct {
	Hash        string
	Key         string
	Size        int64
	ContentType string
	// Quarantined is true while the blob is uploaded but not yet released.
	Quarantined bool
}

// BlobStore adds the two-phase, content-addressed, immutable upload flow on top
// of any ObjectStore. Keys are derived from the SHA-256, so the same content
// always lands on the same key and never duplicates. Uploaded bytes are staged
// under IncomingPrefix, Commit moves them to QuarantinePrefix, and Release
// copies them to PublicPrefix — until then a public read is ErrNotFound.
type BlobStore struct {
	store ObjectStore
	cfg   BlobConfig
}

// NewBlobStore wraps store with the two-phase upload flow.
func NewBlobStore(store ObjectStore, cfg BlobConfig) (*BlobStore, error) {
	if store == nil {
		return nil, fmt.Errorf("storage: BlobStore needs a store: %w", ErrInvalidInput)
	}
	return &BlobStore{store: store, cfg: cfg.withDefaults()}, nil
}

// Store returns the underlying ObjectStore.
func (b *BlobStore) Store() ObjectStore { return b.store }

// IncomingKey is the staging key the browser PUTs to.
func (b *BlobStore) IncomingKey(hash string) string {
	return b.cfg.IncomingPrefix + "/" + hash
}

// QuarantineKey is where a committed-but-unreleased blob lives.
func (b *BlobStore) QuarantineKey(hash string) string {
	return b.cfg.QuarantinePrefix + "/" + hash
}

// PublicKey is where a released blob lives. Only this namespace is served.
func (b *BlobStore) PublicKey(hash string) string {
	return b.cfg.PublicPrefix + "/" + hash
}

// normalizeHash validates a SHA-256 digest and lowercases it.
func normalizeHash(hash string) (string, error) {
	h := strings.ToLower(strings.TrimSpace(hash))
	if !sha256HexRe.MatchString(h) {
		return "", fmt.Errorf("storage: %q is not a 64-char hex SHA-256: %w", hash, ErrInvalidInput)
	}
	return h, nil
}

// Initiate registers a two-phase upload and returns the presigned URL the
// browser PUTs to. Calling it again for the same hash is safe: if the bytes are
// already committed or released the ticket reports AlreadyStored, otherwise a
// fresh ticket is issued for the same staging key. Re-initiate never creates a
// second copy.
//
// The declared Size must be positive and at most BlobConfig.MaxUploadSize;
// anything else is ErrInvalidInput, so a client cannot ask for a presigned URL
// to an unbounded object. The declaration is recorded and Commit checks the
// staged bytes against it.
func (b *BlobStore) Initiate(ctx context.Context, req UploadRequest) (UploadTicket, error) {
	hash, err := normalizeHash(req.Hash)
	if err != nil {
		return UploadTicket{}, err
	}
	ticket := UploadTicket{Hash: hash, Method: string(PresignPut)}

	if _, err := b.store.Head(ctx, b.PublicKey(hash)); err == nil {
		ticket.Key = b.PublicKey(hash)
		ticket.AlreadyStored = true
		return ticket, nil
	} else if !IsNotFound(err) {
		return UploadTicket{}, err
	}
	if _, err := b.store.Head(ctx, b.QuarantineKey(hash)); err == nil {
		ticket.Key = b.QuarantineKey(hash)
		ticket.AlreadyStored = true
		ticket.Quarantined = true
		return ticket, nil
	} else if !IsNotFound(err) {
		return UploadTicket{}, err
	}
	// Only a fresh ticket needs a declaration: an already-stored hash is served
	// from what Commit already verified.
	declared, err := b.declareUpload(req)
	if err != nil {
		return UploadTicket{}, err
	}

	ttl := req.TTL
	if ttl <= 0 {
		ttl = b.cfg.PresignTTL
	}
	key := b.IncomingKey(hash)
	url, err := b.store.Presign(ctx, key, PresignPut, ttl)
	if err != nil {
		return UploadTicket{}, err
	}
	if err := b.storeDeclaration(ctx, hash, declared); err != nil {
		return UploadTicket{}, err
	}
	ticket.Key = key
	ticket.URL = url
	ticket.ExpiresAt = time.Now().Add(ttl)
	return ticket, nil
}

// declareUpload validates the advertised upload fields and returns what Commit
// must find in the staged bytes.
func (b *BlobStore) declareUpload(req UploadRequest) (uploadDeclaration, error) {
	if req.Size <= 0 {
		return uploadDeclaration{}, fmt.Errorf("storage: upload size must be positive, got %d: %w", req.Size, ErrInvalidInput)
	}
	if req.Size > b.cfg.MaxUploadSize {
		return uploadDeclaration{}, fmt.Errorf("storage: upload size %d exceeds the %d-byte ceiling: %w", req.Size, b.cfg.MaxUploadSize, ErrInvalidInput)
	}
	return uploadDeclaration{Size: req.Size, ContentType: strings.TrimSpace(req.ContentType)}, nil
}

// declarationKey is where a hash's declaration lives. It sits beside the
// staging key so it dies with the object when the collector sweeps incoming/.
func (b *BlobStore) declarationKey(hash string) string {
	return b.IncomingKey(hash) + ".decl.json"
}

func (b *BlobStore) storeDeclaration(ctx context.Context, hash string, d uploadDeclaration) error {
	body, err := json.Marshal(d)
	if err != nil {
		return fmt.Errorf("storage: encode upload declaration: %w", err)
	}
	if err := b.store.Put(ctx, b.declarationKey(hash), bytes.NewReader(body), "application/json"); err != nil {
		return fmt.Errorf("storage: record upload declaration for %s: %w", hash, err)
	}
	return nil
}

// verifyStaged refuses staged bytes that disagree with what Initiate declared.
// The ceiling is checked even without a declaration — a staging object whose
// declaration has already aged out of the collector's sweep is still refused if
// it exceeds MaxUploadSize, so no commit can land an over-ceiling object. No
// declaration means the bytes were staged server-side (Put), not through the
// presigned path, so there is nothing else to compare them against.
func (b *BlobStore) verifyStaged(ctx context.Context, hash string, staged ObjectInfo) error {
	if staged.Size > b.cfg.MaxUploadSize {
		return fmt.Errorf("storage: staged %s is %d bytes, over the %d-byte ceiling: %w", hash, staged.Size, b.cfg.MaxUploadSize, ErrInvalidInput)
	}
	declared, found, err := b.readDeclaration(ctx, hash)
	if err != nil || !found {
		return err
	}
	if staged.Size != declared.Size {
		return fmt.Errorf("storage: staged %s is %d bytes, declared %d: %w", hash, staged.Size, declared.Size, ErrInvalidInput)
	}
	if declared.ContentType != "" && !sameMediaType(staged.ContentType, declared.ContentType) {
		return fmt.Errorf("storage: staged %s is %q, declared %q: %w", hash, staged.ContentType, declared.ContentType, ErrInvalidInput)
	}
	return nil
}

func (b *BlobStore) readDeclaration(ctx context.Context, hash string) (uploadDeclaration, bool, error) {
	rc, err := b.store.Get(ctx, b.declarationKey(hash))
	if err != nil {
		if IsNotFound(err) {
			return uploadDeclaration{}, false, nil
		}
		return uploadDeclaration{}, false, err
	}
	defer func() { _ = rc.Close() }()
	var d uploadDeclaration
	if err := json.NewDecoder(rc).Decode(&d); err != nil {
		return uploadDeclaration{}, false, fmt.Errorf("storage: decode upload declaration for %s: %w", hash, err)
	}
	return d, true, nil
}

// sameMediaType compares content types case-insensitively, ignoring parameters
// such as "; charset=utf-8".
func sameMediaType(a, b string) bool { return mediaType(a) == mediaType(b) }

func mediaType(raw string) string {
	if mt, _, err := mime.ParseMediaType(raw); err == nil {
		return mt
	}
	return strings.ToLower(strings.TrimSpace(raw))
}

// Commit verifies the staged bytes exist and moves them into quarantine. It is
// idempotent by hash: committing an already-committed or already-released blob
// returns the existing Blob without writing anything, so the same hash never
// produces a second object. A hash with no staged bytes is ErrNotFound.
//
// Staged bytes that disagree with the declaration Initiate recorded — a
// different size, or a different content type where one was declared — are
// ErrInvalidInput and are left staged, so the mismatch never reaches quarantine.
func (b *BlobStore) Commit(ctx context.Context, hash string) (Blob, error) {
	h, err := normalizeHash(hash)
	if err != nil {
		return Blob{}, err
	}
	if info, err := b.store.Head(ctx, b.PublicKey(h)); err == nil {
		return blobFrom(h, info, false), nil
	} else if !IsNotFound(err) {
		return Blob{}, err
	}
	if info, err := b.store.Head(ctx, b.QuarantineKey(h)); err == nil {
		return blobFrom(h, info, true), nil
	} else if !IsNotFound(err) {
		return Blob{}, err
	}
	staged, err := b.store.Head(ctx, b.IncomingKey(h))
	if err != nil {
		if IsNotFound(err) {
			return Blob{}, fmt.Errorf("storage: commit %s: no staged upload: %w", h, ErrNotFound)
		}
		return Blob{}, err
	}
	if err := b.verifyStaged(ctx, h, staged); err != nil {
		return Blob{}, err
	}
	if err := b.copyImmutable(ctx, b.IncomingKey(h), b.QuarantineKey(h)); err != nil {
		return Blob{}, err
	}
	if err := b.store.Delete(ctx, b.IncomingKey(h)); err != nil {
		return Blob{}, err
	}
	if err := b.store.Delete(ctx, b.declarationKey(h)); err != nil {
		return Blob{}, err
	}
	info, err := b.store.Head(ctx, b.QuarantineKey(h))
	if err != nil {
		return Blob{}, err
	}
	return blobFrom(h, info, true), nil
}

// Release publishes a quarantined blob by copying it to the public prefix and
// removing the quarantined copy. It is idempotent: releasing an already-release
// blob is a no-op. A hash with neither a quarantined nor a public object is
// ErrNotFound.
func (b *BlobStore) Release(ctx context.Context, hash string) (Blob, error) {
	h, err := normalizeHash(hash)
	if err != nil {
		return Blob{}, err
	}
	if info, err := b.store.Head(ctx, b.PublicKey(h)); err == nil {
		return blobFrom(h, info, false), nil
	} else if !IsNotFound(err) {
		return Blob{}, err
	}
	if _, err := b.store.Head(ctx, b.QuarantineKey(h)); err != nil {
		if IsNotFound(err) {
			return Blob{}, fmt.Errorf("storage: release %s: not quarantined or released: %w", h, ErrNotFound)
		}
		return Blob{}, err
	}
	if err := b.copyImmutable(ctx, b.QuarantineKey(h), b.PublicKey(h)); err != nil {
		return Blob{}, err
	}
	if err := b.store.Delete(ctx, b.QuarantineKey(h)); err != nil {
		return Blob{}, err
	}
	info, err := b.store.Head(ctx, b.PublicKey(h))
	if err != nil {
		return Blob{}, err
	}
	return blobFrom(h, info, false), nil
}

// Put writes body immutably: if an object for hash already exists (quarantined
// or public) the write is skipped and the existing Blob is returned. Storing
// the same hash twice is therefore always a no-op — the bytes are never
// rewritten.
func (b *BlobStore) Put(ctx context.Context, hash string, body io.Reader, contentType string) (Blob, error) {
	h, err := normalizeHash(hash)
	if err != nil {
		return Blob{}, err
	}
	if info, err := b.store.Head(ctx, b.PublicKey(h)); err == nil {
		return blobFrom(h, info, false), nil
	} else if !IsNotFound(err) {
		return Blob{}, err
	}
	if info, err := b.store.Head(ctx, b.QuarantineKey(h)); err == nil {
		return blobFrom(h, info, true), nil
	} else if !IsNotFound(err) {
		return Blob{}, err
	}
	if err := b.store.Put(ctx, b.QuarantineKey(h), body, contentType); err != nil {
		return Blob{}, err
	}
	info, err := b.store.Head(ctx, b.QuarantineKey(h))
	if err != nil {
		return Blob{}, err
	}
	return blobFrom(h, info, true), nil
}

// PublicGet reads a released blob. While the blob is only quarantined the
// public key is absent, so this returns ErrNotFound — a quarantined object is
// not served publicly.
func (b *BlobStore) PublicGet(ctx context.Context, hash string) (io.ReadCloser, error) {
	h, err := normalizeHash(hash)
	if err != nil {
		return nil, err
	}
	return b.store.Get(ctx, b.PublicKey(h))
}

// PublicHead returns a released blob's metadata, or ErrNotFound while it is
// quarantined.
func (b *BlobStore) PublicHead(ctx context.Context, hash string) (ObjectInfo, error) {
	h, err := normalizeHash(hash)
	if err != nil {
		return ObjectInfo{}, err
	}
	return b.store.Head(ctx, b.PublicKey(h))
}

// PublicURL presigns a GET on the released blob, or ErrNotFound while it is
// quarantined.
func (b *BlobStore) PublicURL(ctx context.Context, hash string, ttl time.Duration) (string, error) {
	h, err := normalizeHash(hash)
	if err != nil {
		return "", err
	}
	if _, err := b.store.Head(ctx, b.PublicKey(h)); err != nil {
		return "", err
	}
	if ttl <= 0 {
		ttl = b.cfg.PresignTTL
	}
	return b.store.Presign(ctx, b.PublicKey(h), PresignGet, ttl)
}

// IsQuarantined reports whether hash currently has a quarantined (not yet
// released) copy.
func (b *BlobStore) IsQuarantined(ctx context.Context, hash string) (bool, error) {
	h, err := normalizeHash(hash)
	if err != nil {
		return false, err
	}
	if _, err := b.store.Head(ctx, b.QuarantineKey(h)); err != nil {
		if IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// copyImmutable streams src to dst unless dst already exists, in which case the
// content-addressed key is left untouched (immutability).
func (b *BlobStore) copyImmutable(ctx context.Context, src, dst string) error {
	if _, err := b.store.Head(ctx, dst); err == nil {
		return nil
	} else if !IsNotFound(err) {
		return err
	}
	info, err := b.store.Head(ctx, src)
	if err != nil {
		return err
	}
	rc, err := b.store.Get(ctx, src)
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	return b.store.Put(ctx, dst, rc, info.ContentType)
}

func blobFrom(hash string, info ObjectInfo, quarantined bool) Blob {
	return Blob{
		Hash:        hash,
		Key:         info.Key,
		Size:        info.Size,
		ContentType: info.ContentType,
		Quarantined: quarantined,
	}
}

// HexSHA256 hashes bytes to the lowercase hex digest the two-phase flow keys
// on. Clients hash before uploading; the server never has to see the bytes.
func HexSHA256(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
