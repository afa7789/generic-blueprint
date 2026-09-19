package storage

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// S3Config configures an S3-compatible store (AWS S3, Cloudflare R2, MinIO).
type S3Config struct {
	Bucket          string
	Region          string
	AccessKeyID     string
	SecretAccessKey string
	// Endpoint is the base URL for non-AWS providers, e.g.
	// "http://127.0.0.1:9000". Empty means AWS S3 in Region.
	Endpoint     string
	UsePathStyle bool
	PresignTTL   time.Duration
	// HTTPClient is optional; a 60s-timeout client is used when nil.
	HTTPClient *http.Client
}

// S3Store is an ObjectStore over an S3-compatible bucket.
//
// It deliberately holds two distinct clients: InternalClient signs each API
// call with an Authorization header, while PresignClient produces query-signed
// URLs handed to browsers. They share credentials but never the same object.
type S3Store struct {
	bucket    string
	region    string
	accessKey string
	secretKey string
	endpoint  *url.URL
	pathStyle bool
	http      *http.Client
	ttl       time.Duration

	internal  *s3HTTPClient
	presigner *s3Presigner
}

// s3HTTPClient is the internal API client: credentials never leave this binary.
type s3HTTPClient struct{ store *S3Store }

// s3Presigner is the presign client: it only mints URLs for external callers.
type s3Presigner struct{ store *S3Store }

// NewS3Store constructs an S3-compatible store from explicit config.
func NewS3Store(cfg S3Config) (*S3Store, error) {
	if strings.TrimSpace(cfg.Bucket) == "" {
		return nil, fmt.Errorf("storage: S3Config.Bucket is required: %w", ErrInvalidInput)
	}
	if cfg.AccessKeyID == "" || cfg.SecretAccessKey == "" {
		return nil, fmt.Errorf("storage: S3 credentials are required: %w", ErrInvalidInput)
	}
	if cfg.Region == "" {
		cfg.Region = "us-east-1"
	}
	endpoint, err := parseEndpoint(cfg)
	if err != nil {
		return nil, err
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	if cfg.PresignTTL <= 0 {
		cfg.PresignTTL = defaultBlobTTL
	}
	s := &S3Store{
		bucket:    cfg.Bucket,
		region:    cfg.Region,
		accessKey: cfg.AccessKeyID,
		secretKey: cfg.SecretAccessKey,
		endpoint:  endpoint,
		pathStyle: cfg.UsePathStyle,
		http:      client,
		ttl:       cfg.PresignTTL,
	}
	s.internal = &s3HTTPClient{store: s}
	s.presigner = &s3Presigner{store: s}
	return s, nil
}

func parseEndpoint(cfg S3Config) (*url.URL, error) {
	raw := strings.TrimSpace(cfg.Endpoint)
	if raw == "" {
		raw = "https://s3." + cfg.Region + ".amazonaws.com"
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("storage: invalid S3 endpoint %q: %w", cfg.Endpoint, ErrInvalidInput)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("storage: S3 endpoint %q has no host: %w", cfg.Endpoint, ErrInvalidInput)
	}
	return u, nil
}

// InternalClient returns the header-signing API client.
func (s *S3Store) InternalClient() *s3HTTPClient { return s.internal }

// PresignClient returns the query-signing client.
func (s *S3Store) PresignClient() *s3Presigner { return s.presigner }

// Bucket returns the configured bucket name.
func (s *S3Store) Bucket() string { return s.bucket }

// objectURL builds the URL for key. An empty key addresses the bucket root
// (bucket-level operations such as CreateBucket and List).
func (s *S3Store) objectURL(key string, query url.Values) *url.URL {
	u := *s.endpoint
	if s.pathStyle {
		u.Path = "/" + s.bucket + "/" + key
	} else {
		u.Host = s.bucket + "." + s.endpoint.Host
		u.Path = "/" + key
	}
	if len(query) > 0 {
		u.RawQuery = canonicalQuery(query)
	}
	return &u
}

// Execute signs and sends one API request.
func (c *s3HTTPClient) Execute(ctx context.Context, method string, key string, query url.Values, body io.Reader, contentType string, contentLength int64) (*http.Response, error) {
	s := c.store
	u := s.objectURL(key, query)
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, fmt.Errorf("storage: build s3 request: %w", err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if contentLength >= 0 {
		req.ContentLength = contentLength
	}
	payloadHash := emptyPayloadHash
	if contentLength > 0 {
		payloadHash = unsignedPayload
	}
	signRequest(req, payloadHash, s.accessKey, s.secretKey, s.region, time.Now())
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("storage: s3 %s %s: %w", method, key, err)
	}
	return resp, nil
}

// Download presigns a GET URL for key.
func (p *s3Presigner) Download(key string, ttl time.Duration) (string, error) {
	return p.sign(PresignGet, key, ttl)
}

// Upload presigns a PUT URL for key.
func (p *s3Presigner) Upload(key string, ttl time.Duration) (string, error) {
	return p.sign(PresignPut, key, ttl)
}

func (p *s3Presigner) sign(op PresignOp, key string, ttl time.Duration) (string, error) {
	s := p.store
	if err := validateS3Key(key); err != nil {
		return "", err
	}
	if ttl <= 0 {
		ttl = s.ttl
	}
	u := s.objectURL(key, nil)
	u.RawQuery = presignQuery(string(op), u, s.accessKey, s.secretKey, s.region, ttl, time.Now())
	return u.String(), nil
}

func validateS3Key(key string) error {
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("storage: empty key: %w", ErrInvalidInput)
	}
	return nil
}

