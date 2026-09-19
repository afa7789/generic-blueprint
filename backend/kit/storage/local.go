package storage

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// LocalConfig configures a filesystem-backed store.
type LocalConfig struct {
	// Root is the directory objects are written under. Required.
	Root string
	// BaseURL is the absolute URL prefix Handler is mounted at, e.g.
	// "http://127.0.0.1:8080/static". When empty, Presign returns a
	// root-relative path and the caller supplies the host.
	BaseURL string
	// SigningKey authenticates presigned PUT URLs. Required for presigned
	// uploads; when empty, Presign(PresignPut) fails with ErrInvalidInput.
	SigningKey []byte
	// PresignTTL bounds how long a presigned PUT URL is valid.
	PresignTTL time.Duration
	// MaxUploadBytes caps the body Handler accepts on a presigned PUT, so a
	// signed URL can never write an unbounded file. Zero falls back to
	// defaultMaxUploadSize. It should not be smaller than the ceiling BlobStore
	// advertises (BlobConfig.MaxUploadSize) or a legitimate upload would be
	// refused here after the ticket was issued.
	MaxUploadBytes int64
}

// LocalStore is an ObjectStore over a filesystem root. Writes are atomic
// (write-to-tmp + rename) and directory traversal is rejected. Presigned URLs
// point at Handler, which serves reads and performs authenticated writes.
type LocalStore struct {
	root       string
	baseURL    string
	signingKey []byte
	ttl        time.Duration
	maxUpload  int64
}

// NewLocalStore constructs a filesystem store rooted at cfg.Root.
func NewLocalStore(cfg LocalConfig) (*LocalStore, error) {
	if strings.TrimSpace(cfg.Root) == "" {
		return nil, fmt.Errorf("storage: LocalConfig.Root is required: %w", ErrInvalidInput)
	}
	if cfg.PresignTTL <= 0 {
		cfg.PresignTTL = defaultBlobTTL
	}
	if cfg.MaxUploadBytes <= 0 {
		cfg.MaxUploadBytes = defaultMaxUploadSize
	}
	return &LocalStore{
		root:       cfg.Root,
		baseURL:    strings.TrimRight(cfg.BaseURL, "/"),
		signingKey: cfg.SigningKey,
		ttl:        cfg.PresignTTL,
		maxUpload:  cfg.MaxUploadBytes,
	}, nil
}

// Root returns the filesystem root this store writes to.
func (l *LocalStore) Root() string { return l.root }

// Handler serves reads and authenticated writes for this store. Mount it at
// cfg.BaseURL. GET/HEAD return object bytes (404 when absent); PUT requires a
// valid signature from Presign(PresignPut). The handler strips cfg.BaseURL's
// path from the request, so a presigned URL like "/static/<key>" maps to the
// object key "<key>" rather than "<mount>/<key>".
func (l *LocalStore) Handler() http.Handler {
	return &localHandler{store: l, prefix: l.urlPathPrefix()}
}

// urlPathPrefix is cfg.BaseURL's path component, empty when BaseURL is empty or
// has no path.
func (l *LocalStore) urlPathPrefix() string {
	if l.baseURL == "" {
		return ""
	}
	u, err := url.Parse(l.baseURL)
	if err != nil {
		return ""
	}
	return strings.TrimRight(u.Path, "/")
}

// metaDir is the reserved directory under Root that holds per-object metadata —
// today, the content type Put was handed. It lives under Root so it travels
// with the data, and List never returns anything inside it.
const metaDir = ".meta"

// contentTypePath is where key's recorded content type lives.
func (l *LocalStore) contentTypePath(key string) string {
	return filepath.Join(l.root, metaDir, filepath.FromSlash(key))
}

// recordContentType persists the type Put was handed, or clears it when empty.
// The local filesystem has nowhere else to keep it, and deriving the type from
// the key's extension instead loses the caller's — which is what Head reports
// and what the S3 backend preserves.
func (l *LocalStore) recordContentType(key, contentType string) error {
	path := l.contentTypePath(key)
	if contentType == "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("storage: clear content type: %w", err)
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("storage: mkdir content type: %w", err)
	}
	if err := os.WriteFile(path, []byte(contentType), 0o644); err != nil {
		return fmt.Errorf("storage: write content type: %w", err)
	}
	return nil
}

