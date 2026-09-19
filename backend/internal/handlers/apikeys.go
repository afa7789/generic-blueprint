package handlers

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/pkg/middleware"
)

// Scopes of the versioned public API. A key is issued with an explicit list and
// a route is reachable only when the key holds every scope that route declares;
// middleware.ScopeWildcard grants all of them.
const (
	ScopeFlagsRead   = "flags:read"
	ScopeBannersRead = "banners:read"
)

const (
	// apiKeyPrefixBytes is the size of the non-secret lookup id: 6 bytes render
	// as 12 hex characters, so two keys sharing a prefix are not a coincidence.
	apiKeyPrefixBytes = 6
	// apiKeySecretBytes is the size of the secret half: 16 bytes = 128 bits.
	apiKeySecretBytes = 16
	// apiKeyPrefixMarker is how every raw key starts.
	apiKeyPrefixMarker = "bp"
	// maxAPIKeyScopes bounds one grant set; a key needing more is a key that
	// should be several keys.
	maxAPIKeyScopes = 32
)

// apiKeyPattern matches a well-formed raw key: bp_<12 hex>_<32 hex>. Parsing it
// without a lookup is what keeps a garbage credential from reaching the database.
var apiKeyPattern = regexp.MustCompile(
	fmt.Sprintf(`^%s_([0-9a-f]{%d})_[0-9a-f]{%d}$`,
		apiKeyPrefixMarker, apiKeyPrefixBytes*2, apiKeySecretBytes*2))

// scopePattern matches one scope token. Scopes are namespaced pairs so a new
// resource can add "orders:write" without colliding with an existing grant.
var scopePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]*:[a-z][a-z0-9_-]*$`)

// APIKey is the stored representation of an issued key. It never carries the raw
// token: only the SHA-256 fingerprint is persisted, and the plaintext is
// revealed once, by the issuance response.
type APIKey struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Prefix    string     `json:"prefix"`
	Scopes    []string   `json:"scopes"`
	CreatedBy *string    `json:"created_by,omitempty"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

// Revoked reports whether the key has been revoked.
func (k APIKey) Revoked() bool { return k.RevokedAt != nil }

// APIKeyStore persists issued keys. The raw token never reaches it — Create
// receives the fingerprint to store, and Authenticate takes the caller's raw key
// and compares its fingerprint against the stored one. The interface is also a
// middleware.APIKeyAuthenticator, so the public API authenticates against the
// same store that issued the key.
type APIKeyStore interface {
	middleware.APIKeyAuthenticator
	Create(ctx context.Context, key *APIKey, hash string) error
	FindByPrefix(ctx context.Context, prefix string) (*APIKey, string, error)
	List(ctx context.Context) ([]APIKey, error)
	Revoke(ctx context.Context, id string) (*APIKey, error)
}

// newAPIKey mints a raw key and its derived parts. Only raw is secret; prefix is
// the lookup id stored in clear and hash is the fingerprint stored in place of
// the key itself.
func newAPIKey() (raw, prefix, hash string, err error) {
	buf := make([]byte, apiKeyPrefixBytes+apiKeySecretBytes)
	if _, err = rand.Read(buf); err != nil {
		return "", "", "", err
	}
	prefix = hex.EncodeToString(buf[:apiKeyPrefixBytes])
	raw = apiKeyPrefixMarker + "_" + prefix + "_" + hex.EncodeToString(buf[apiKeyPrefixBytes:])
	return raw, prefix, hashAPIKey(raw), nil
}

// hashAPIKey returns the hex SHA-256 fingerprint of a raw key. SHA-256 is the
// right primitive here: a key is 128 bits of uniform randomness, so there is
// nothing to brute-force and the lookup stays a single indexed read — bcrypt
// would force a full table scan per request.
func hashAPIKey(rawKey string) string {
	sum := sha256.Sum256([]byte(rawKey))
	return hex.EncodeToString(sum[:])
}

// apiKeyPrefix extracts the lookup id from a raw key, or "" when the key is
// malformed.
func apiKeyPrefix(rawKey string) string {
	match := apiKeyPattern.FindStringSubmatch(rawKey)
	if match == nil {
		return ""
	}
	return match[1]
}

// matchesAPIKeyHash compares the fingerprint of a presented key against the
// stored one in constant time, so a caller cannot learn the stored value byte by
// byte.
func matchesAPIKeyHash(rawKey, storedHash string) bool {
	return subtle.ConstantTimeCompare([]byte(hashAPIKey(rawKey)), []byte(storedHash)) == 1
}

// NormalizeScopes validates, trims and deduplicates a grant set, keeping the
// caller's order. It is exported so a caller can reject an unusable scope list
// before minting a key.
func NormalizeScopes(scopes []string) ([]string, error) {
	if len(scopes) == 0 {
		return nil, errors.New("at least one scope is required")
	}
	normalized := make([]string, 0, len(scopes))
	seen := make(map[string]struct{}, len(scopes))
	for _, scope := range scopes {
		scope = strings.TrimSpace(scope)
		if scope != middleware.ScopeWildcard && !scopePattern.MatchString(scope) {
			return nil, fmt.Errorf("invalid scope %q", scope)
		}
		if _, ok := seen[scope]; ok {
			continue
		}
		seen[scope] = struct{}{}
		normalized = append(normalized, scope)
	}
	if len(normalized) > maxAPIKeyScopes {
		return nil, fmt.Errorf("a key carries at most %d scopes", maxAPIKeyScopes)
	}
	return normalized, nil
}

