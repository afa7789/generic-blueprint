package testutil

// In-process HTTP harness: builds a Fiber app wired to the in-memory fakes so
// the real route table, middleware and handlers can be exercised without
// Postgres, Redis, S3, Stripe or any other external process. Mirrors the
// route wiring in backend/cmd/server/main.go; the server binary itself cannot
// be imported (package main), so this is the closest an integration test can
// get to the shipped app.
//
// Usage:
//
//	h := testutil.NewHarness(t)
//	token := h.Token(h.Fakes.SeedAdmin("root@example.com").ID, "admin")
//	resp := h.Do(http.MethodGet, "/api/v1/admin/users", nil, h.Auth(token))
//	if resp.StatusCode != http.StatusOK { ... }
//
// External boundaries: repositories and object storage are fakes. Redis is
// absent by design (the rate limiter is a no-op with a nil client), Stripe is
// left unconfigured so payment routes fail closed without touching the
// network, and the OpenAI-backed route returns 503 without OPENAI_KEY. Tests
// that need an LLM or Stripe wire those through their own transport seam.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/golang-jwt/jwt/v5"
	stripe "github.com/stripe/stripe-go/v82"
	"github.com/valyala/fasthttp/fasthttpadaptor"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/internal/handlers"
	"github.com/afa/blueprint/backend/pkg/config"
	"github.com/afa/blueprint/backend/pkg/middleware"
	kitstorage "github.com/afa/blueprint/kit/storage"
)

// DefaultFeatureFlags are the flags a stock Blueprint install ships enabled.
// The harness seeds them so feature-gated routes are reachable; callers that
// want to observe a gate can flip one off via h.Fakes.Flags.Set.
var DefaultFeatureFlags = map[string]bool{
	"linktree_enabled":  true,
	"banners_enabled":   true,
	"brand_kit_enabled": true,
	"waitlist_enabled":  true,
	"store_enabled":     true,
	"payments_stripe":   true,
	"payments_pix":      true,
	"blog_enabled":      true,
	"ai_blog_enabled":   true,
}

// Fakes bundles every in-memory fake the harness wires into the app.
type Fakes struct {
	Users      *MockUserRepo
	Profiles   *MockUserProfileRepo
	Flags      *MockFeatureFlagRepo
	Settings   *MockSecuritySettingRepo
	Waitlist   *MockWaitlistRepo
	Products   *MockProductRepo
	Categories *MockCategoryRepo
	Orders     *MockOrderRepo
	Coupons    *MockCouponRepo
	Banners    *MockBannerRepo
	Linktree   *MockLinktreeRepo
	BrandKit   *MockBrandKitRepo
	EmailGroup *MockEmailGroupRepo
	EmailSubs  *MockEmailSubscriptionRepo
	UserGroups *MockUserGroupRepo
	Blog       *MockBlogRepo
	Jobs       *MockCronJobRepo
	Executions *MockJobExecutionRepo
	Tools      *MockAdminToolRepo
	Audit      *MockAuditLogRepo
	AppLogs    *MockAppLogRepo
	LogConfig  *MockLogConfigRepo
	Legal      *MockLegalPageRepo
	PixConfig  *MockPixConfigRepo
	Storage    *MockStorage
}

func NewFakes() *Fakes {
	return &Fakes{
		Users:      NewMockUserRepo(),
		Profiles:   NewMockUserProfileRepo(),
		Flags:      NewMockFeatureFlagRepo(),
		Settings:   NewMockSecuritySettingRepo(),
		Waitlist:   NewMockWaitlistRepo(),
		Products:   NewMockProductRepo(),
		Categories: NewMockCategoryRepo(),
		Orders:     NewMockOrderRepo(),
		Coupons:    NewMockCouponRepo(),
		Banners:    NewMockBannerRepo(),
		Linktree:   NewMockLinktreeRepo(),
		BrandKit:   NewMockBrandKitRepo(),
		EmailGroup: NewMockEmailGroupRepo(),
		EmailSubs:  NewMockEmailSubscriptionRepo(),
		UserGroups: NewMockUserGroupRepo(),
		Blog:       NewMockBlogRepo(),
		Jobs:       NewMockCronJobRepo(),
		Executions: NewMockJobExecutionRepo(),
		Tools:      NewMockAdminToolRepo(),
		Audit:      NewMockAuditLogRepo(),
		AppLogs:    NewMockAppLogRepo(),
		LogConfig:  NewMockLogConfigRepo(),
		Legal:      NewMockLegalPageRepo(),
		PixConfig:  NewMockPixConfigRepo(),
		Storage:    NewMockStorage(),
	}
}