// storedContentType reads the type Put recorded for key.
func (l *LocalStore) storedContentType(key string) (string, bool) {
	raw, err := os.ReadFile(l.contentTypePath(key))
	if err != nil {
		return "", false
	}
	ct := strings.TrimSpace(string(raw))
	return ct, ct != ""
}

func (l *LocalStore) resolve(key string) (string, error) {
	if err := validateLocalKey(key); err != nil {
		return "", err
	}
	return filepath.Join(l.root, filepath.FromSlash(key)), nil
}

// validateLocalKey rejects empty keys, absolute paths, traversal segments and
// the reserved metadata namespace.
func validateLocalKey(key string) error {
	if key == "" {
		return fmt.Errorf("storage: empty key: %w", ErrInvalidInput)
	}
	if filepath.IsAbs(key) {
		return fmt.Errorf("storage: absolute key %q: %w", key, ErrInvalidInput)
	}
	slashed := strings.ReplaceAll(key, "\\", "/")
	if strings.SplitN(slashed, "/", 2)[0] == metaDir {
		return fmt.Errorf("storage: %q is reserved for object metadata: %w", key, ErrInvalidInput)
	}
	for _, seg := range strings.Split(slashed, "/") {
		if seg == ".." {
			return fmt.Errorf("storage: traversal key %q: %w", key, ErrInvalidInput)
		}
	}
	cleaned := filepath.ToSlash(filepath.Clean(key))
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return fmt.Errorf("storage: traversal key %q: %w", key, ErrInvalidInput)
	}
	return nil
}

// Put writes body under key via write-to-tmp + rename. Parent directories are
// created on demand. contentType is recorded next to the object and reported by
// Head, so the local backend preserves the caller's type exactly as S3 does.
func (l *LocalStore) Put(ctx context.Context, key string, body io.Reader, contentType string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dst, err := l.resolve(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return fmt.Errorf("storage: mkdir: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".put-*.tmp")
	if err != nil {
		return fmt.Errorf("storage: create tmp: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := io.Copy(tmp, body); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("storage: copy body: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("storage: fsync: %w", err)
	}
	// CreateTemp is 0o600; the static server runs under another user and needs
	// the bytes to be world-readable.
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("storage: chmod: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("storage: close tmp: %w", err)
	}
	if err := os.Rename(tmpName, dst); err != nil {
		cleanup()
		return fmt.Errorf("storage: rename: %w", err)
	}
	return l.recordContentType(key, contentType)
}

// Get opens key for reading, or ErrNotFound.
func (l *LocalStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p, err := l.resolve(key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("storage: get %q: %w", key, ErrNotFound)
		}
		return nil, fmt.Errorf("storage: open: %w", err)
	}
	return f, nil
}

// Head returns key's metadata, or ErrNotFound.
func (l *LocalStore) Head(ctx context.Context, key string) (ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return ObjectInfo{}, err
	}
	p, err := l.resolve(key)
	if err != nil {
		return ObjectInfo{}, err
	}
	st, err := os.Stat(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ObjectInfo{}, fmt.Errorf("storage: head %q: %w", key, ErrNotFound)
		}
		return ObjectInfo{}, fmt.Errorf("storage: stat: %w", err)
	}
	if !st.Mode().IsRegular() {
		return ObjectInfo{}, fmt.Errorf("storage: head %q: not a regular file: %w", key, ErrNotFound)
	}
	contentType, ok := l.storedContentType(key)
	if !ok {
		contentType = contentTypeForKey(key)
	}
	return ObjectInfo{
		Key:         filepath.ToSlash(key),
		Size:        st.Size(),
		ContentType: contentType,
		ModTime:     st.ModTime(),
	}, nil
}