// EnsureBucket creates the bucket if it does not exist. Idempotent.
func (s *S3Store) EnsureBucket(ctx context.Context) error {
	resp, err := s.internal.Execute(ctx, http.MethodPut, "", nil, nil, "", 0)
	if err != nil {
		return err
	}
	defer drain(resp)
	switch resp.StatusCode {
	case http.StatusOK, http.StatusNoContent, http.StatusConflict:
		return nil
	default:
		return s3Error(resp)
	}
}

// Put writes body under key.
func (s *S3Store) Put(ctx context.Context, key string, body io.Reader, contentType string) error {
	if err := validateS3Key(key); err != nil {
		return err
	}
	data, err := io.ReadAll(body)
	if err != nil {
		return fmt.Errorf("storage: read body: %w", err)
	}
	resp, err := s.internal.Execute(ctx, http.MethodPut, key, nil, bytes.NewReader(data), contentType, int64(len(data)))
	if err != nil {
		return err
	}
	defer drain(resp)
	if resp.StatusCode/100 != 2 {
		return s3Error(resp)
	}
	return nil
}

// Get streams key's bytes, or ErrNotFound.
func (s *S3Store) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := validateS3Key(key); err != nil {
		return nil, err
	}
	resp, err := s.internal.Execute(ctx, http.MethodGet, key, nil, nil, "", 0)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		drain(resp)
		return nil, fmt.Errorf("storage: get %q: %w", key, ErrNotFound)
	}
	if resp.StatusCode/100 != 2 {
		defer drain(resp)
		return nil, s3Error(resp)
	}
	return resp.Body, nil
}

// Head returns key's metadata, or ErrNotFound.
func (s *S3Store) Head(ctx context.Context, key string) (ObjectInfo, error) {
	if err := validateS3Key(key); err != nil {
		return ObjectInfo{}, err
	}
	resp, err := s.internal.Execute(ctx, http.MethodHead, key, nil, nil, "", 0)
	if err != nil {
		return ObjectInfo{}, err
	}
	defer drain(resp)
	if resp.StatusCode == http.StatusNotFound {
		return ObjectInfo{}, fmt.Errorf("storage: head %q: %w", key, ErrNotFound)
	}
	if resp.StatusCode/100 != 2 {
		return ObjectInfo{}, s3Error(resp)
	}
	info := ObjectInfo{
		Key:         key,
		ContentType: resp.Header.Get("Content-Type"),
		ETag:        strings.Trim(resp.Header.Get("ETag"), `"`),
	}
	if resp.ContentLength >= 0 {
		info.Size = resp.ContentLength
	}
	if lm := resp.Header.Get("Last-Modified"); lm != "" {
		if t, err := http.ParseTime(lm); err == nil {
			info.ModTime = t
		}
	}
	return info, nil
}