// SeedUser creates a user directly in the fake repo and returns it. Useful for
// authenticating without paying the bcrypt cost of the register endpoint.
func (f *Fakes) SeedUser(id, email, role string) *domain.User {
	u := &domain.User{ID: id, Email: email, Role: role, EmailVerified: true}
	if err := f.Users.Create(context.TODO(), u); err != nil {
		panic("testutil: seed user: " + err.Error())
	}
	return u
}

// SeedAdmin is SeedUser with the admin role.
func (f *Fakes) SeedAdmin(email string) *domain.User {
	return f.SeedUser("admin-"+email, email, "admin")
}

// SeedFeatureFlags records every flag in DefaultFeatureFlags.
func (f *Fakes) SeedFeatureFlags() {
	for key, enabled := range DefaultFeatureFlags {
		_ = f.Flags.Set(context.TODO(), key, enabled)
	}
}

// DefaultTestConfig returns a config tuned for in-process tests: short JWT
// lifetimes, the cheapest bcrypt cost and no external credentials.
func DefaultTestConfig() *config.Config {
	return &config.Config{
		Port:             "0",
		Env:              "development",
		JWTSecret:        "test-secret",
		JWTExpiry:        15 * time.Minute,
		RefreshExpiry:    24 * time.Hour,
		MaxRequestBodyMB: 10,
		BcryptCost:       4, // bcrypt.MinCost
		FrontendURL:      "http://localhost:5173",
		StorageBackend:   "local",
		StorageURLPrefix: "/static",
		RateLimitAPI:     1000,
		RateLimitAuth:    1000,
	}
}

// Harness is the in-process app plus its fakes.
type Harness struct {
	tb          testing.TB
	App         *fiber.App
	Cfg         *config.Config
	Fakes       *Fakes
	JobRegistry *handlers.JobRegistry
	// Blobs is the two-phase object store the admin upload routes use. It is
	// backed by a temp dir so a test can PUT direct-to-storage and assert the
	// quarantine gate without S3.
	Blobs *kitstorage.BlobStore
	// StorageHandler serves the presigned PUTs, mounted at StorageURLPrefix the
	// same way cmd/server/main.go mounts it.
	StorageHandler http.Handler
	// StorageRoot is the filesystem root behind StorageHandler/Blobs.
	StorageRoot string
}

// HarnessOption customises NewHarness.
type HarnessOption func(*Harness)

// WithConfig replaces the default test config.
func WithConfig(cfg *config.Config) HarnessOption {
	return func(h *Harness) { h.Cfg = cfg }
}

// WithFakes replaces the default fake bundle.
func WithFakes(f *Fakes) HarnessOption {
	return func(h *Harness) { h.Fakes = f }
}

// WithJob registers a narrow function seam for a cron job handler, the same
// handlers.JobFunc the production registry takes. No scheduler is started.
func WithJob(name string, fn handlers.JobFunc) HarnessOption {
	return func(h *Harness) { h.JobRegistry.Register(name, fn) }
}

// WithStripeMock enables the Stripe-backed payment routes against an
// in-process stripe-go backend. Pair it with NewMockStripeBackend(t), which
// installs the transport and restores it on cleanup.
func WithStripeMock(secretKey, publishableKey string) HarnessOption {
	return func(h *Harness) {
		stripe.Key = secretKey
		h.Cfg.StripeKey = secretKey
		h.Cfg.StripePublishableKey = publishableKey
	}
}