// List returns every object under prefix, sorted by key.
func (l *LocalStore) List(ctx context.Context, prefix string) ([]ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var out []ObjectInfo
	metaRoot := filepath.Join(l.root, metaDir)
	walkErr := filepath.WalkDir(l.root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			if path == metaRoot {
				return fs.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(l.root, path)
		if err != nil {
			return err
		}
		key := filepath.ToSlash(rel)
		if !strings.HasPrefix(key, prefix) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		ct, ok := l.storedContentType(key)
		if !ok {
			ct = contentTypeForKey(key)
		}
		out = append(out, ObjectInfo{
			Key:         key,
			Size:        info.Size(),
			ContentType: ct,
			ModTime:     info.ModTime(),
		})
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("storage: list: %w", walkErr)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

// Delete removes key. A missing key is not an error.
func (l *LocalStore) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p, err := l.resolve(key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("storage: delete: %w", err)
	}
	if err := os.Remove(l.contentTypePath(key)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("storage: delete content type: %w", err)
	}
	return nil
}

// Presign returns a URL for op on key. GET yields the object's public URL;
// PUT yields a signed upload URL valid until the expiry in the query string.
func (l *LocalStore) Presign(_ context.Context, key string, op PresignOp, ttl time.Duration) (string, error) {
	if err := validateLocalKey(key); err != nil {
		return "", err
	}
	url := l.baseURL + "/" + filepath.ToSlash(key)
	switch op {
	case PresignGet:
		return url, nil
	case PresignPut:
		if len(l.signingKey) == 0 {
			return "", fmt.Errorf("storage: presigned PUT needs LocalConfig.SigningKey: %w", ErrInvalidInput)
		}
		if ttl <= 0 {
			ttl = l.ttl
		}
		exp := time.Now().Add(ttl).Unix()
		return url + "?exp=" + strconv.FormatInt(exp, 10) + "&sig=" + l.sign(key, exp), nil
	default:
		return "", fmt.Errorf("storage: unsupported presign op %q: %w", op, ErrInvalidInput)
	}
}

// sign authenticates a presigned PUT: HMAC-SHA256 over "PUT\n<key>\n<exp>".
func (l *LocalStore) sign(key string, exp int64) string {
	mac := hmac.New(sha256.New, l.signingKey)
	// hash.Hash.Write never returns an error; same idiom as hmacSHA256 in sigv4.go.
	mac.Write([]byte("PUT\n" + key + "\n" + strconv.FormatInt(exp, 10)))
	return hex.EncodeToString(mac.Sum(nil))
}

func contentTypeForKey(key string) string {
	if ct := mime.TypeByExtension(filepath.Ext(key)); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

// localHandler serves GET/HEAD reads and signed PUT writes.
type localHandler struct {
	store  *LocalStore
	prefix string
}

func (h *localHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if h.prefix != "" {
		path = strings.TrimPrefix(path, h.prefix)
	}
	key := strings.TrimPrefix(path, "/")
	switch r.Method {
	case http.MethodPut:
		h.put(w, r, key)
	case http.MethodGet, http.MethodHead:
		h.serve(w, r, key)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (h *localHandler) serve(w http.ResponseWriter, r *http.Request, key string) {
	rc, err := h.store.Get(r.Context(), key)
	if err != nil {
		if IsNotFound(err) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	defer func() { _ = rc.Close() }()
	info, err := h.store.Head(r.Context(), key)
	if err != nil {
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", info.ContentType)
	rs, ok := rc.(io.ReadSeeker)
	if !ok {
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	http.ServeContent(w, r, filepath.Base(key), info.ModTime, rs)
}

func (h *localHandler) put(w http.ResponseWriter, r *http.Request, key string) {
	if err := validateLocalKey(key); err != nil {
		http.Error(w, "invalid key", http.StatusBadRequest)
		return
	}
	if len(h.store.signingKey) == 0 {
		http.Error(w, "uploads disabled", http.StatusForbidden)
		return
	}
	exp, err := strconv.ParseInt(r.URL.Query().Get("exp"), 10, 64)
	if err != nil || time.Now().Unix() > exp {
		http.Error(w, "expired or missing signature", http.StatusForbidden)
		return
	}
	if !hmac.Equal([]byte(r.URL.Query().Get("sig")), []byte(h.store.sign(key, exp))) {
		http.Error(w, "invalid signature", http.StatusForbidden)
		return
	}
	// A signed URL authorises one object, not an unbounded write: MaxBytesReader
	// aborts the body once the ceiling is crossed, so a lake of bytes never
	// reaches the filesystem.
	body := http.MaxBytesReader(w, r.Body, h.store.maxUpload)
	if err := h.store.Put(r.Context(), key, body, r.Header.Get("Content-Type")); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "upload too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
