package handlers_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/internal/handlers"
	"github.com/afa/blueprint/backend/internal/testutil"
	"github.com/afa/blueprint/backend/pkg/config"
	"github.com/afa/blueprint/backend/pkg/middleware"
)

// memAPIKeys is an in-process APIKeyStore. It stores the fingerprint it is given
// and never the raw key, exactly as the pgx store does, so a test can assert the
// handler never hands the raw token to the store.
type memAPIKeys struct {
	mu       sync.Mutex
	keys     map[string]handlers.APIKey
	hashByID map[string]string
	order    []string
}

func newMemAPIKeys() *memAPIKeys {
	return &memAPIKeys{keys: map[string]handlers.APIKey{}, hashByID: map[string]string{}}
}

func (m *memAPIKeys) Create(_ context.Context, key *handlers.APIKey, hash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key.CreatedAt = time.Now()
	stored := *key
	stored.Scopes = append([]string{}, key.Scopes...)
	m.keys[key.ID] = stored
	m.hashByID[key.ID] = hash
	m.order = append(m.order, key.ID)
	return nil
}

func (m *memAPIKeys) FindByPrefix(_ context.Context, prefix string) (*handlers.APIKey, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, key := range m.keys {
		if key.Prefix == prefix {
			copy := key
			return &copy, m.hashByID[id], nil
		}
	}
	return nil, "", domain.ErrNotFound
}

func (m *memAPIKeys) List(_ context.Context) ([]handlers.APIKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	keys := make([]handlers.APIKey, 0, len(m.order))
	for _, id := range m.order {
		keys = append(keys, m.keys[id])
	}
	return keys, nil
}