// NewHarness builds the app. It never touches an external service and runs
// without Postgres or Redis.
func NewHarness(tb testing.TB, opts ...HarnessOption) *Harness {
	tb.Helper()

	h := &Harness{
		tb:          tb,
		Cfg:         DefaultTestConfig(),
		Fakes:       NewFakes(),
		JobRegistry: handlers.NewJobRegistry(),
	}
	for _, opt := range opts {
		opt(h)
	}
	h.Fakes.SeedFeatureFlags()
	h.App = h.build()
	return h
}

// Token mints a JWT accepted by middleware.RequireAuth, mirroring what
// AuthHandler.generateTokens signs on register/login.
func (h *Harness) Token(userID, role string) string {
	h.tb.Helper()
	claims := middleware.Claims{
		UserID: userID,
		Role:   role,
		RegisteredClaims: jwt.RegisteredClaims{
			Audience:  jwt.ClaimStrings{middleware.SessionTokenAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(15 * time.Minute)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(h.Cfg.JWTSecret))
	if err != nil {
		h.tb.Fatalf("testutil: mint token: %v", err)
	}
	return signed
}

// Auth returns the Authorization header for a minted token.
func (h *Harness) Auth(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

// Do sends an in-process request and returns the response. body is JSON
// encoded when non-nil; pass []byte or io.Reader to send bytes verbatim.
// The response body is left open for the caller.
func (h *Harness) Do(method, path string, body any, headers map[string]string) *http.Response {
	h.tb.Helper()

	var reader io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		reader = bytes.NewReader(b)
	case io.Reader:
		reader = b
	default:
		encoded, err := json.Marshal(body)
		if err != nil {
			h.tb.Fatalf("testutil: marshal body for %s %s: %v", method, path, err)
		}
		reader = bytes.NewReader(encoded)
	}

	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	// -1 disables Fiber's default 1s Test timeout; bcrypt and inline jobs can
	// exceed it under -race.
	resp, err := h.App.Test(req, -1)
	if err != nil {
		h.tb.Fatalf("testutil: %s %s: %v", method, path, err)
	}
	return resp
}

// RawBody reads and closes the response body, failing the test on a read
// error. It is the input GoldenJSON expects.
func (h *Harness) RawBody(resp *http.Response) []byte {
	h.tb.Helper()
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		h.tb.Fatalf("testutil: read response body: %v", err)
	}
	return b
}

// Decode reads and closes the response body into v (skipped when v is nil).
func (h *Harness) Decode(resp *http.Response, v any) {
	h.tb.Helper()
	defer func() { _ = resp.Body.Close() }()
	if v == nil {
		return
	}
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		h.tb.Fatalf("testutil: decode response: %v", err)
	}
}

// Get sends a GET without a body.
func (h *Harness) Get(path string, headers map[string]string) *http.Response {
	return h.Do(http.MethodGet, path, nil, headers)
}

// Post sends a JSON POST.
func (h *Harness) Post(path string, body any, headers map[string]string) *http.Response {
	return h.Do(http.MethodPost, path, body, headers)
}

// Put sends a JSON PUT.
func (h *Harness) Put(path string, body any, headers map[string]string) *http.Response {
	return h.Do(http.MethodPut, path, body, headers)
}

// Delete sends a DELETE. The server returns 204 for most deletes.
func (h *Harness) Delete(path string, headers map[string]string) *http.Response {
	return h.Do(http.MethodDelete, path, nil, headers)
}

// JSONBody decodes the response body into map[string]any, failing the test on
// invalid JSON. Use Decode for array or typed responses.
func (h *Harness) JSONBody(resp *http.Response) map[string]any {
	h.tb.Helper()
	defer func() { _ = resp.Body.Close() }()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		h.tb.Fatalf("testutil: decode JSON object: %v", err)
	}
	return out
}