// Delete removes key. A missing key is not an error.
func (s *S3Store) Delete(ctx context.Context, key string) error {
	if err := validateS3Key(key); err != nil {
		return err
	}
	resp, err := s.internal.Execute(ctx, http.MethodDelete, key, nil, nil, "", 0)
	if err != nil {
		return err
	}
	defer drain(resp)
	if resp.StatusCode/100 == 2 || resp.StatusCode == http.StatusNotFound {
		return nil
	}
	return s3Error(resp)
}

// List returns every object under prefix, paginating through ListObjectsV2.
func (s *S3Store) List(ctx context.Context, prefix string) ([]ObjectInfo, error) {
	var out []ObjectInfo
	token := ""
	for {
		q := url.Values{}
		q.Set("list-type", "2")
		if prefix != "" {
			q.Set("prefix", prefix)
		}
		if token != "" {
			q.Set("continuation-token", token)
		}
		resp, err := s.internal.Execute(ctx, http.MethodGet, "", q, nil, "", 0)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode/100 != 2 {
			defer drain(resp)
			return nil, s3Error(resp)
		}
		var result listBucketResult
		decErr := xml.NewDecoder(resp.Body).Decode(&result)
		drain(resp)
		if decErr != nil {
			return nil, fmt.Errorf("storage: decode list response: %w", decErr)
		}
		for _, obj := range result.Contents {
			info := ObjectInfo{
				Key:  obj.Key,
				Size: obj.Size,
				ETag: strings.Trim(obj.ETag, `"`),
			}
			if obj.LastModified != "" {
				if t, err := time.Parse(time.RFC3339, obj.LastModified); err == nil {
					info.ModTime = t
				}
			}
			out = append(out, info)
		}
		if !result.IsTruncated || result.NextContinuationToken == "" {
			return out, nil
		}
		token = result.NextContinuationToken
	}
}

// Presign returns a query-signed URL for op on key.
func (s *S3Store) Presign(_ context.Context, key string, op PresignOp, ttl time.Duration) (string, error) {
	switch op {
	case PresignGet:
		return s.presigner.Download(key, ttl)
	case PresignPut:
		return s.presigner.Upload(key, ttl)
	default:
		return "", fmt.Errorf("storage: unsupported presign op %q: %w", op, ErrInvalidInput)
	}
}

type listBucketResult struct {
	XMLName               xml.Name `xml:"ListBucketResult"`
	IsTruncated           bool     `xml:"IsTruncated"`
	NextContinuationToken string   `xml:"NextContinuationToken"`
	Contents              []struct {
		Key          string `xml:"Key"`
		Size         int64  `xml:"Size"`
		ETag         string `xml:"ETag"`
		LastModified string `xml:"LastModified"`
	} `xml:"Contents"`
}

// s3Error turns a non-2xx response into a typed error, reading the XML body for
// context. It closes the response body.
func s3Error(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	code := s3ErrorCode(body)
	switch {
	case resp.StatusCode == http.StatusForbidden && code == "AccessDenied":
		return fmt.Errorf("storage: s3 access denied (%s): %w", strings.TrimSpace(string(body)), ErrInvalidInput)
	case resp.StatusCode == http.StatusNotFound:
		return fmt.Errorf("storage: s3 %s: %w", code, ErrNotFound)
	default:
		return fmt.Errorf("storage: s3 http %d %s: %s", resp.StatusCode, code, strings.TrimSpace(string(body)))
	}
}

func s3ErrorCode(body []byte) string {
	var e struct {
		Code string `xml:"Code"`
	}
	if err := xml.Unmarshal(body, &e); err == nil && e.Code != "" {
		return e.Code
	}
	return ""
}

func drain(resp *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
}

var _ ObjectStore = (*LocalStore)(nil)
var _ ObjectStore = (*S3Store)(nil)