func (m *memAPIKeys) Revoke(_ context.Context, id string) (*handlers.APIKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key, ok := m.keys[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	if key.RevokedAt == nil {
		now := time.Now()
		key.RevokedAt = &now
	}
	m.keys[id] = key
	return &key, nil
}

// Authenticate matches the presented key by the fingerprint it derives from it,
// and refuses a revoked key — the same answers the pgx store gives.
func (m *memAPIKeys) Authenticate(_ context.Context, rawKey string) (middleware.APIKeyIdentity, error) {
	sum := sha256.Sum256([]byte(rawKey))
	want := hex.EncodeToString(sum[:])
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, hash := range m.hashByID {
		if hash != want {
			continue
		}
		key := m.keys[id]
		if key.RevokedAt != nil {
			return middleware.APIKeyIdentity{}, middleware.ErrAPIKeyInvalid
		}
		return middleware.APIKeyIdentity{ID: key.ID, Name: key.Name, Scopes: key.Scopes}, nil
	}
	return middleware.APIKeyIdentity{}, middleware.ErrAPIKeyInvalid
}

// storedRecords renders every stored field, so a test can assert the raw token
// is nowhere in what the store kept.
func (m *memAPIKeys) storedRecords(t *testing.T) string {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, err := json.Marshal(map[string]any{"keys": m.keys, "hashes": m.hashByID})
	if err != nil {
		t.Fatalf("encode stored records: %v", err)
	}
	return string(raw)
}

// memBanners is a BannerRepository with a fixed active set.
type memBanners struct {
	items []domain.Banner
}

func (m *memBanners) List(_ context.Context, activeOnly bool) ([]domain.Banner, error) {
	if !activeOnly {
		return m.items, nil
	}
	active := make([]domain.Banner, 0, len(m.items))
	for _, item := range m.items {
		if item.IsActive {
			active = append(active, item)
		}
	}
	return active, nil
}

func (m *memBanners) Create(context.Context, *domain.Banner) error { return nil }
func (m *memBanners) Update(context.Context, *domain.Banner) error { return nil }
func (m *memBanners) Delete(context.Context, string) error         { return nil }

// t05App composes the routes T-05 adds: the admin key-management surface and the
// versioned public API behind the scope middleware.
type t05App struct {
	app     *fiber.App
	cfg     *config.Config
	store   *memAPIKeys
	flags   *testutil.MockFeatureFlagRepo
	users   *testutil.MockUserRepo
	keys    *handlers.APIKeysHandler
	pubPath string
}

func newT05App(t *testing.T) *t05App {
	t.Helper()

	cfg := testutil.DefaultTestConfig()
	users := testutil.NewMockUserRepo()
	flags := testutil.NewMockFeatureFlagRepo()
	banners := &memBanners{items: []domain.Banner{
		{ID: "banner-1", ImageURL: "https://example.test/1.png", IsActive: true},
		{ID: "banner-2", ImageURL: "https://example.test/2.png"},
	}}
	if err := flags.Set(context.Background(), "store_enabled", true); err != nil {
		t.Fatalf("seed feature flag: %v", err)
	}

	store := newMemAPIKeys()
	keys := handlers.NewAPIKeysHandler(store)
	publicAPI := handlers.NewPublicAPIHandler(flags, banners)

	app := fiber.New(fiber.Config{ErrorHandler: handlers.ErrorHandler})
	api := app.Group("/api/v1")
	admin := api.Group("/admin", middleware.RequireAuth(cfg), middleware.RequireRole("admin"))
	admin.Post("/api-keys", keys.Issue)
	admin.Get("/api-keys", keys.List)
	admin.Delete("/api-keys/:id", keys.Revoke)

	pub := api.Group("/public/v1")
	pub.Get("/flags", middleware.RequireAPIKeyScope(store, handlers.ScopeFlagsRead), publicAPI.Flags)
	pub.Get("/banners", middleware.RequireAPIKeyScope(store, handlers.ScopeBannersRead), publicAPI.Banners)

	return &t05App{app: app, cfg: cfg, store: store, flags: flags, users: users, keys: keys,
		pubPath: "/api/v1/public/v1"}
}

// sessionToken seeds a user with the given role and mints the JWT the admin
// surface accepts, so a test can act as an admin or as a plain user.
func (a *t05App) sessionToken(t *testing.T, id, email, role string) string {
	t.Helper()
	user := seedUser(t, a.users, id, email, role)
	claims := middleware.Claims{
		UserID: user.ID,
		Role:   user.Role,
		RegisteredClaims: jwt.RegisteredClaims{
			Audience:  jwt.ClaimStrings{middleware.SessionTokenAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(10 * time.Minute)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(a.cfg.JWTSecret))
	if err != nil {
		t.Fatalf("mint session token: %v", err)
	}
	return signed
}

// adminHeaders is the Authorization header of a seeded administrator.
func (a *t05App) adminHeaders(t *testing.T) map[string]string {
	t.Helper()
	return map[string]string{"Authorization": "Bearer " + a.sessionToken(t, "admin-1", "root@example.com", "admin")}
}

type apiResult struct {
	status  int
	body    string
	cookies []*http.Cookie
}

func (a *t05App) do(t *testing.T, method, path, body string, headers map[string]string) apiResult {
	t.Helper()
	return doRequest(t, a.app, method, path, body, headers)
}

// doRequest sends one in-process request. The body is always read and closed, so
// a caller cannot leak it and bodyclose can see the close.
func doRequest(t *testing.T, app *fiber.App, method, path, body string, headers map[string]string) apiResult {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return apiResult{status: resp.StatusCode, body: string(raw), cookies: resp.Cookies()}
}

// issueKey mints a key through the admin endpoint and returns its id and the raw
// token the response revealed once.
func (a *t05App) issueKey(t *testing.T, adminHeaders map[string]string, name string, scopes ...string) (string, string) {
	t.Helper()
	payload, err := json.Marshal(map[string]any{"name": name, "scopes": scopes})
	if err != nil {
		t.Fatalf("encode issue request: %v", err)
	}
	res := a.do(t, http.MethodPost, "/api/v1/admin/api-keys", string(payload), adminHeaders)
	if res.status != http.StatusCreated {
		t.Fatalf("issue key %s: got %d (%s)", name, res.status, res.body)
	}
	var issued struct {
		APIKey handlers.APIKey `json:"api_key"`
		Key    string          `json:"key"`
	}
	if err := json.Unmarshal([]byte(res.body), &issued); err != nil {
		t.Fatalf("decode issued key %q: %v", res.body, err)
	}
	if issued.Key == "" || issued.APIKey.ID == "" {
		t.Fatalf("issue response is missing the key or its id: %s", res.body)
	}
	return issued.APIKey.ID, issued.Key
}

// A key is revealed once and stored as a fingerprint: the raw token is nowhere in
// what the store kept, and listing keys never returns it.
func TestAPIKeyIssueStoresOnlyFingerprint(t *testing.T) {
	a := newT05App(t)
	headers := a.adminHeaders(t)

	id, raw := a.issueKey(t, headers, "partner-a", handlers.ScopeFlagsRead, handlers.ScopeBannersRead)

	if !strings.HasPrefix(raw, "bp_") {
		t.Fatalf("raw key %q does not carry the public prefix", raw)
	}
	sum := sha256.Sum256([]byte(raw))
	if stored := a.store.hashByID[id]; stored != hex.EncodeToString(sum[:]) {
		t.Fatalf("stored fingerprint %q is not the SHA-256 of the issued key", stored)
	}

	records := a.store.storedRecords(t)
	secret := raw[strings.LastIndex(raw, "_")+1:]
	if strings.Contains(records, raw) || strings.Contains(records, secret) {
		t.Fatalf("the raw key is present in what the store kept: %s", records)
	}
	t.Logf("stored record: %s", records)

	res := a.do(t, http.MethodGet, "/api/v1/admin/api-keys", "", headers)
	if res.status != http.StatusOK {
		t.Fatalf("list keys: got %d (%s)", res.status, res.body)
	}
	if strings.Contains(res.body, raw) || strings.Contains(res.body, secret) {
		t.Fatalf("the list response leaked the raw key: %s", res.body)
	}
	if !strings.Contains(res.body, id) {
		t.Fatalf("the list response does not carry the key id: %s", res.body)
	}
}

func TestAPIKeyIssueRequiresAdminAndValidScopes(t *testing.T) {
	a := newT05App(t)
	adminHeaders := a.adminHeaders(t)

	res := a.do(t, http.MethodPost, "/api/v1/admin/api-keys", `{"name":"orphan","scopes":["flags:read"]}`, nil)
	if res.status != http.StatusUnauthorized {
		t.Fatalf("issue without a session: got %d (%s), want 401", res.status, res.body)
	}

	plainUserToken := a.sessionToken(t, "user-1", "customer@example.com", "user")
	res = a.do(t, http.MethodPost, "/api/v1/admin/api-keys", `{"name":"orphan","scopes":["flags:read"]}`,
		map[string]string{"Authorization": "Bearer " + plainUserToken})
	if res.status != http.StatusForbidden {
		t.Fatalf("issue by a plain user: got %d (%s), want 403", res.status, res.body)
	}

	for name, body := range map[string]string{
		"no name":        `{"scopes":["flags:read"]}`,
		"no scopes":      `{"name":"x"}`,
		"bad scope":      `{"name":"x","scopes":["flags"]}`,
		"empty scope":    `{"name":"x","scopes":[""]}`,
		"malformed json": `{`,
	} {
		res = a.do(t, http.MethodPost, "/api/v1/admin/api-keys", body, adminHeaders)
		if res.status != http.StatusBadRequest {
			t.Fatalf("%s: got %d (%s), want 400", name, res.status, res.body)
		}
	}
}

// The public API authenticates from the key alone: no cookie, no Authorization
// header, and a key is refused on a route outside its scope.
func TestPublicAPIEnforcesScopesWithoutSession(t *testing.T) {
	a := newT05App(t)
	adminHeaders := a.adminHeaders(t)

	_, flagsKey := a.issueKey(t, adminHeaders, "flags-only", handlers.ScopeFlagsRead)

	res := a.do(t, http.MethodGet, a.pubPath+"/flags", "", map[string]string{"X-API-Key": flagsKey})
	if res.status != http.StatusOK {
		t.Fatalf("flags:read key on /flags: got %d (%s), want 200", res.status, res.body)
	}
	if !strings.Contains(res.body, "store_enabled") {
		t.Fatalf("flags response does not carry the seeded flag: %s", res.body)
	}

	res = a.do(t, http.MethodGet, a.pubPath+"/banners", "", map[string]string{"X-API-Key": flagsKey})
	if res.status != http.StatusForbidden {
		t.Fatalf("flags:read key on /banners: got %d (%s), want 403", res.status, res.body)
	}

	_, bannersKey := a.issueKey(t, adminHeaders, "banners-only", handlers.ScopeBannersRead)
	res = a.do(t, http.MethodGet, a.pubPath+"/banners", "", map[string]string{"X-API-Key": bannersKey})
	if res.status != http.StatusOK {
		t.Fatalf("banners:read key on /banners: got %d (%s), want 200", res.status, res.body)
	}
	res = a.do(t, http.MethodGet, a.pubPath+"/flags", "", map[string]string{"X-API-Key": bannersKey})
	if res.status != http.StatusForbidden {
		t.Fatalf("banners:read key on /flags: got %d (%s), want 403", res.status, res.body)
	}

	// A session cookie proves nothing on the public surface, and neither does a
	// missing key.
	res = a.do(t, http.MethodGet, a.pubPath+"/flags", "", map[string]string{"Cookie": "access_token=" + adminHeaders["Authorization"][7:]})
	if res.status != http.StatusUnauthorized {
		t.Fatalf("cookie without a key: got %d (%s), want 401", res.status, res.body)
	}
	res = a.do(t, http.MethodGet, a.pubPath+"/flags", "", map[string]string{"X-API-Key": "bp_deadbeef0000_" + strings.Repeat("0", 32)})
	if res.status != http.StatusUnauthorized {
		t.Fatalf("unknown key: got %d (%s), want 401", res.status, res.body)
	}
	// A minted key is not a session token, either: presenting it as one reaches
	// nothing.
	res = a.do(t, http.MethodGet, "/api/v1/admin/api-keys", "", map[string]string{"Authorization": "Bearer " + flagsKey})
	if res.status != http.StatusUnauthorized {
		t.Fatalf("api key as a session token: got %d (%s), want 401", res.status, res.body)
	}
}

func TestRevokedAPIKeyIsRefused(t *testing.T) {
	a := newT05App(t)
	adminHeaders := a.adminHeaders(t)

	id, raw := a.issueKey(t, adminHeaders, "soon-revoked", handlers.ScopeFlagsRead)
	if res := a.do(t, http.MethodGet, a.pubPath+"/flags", "", map[string]string{"X-API-Key": raw}); res.status != http.StatusOK {
		t.Fatalf("fresh key: got %d (%s), want 200", res.status, res.body)
	}

	res := a.do(t, http.MethodDelete, "/api/v1/admin/api-keys/"+id, "", adminHeaders)
	if res.status != http.StatusOK {
		t.Fatalf("revoke: got %d (%s)", res.status, res.body)
	}
	var revoked handlers.APIKey
	if err := json.Unmarshal([]byte(res.body), &revoked); err != nil {
		t.Fatalf("decode revoked key %q: %v", res.body, err)
	}
	if revoked.RevokedAt == nil {
		t.Fatalf("revocation did not stamp revoked_at: %s", res.body)
	}
	t.Logf("revoked key stored as: id=%s prefix=%s revoked_at=%s", revoked.ID, revoked.Prefix, revoked.RevokedAt.Format(time.RFC3339))

	res = a.do(t, http.MethodGet, a.pubPath+"/flags", "", map[string]string{"X-API-Key": raw})
	if res.status != http.StatusUnauthorized {
		t.Fatalf("revoked key: got %d (%s), want 401", res.status, res.body)
	}

	res = a.do(t, http.MethodDelete, "/api/v1/admin/api-keys/"+uuid.NewString(), "", adminHeaders)
	if res.status != http.StatusNotFound {
		t.Fatalf("revoking an unknown key: got %d (%s), want 404", res.status, res.body)
	}
}