// build wires the same route table as cmd/server/main.go against the fakes.
func (h *Harness) build() *fiber.App {
	cfg, f := h.Cfg, h.Fakes

	app := fiber.New(fiber.Config{
		// Same handler as cmd/server/main.go: it is the only place that maps
		// typed handler errors to statuses and formats the body.
		ErrorHandler: handlers.ErrorHandler,
	})

	app.Use(recover.New())
	app.Use(cors.New(cors.Config{
		AllowOrigins:     cfg.FrontendURL,
		AllowCredentials: true,
		AllowHeaders:     "Origin, Content-Type, Accept, Authorization",
	}))
	app.Use(middleware.SecurityHeaders())
	app.Use(middleware.RequestSizeLimit(cfg.MaxRequestBodyMB * 1024 * 1024))
	app.Use(middleware.PrometheusMiddleware())
	// Redis is deliberately nil: the limiter skips instead of dialing out.
	app.Use(middleware.RateLimit(nil, middleware.RateLimitConfig{
		Max:     cfg.RateLimitAPI,
		Window:  time.Minute,
		KeyFunc: middleware.KeyByIP,
	}))

	// Mirror cmd/server/main.go: a guard ahead of every route refuses mutating
	// requests while an impersonation window is open (the stop endpoint itself
	// stays reachable), and share links are a separate read-only path.
	impersonationStore := handlers.NewImpersonationStore(nil, 0)
	app.Use(handlers.DenyImpersonatedWrites(impersonationStore))

	authHandler := handlers.NewAuthHandler(f.Users, f.Flags, f.Settings, nil, cfg, nil)
	envConfigHandler := handlers.NewEnvConfigHandler(f.Settings, f.Flags, cfg)
	cfgStore := envConfigHandler.ConfigStore()
	userHandler := handlers.NewUserHandler(f.Users, f.Profiles, f.Settings, cfgStore)
	securityHandler := handlers.NewSecurityHandler(f.Settings)
	flagHandler := handlers.NewFeatureFlagHandler(f.Flags)
	waitlistHandler := handlers.NewWaitlistHandler(f.Waitlist)

	// Object storage is the real kit/storage stack rooted in the test's temp
	// dir: a filesystem ObjectStore wrapped in the two-phase BlobStore. No S3,
	// no network; the SigningKey is what makes presigned PUT work. tb.TempDir
	// cleans up with the test.
	h.StorageRoot = h.tb.TempDir()
	localStore, err := kitstorage.NewLocalStore(kitstorage.LocalConfig{
		Root:       h.StorageRoot,
		BaseURL:    cfg.StorageURLPrefix,
		SigningKey: []byte("harness-blob-signing-key"),
	})
	if err != nil {
		h.tb.Fatalf("testutil: build local object store: %v", err)
	}
	blobs, err := kitstorage.NewBlobStore(localStore, kitstorage.BlobConfig{})
	if err != nil {
		h.tb.Fatalf("testutil: build blob store: %v", err)
	}
	h.Blobs = blobs
	h.StorageHandler = localStore.Handler()

	// Mirror cmd/server/main.go: static GETs from the local root, then the kit
	// handler for presigned PUTs at the same prefix (it strips the prefix).
	app.Static(cfg.StorageURLPrefix, h.StorageRoot)
	fastStorage := fasthttpadaptor.NewFastHTTPHandler(h.StorageHandler)
	app.All(cfg.StorageURLPrefix+"/*", func(c *fiber.Ctx) error {
		fastStorage(c.Context())
		return nil
	})

	adminHandler := handlers.NewAdminHandler(
		f.Users, f.Banners, f.Linktree, f.BrandKit,
		f.EmailGroup, f.EmailSubs, f.UserGroups, f.Storage, h.Blobs, cfg,
	)
	storeHandler := handlers.NewStoreHandler(f.Products, f.Categories, f.Orders, f.Coupons, cfg)
	couponHandler := handlers.NewCouponHandler(f.Coupons)
	paymentHandler := handlers.NewPaymentHandler(f.Orders, f.Users, f.PixConfig, cfgStore, f.Storage)
	blogHandler := handlers.NewBlogHandler(f.Blog, cfg, f.Storage)
	jobsHandler := handlers.NewJobsHandler(f.Jobs, f.Executions, h.JobRegistry)
	toolsHandler := handlers.NewToolsHandler(f.Tools, cfg)
	logsHandler := handlers.NewLogsHandler(f.AppLogs, f.Audit, f.LogConfig)
	legalHandler := handlers.NewLegalHandler(f.Legal)
	impersonationHandler := handlers.NewImpersonationHandler(impersonationStore, f.Audit, f.Users)
	viewerHandler := handlers.NewViewerHandler(handlers.NewShareLinkStore(nil, 0), f.Orders)

	api := app.Group("/api/v1")

	auth := api.Group("/auth")
	auth.Post("/register", authHandler.Register)
	auth.Post("/login", authHandler.Login)
	auth.Post("/refresh", authHandler.Refresh)
	auth.Post("/logout", authHandler.Logout)
	auth.Get("/me", middleware.RequireAuth(cfg), authHandler.Me)
	auth.Post("/forgot-password", authHandler.ForgotPassword)
	auth.Post("/reset-password", authHandler.ResetPassword)

	user := api.Group("/user", middleware.RequireAuth(cfg))
	user.Get("/profile", userHandler.GetProfile)
	user.Put("/profile", userHandler.UpdateProfile)
	user.Put("/password", userHandler.ChangePassword)
	user.Get("/saved-cards", userHandler.ListSavedCards)
	user.Post("/saved-cards", userHandler.CreateSetupIntent)
	user.Delete("/saved-cards/:id", userHandler.DeleteSavedCard)

	api.Get("/features", flagHandler.GetAll)
	admin := api.Group("/admin", middleware.RequireAuth(cfg), middleware.RequireRole("admin"))
	admin.Get("/features", flagHandler.GetAll)
	admin.Put("/features/:key", flagHandler.Toggle)

	api.Get("/legal", legalHandler.ListActive)
	api.Get("/legal/:slug", legalHandler.GetBySlug)

	api.Get("/linktree", middleware.RequireFeature(f.Flags, "linktree_enabled"), func(c *fiber.Ctx) error {
		items, err := f.Linktree.List(c.Context(), true)
		if err != nil {
			return c.Status(500).JSON(fiber.Map{"error": "failed to fetch linktree"})
		}
		return c.JSON(items)
	})
	api.Get("/banners", middleware.RequireFeature(f.Flags, "banners_enabled"), func(c *fiber.Ctx) error {
		items, err := f.Banners.List(c.Context(), true)
		if err != nil {
			return c.Status(500).JSON(fiber.Map{"error": "failed to fetch banners"})
		}
		return c.JSON(items)
	})
	api.Get("/brand-kit", middleware.RequireFeature(f.Flags, "brand_kit_enabled"), func(c *fiber.Ctx) error {
		bk, err := f.BrandKit.Get(c.Context())
		if err != nil {
			return c.Status(500).JSON(fiber.Map{"error": "failed to fetch brand kit"})
		}
		return c.JSON(bk)
	})

	api.Post("/waitlist", middleware.RequireFeature(f.Flags, "waitlist_enabled"), waitlistHandler.AddToWaitlist)
	api.Get("/waitlist", middleware.RequireAuth(cfg), middleware.RequireRole("admin"), waitlistHandler.GetWaitlist)

	api.Post("/share-links", middleware.RequireAuth(cfg), viewerHandler.CreateLink)
	api.Get("/public/viewer/:token", viewerHandler.Viewer)

	admin.Get("/users", adminHandler.ListUsers)
	admin.Put("/users/:id/role", adminHandler.UpdateUserRole)
	admin.Delete("/users/:id", adminHandler.DeleteUser)

	// Audited viewing-as (read-only) and the token-gated public viewer.
	admin.Post("/impersonate", impersonationHandler.Start)
	admin.Get("/impersonate", impersonationHandler.Current)
	admin.Delete("/impersonate", impersonationHandler.Stop)

	// Two-phase content-addressed upload (FEAT-028/029/030).
	admin.Post("/uploads/initiate", adminHandler.InitiateUpload)
	admin.Post("/uploads/commit", adminHandler.CommitUpload)
	admin.Post("/uploads/:sha256/release", adminHandler.ReleaseUpload)
	admin.Get("/uploads/:sha256", adminHandler.GetUploadStatus)

	admin.Get("/banners", adminHandler.ListBanners)
	admin.Post("/banners", adminHandler.CreateBanner)
	admin.Put("/banners/:id", adminHandler.UpdateBanner)
	admin.Delete("/banners/:id", adminHandler.DeleteBanner)

	admin.Get("/linktree", adminHandler.ListLinktree)
	admin.Post("/linktree", adminHandler.CreateLinktreeItem)
	admin.Put("/linktree/reorder", adminHandler.ReorderLinktree)
	admin.Put("/linktree/:id", adminHandler.UpdateLinktreeItem)
	admin.Delete("/linktree/:id", adminHandler.DeleteLinktreeItem)

	admin.Get("/brand-kit", adminHandler.GetBrandKit)
	admin.Put("/brand-kit", adminHandler.UpsertBrandKit)

	admin.Get("/email-groups", adminHandler.ListEmailGroups)
	admin.Post("/email-groups", adminHandler.CreateEmailGroup)
	admin.Delete("/email-groups/:id", adminHandler.DeleteEmailGroup)
	admin.Get("/email-groups/:id/subscribers", adminHandler.ListSubscribers)

	admin.Post("/email-subscriptions", adminHandler.AddEmailSubscription)
	admin.Put("/email-subscriptions/:email/deactivate", adminHandler.DeactivateEmailSubscription)

	admin.Get("/user-groups", adminHandler.ListUserGroups)
	admin.Post("/user-groups", adminHandler.CreateUserGroup)
	admin.Delete("/user-groups/:id", adminHandler.DeleteUserGroup)

	api.Get("/products", middleware.RequireFeature(f.Flags, "store_enabled"), storeHandler.ListProducts)
	api.Get("/products/:id", middleware.RequireFeature(f.Flags, "store_enabled"), storeHandler.GetProduct)
	api.Get("/categories", middleware.RequireFeature(f.Flags, "store_enabled"), storeHandler.ListCategories)

	api.Post("/orders", middleware.RequireFeature(f.Flags, "store_enabled"), middleware.RequireAuth(cfg), storeHandler.CreateOrder)
	api.Get("/orders/me", middleware.RequireAuth(cfg), storeHandler.ListMyOrders)

	api.Post("/payments/stripe", middleware.RequireFeature(f.Flags, "payments_stripe"), middleware.RequireAuth(cfg), paymentHandler.CreateStripePayment)
	api.Post("/payments/stripe/webhook", paymentHandler.StripeWebhook)
	api.Post("/payments/pix", middleware.RequireFeature(f.Flags, "payments_pix"), middleware.RequireAuth(cfg), paymentHandler.CreatePixPayment)
	api.Post("/payments/pix/:order_id/receipt", middleware.RequireFeature(f.Flags, "payments_pix"), middleware.RequireAuth(cfg), paymentHandler.UploadPixReceipt)
	admin.Put("/orders/:id/approve-pix", paymentHandler.ApprovePixPayment)
	admin.Get("/pix-config", middleware.RequireFeature(f.Flags, "payments_pix"), paymentHandler.GetPixConfig)
	admin.Put("/pix-config", middleware.RequireFeature(f.Flags, "payments_pix"), paymentHandler.UpdatePixConfig)

	api.Post("/coupons/validate", middleware.RequireFeature(f.Flags, "store_enabled"), couponHandler.ValidateCoupon)

	admin.Get("/products", storeHandler.AdminListProducts)
	admin.Get("/categories", storeHandler.AdminListCategories)
	admin.Post("/products", storeHandler.AdminCreateProduct)
	admin.Put("/products/:id", storeHandler.AdminUpdateProduct)
	admin.Delete("/products/:id", storeHandler.AdminDeleteProduct)
	admin.Post("/categories", storeHandler.AdminCreateCategory)
	admin.Put("/categories/:id", storeHandler.AdminUpdateCategory)
	admin.Delete("/categories/:id", storeHandler.AdminDeleteCategory)
	admin.Get("/orders", storeHandler.AdminListOrders)
	admin.Put("/orders/:id/status", storeHandler.AdminUpdateOrderStatus)

	admin.Get("/coupons", couponHandler.AdminListCoupons)
	admin.Post("/coupons", couponHandler.AdminCreateCoupon)
	admin.Delete("/coupons/:id", couponHandler.AdminDeleteCoupon)

	api.Get("/blog", middleware.RequireFeature(f.Flags, "blog_enabled"), blogHandler.ListPublished)
	api.Get("/blog/rss.xml", middleware.RequireFeature(f.Flags, "blog_enabled"), blogHandler.RSSFeed)
	api.Get("/blog/atom.xml", middleware.RequireFeature(f.Flags, "blog_enabled"), blogHandler.AtomFeed)
	api.Get("/blog/:slug", middleware.RequireFeature(f.Flags, "blog_enabled"), blogHandler.GetBySlug)

	admin.Get("/blog", blogHandler.AdminListPosts)
	admin.Post("/blog", blogHandler.AdminCreatePost)
	admin.Put("/blog/:id", blogHandler.AdminUpdatePost)
	admin.Delete("/blog/:id", blogHandler.AdminDeletePost)
	admin.Post("/upload", adminHandler.Upload)
	admin.Post("/blog/ai-generate", middleware.RequireFeature(f.Flags, "ai_blog_enabled"), blogHandler.AdminAIGenerate)

	admin.Get("/jobs/handlers", jobsHandler.ListHandlers)
	admin.Get("/jobs", jobsHandler.ListJobs)
	admin.Post("/jobs", jobsHandler.CreateJob)
	admin.Put("/jobs/:id", jobsHandler.UpdateJob)
	admin.Put("/jobs/:id/pause", jobsHandler.PauseJob)
	admin.Put("/jobs/:id/resume", jobsHandler.ResumeJob)
	admin.Post("/jobs/:id/run", jobsHandler.RunNow)
	admin.Get("/jobs/:id/executions", jobsHandler.ListExecutions)
	admin.Post("/jobs/:id/executions/:eid/retry", jobsHandler.RetryExecution)
	admin.Delete("/jobs/:id", jobsHandler.DeleteJob)

	admin.Get("/tools", toolsHandler.ListTools)
	admin.Post("/tools", toolsHandler.CreateTool)
	admin.Put("/tools/:id", toolsHandler.UpdateTool)
	admin.Delete("/tools/:id", toolsHandler.DeleteTool)
	admin.Get("/tools/:id/ping", toolsHandler.PingTool)

	admin.Get("/logs/config", logsHandler.GetLogConfig)
	admin.Put("/logs/config", logsHandler.UpdateLogConfig)
	// GET /admin/logs/stream (SSE) is intentionally not mounted: its handler
	// never returns, so an in-process call would hang the test binary.
	admin.Get("/logs", logsHandler.ListLogs)
	admin.Post("/logs/cleanup", logsHandler.CleanupLogs)
	admin.Get("/audit", logsHandler.ListAuditLogs)

	admin.Get("/legal", legalHandler.AdminList)
	admin.Post("/legal", legalHandler.AdminCreate)
	admin.Put("/legal/:id", legalHandler.AdminUpdate)
	admin.Delete("/legal/:id", legalHandler.AdminDelete)

	admin.Get("/security", securityHandler.ListSettings)
	admin.Put("/security/:key", securityHandler.UpdateSetting)

	admin.Get("/config/env", envConfigHandler.GetEnvStatus)
	admin.Get("/config/export", envConfigHandler.ExportEnv)
	admin.Post("/config/import", envConfigHandler.ImportEnv)

	return app
}