// APIKeysHandler issues, lists and revokes the keys the public API accepts.
type APIKeysHandler struct {
	keys APIKeyStore
}

func NewAPIKeysHandler(keys APIKeyStore) *APIKeysHandler {
	return &APIKeysHandler{keys: keys}
}

type issueAPIKeyRequest struct {
	Name   string   `json:"name"`
	Scopes []string `json:"scopes"`
}

// Issue godoc
// @Summary     Issue an API key for the public API
// @Description Returns the raw key exactly once; only its fingerprint is stored, so a lost key is replaced, not recovered.
// @Tags        Admin
// @Accept      json
// @Produce     json
// @Param       body body object{name=string,scopes=[]string} true "Key name and grant set"
// @Success     201 {object} map[string]interface{}
// @Failure     400 {object} map[string]interface{}
// @Security    BearerAuth
// @Router      /admin/api-keys [post]
func (h *APIKeysHandler) Issue(c *fiber.Ctx) error {
	var req issueAPIKeyRequest
	if err := c.BodyParser(&req); err != nil {
		return domain.ErrInvalidInput
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return fiber.NewError(fiber.StatusBadRequest, "name is required")
	}
	scopes, err := NormalizeScopes(req.Scopes)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}

	raw, prefix, hash, err := newAPIKey()
	if err != nil {
		return err
	}
	key := &APIKey{
		ID:        uuid.NewString(),
		Name:      name,
		Prefix:    prefix,
		Scopes:    scopes,
		CreatedBy: optionalLocalString(c, "user_id"),
	}
	if err := h.keys.Create(c.Context(), key, hash); err != nil {
		return err
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"api_key": key, "key": raw})
}

// List godoc
// @Summary     List issued API keys
// @Description The raw key and its fingerprint are never returned.
// @Tags        Admin
// @Produce     json
// @Success     200 {array} APIKey
// @Security    BearerAuth
// @Router      /admin/api-keys [get]
func (h *APIKeysHandler) List(c *fiber.Ctx) error {
	keys, err := h.keys.List(c.Context())
	if err != nil {
		return err
	}
	return c.JSON(keys)
}

// Revoke godoc
// @Summary     Revoke an API key
// @Description Revocation takes effect on the next call: the key is refused with 401.
// @Tags        Admin
// @Produce     json
// @Param       id path string true "API key id"
// @Success     200 {object} APIKey
// @Failure     404 {object} map[string]interface{}
// @Security    BearerAuth
// @Router      /admin/api-keys/{id} [delete]
func (h *APIKeysHandler) Revoke(c *fiber.Ctx) error {
	key, err := h.keys.Revoke(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return c.JSON(key)
}

// PublicAPIHandler serves the versioned public contract. Its routes are mounted
// under /api/public/v1 behind middleware.RequireAPIKeyScope, so the scope a key
// carries — not a session — decides what it may read. The contract versions
// independently of the BFF routes under /api/v1.
type PublicAPIHandler struct {
	flags   domain.FeatureFlagRepository
	banners domain.BannerRepository
}

func NewPublicAPIHandler(flags domain.FeatureFlagRepository, banners domain.BannerRepository) *PublicAPIHandler {
	return &PublicAPIHandler{flags: flags, banners: banners}
}

// Flags godoc
// @Summary     List feature flags (public API)
// @Tags        Public API
// @Produce     json
// @Param       X-API-Key header string true "API key with the flags:read scope"
// @Success     200 {array} domain.FeatureFlag
// @Failure     401 {object} map[string]interface{}
// @Failure     403 {object} map[string]interface{}
// @Router      /public/v1/flags [get]
func (h *PublicAPIHandler) Flags(c *fiber.Ctx) error {
	flags, err := h.flags.GetAll(c.Context())
	if err != nil {
		return err
	}
	return c.JSON(flags)
}

// Banners godoc
// @Summary     List active banners (public API)
// @Tags        Public API
// @Produce     json
// @Param       X-API-Key header string true "API key with the banners:read scope"
// @Success     200 {array} domain.Banner
// @Failure     401 {object} map[string]interface{}
// @Failure     403 {object} map[string]interface{}
// @Router      /public/v1/banners [get]
func (h *PublicAPIHandler) Banners(c *fiber.Ctx) error {
	banners, err := h.banners.List(c.Context(), true)
	if err != nil {
		return err
	}
	return c.JSON(banners)
}

// optionalLocalString reads one of the string locals a middleware published,
// returning nil when it is absent so the column stays NULL.
func optionalLocalString(c *fiber.Ctx, local string) *string {
	value, _ := c.Locals(local).(string)
	if value == "" {
		return nil
	}
	return &value
}
