// Blueprint API — Full-stack starter kit
//
// @title           Blueprint API
// @version         1.0.0
// @description     Full-stack starter kit with Go + Fiber backend and Vue 3 frontend.
// @termsOfService  https://github.com/afa/blueprint

// @contact.name   Blueprint Maintainer
// @contact.url    https://github.com/afa/blueprint

// @license.name  MIT
// @license.url   https://github.com/afa/blueprint/blob/main/LICENSE

// @host      localhost:8080
// @BasePath  /api/v1

// @securityDefinitions.apikey BearerAuth
// @in                         header
// @name                       Authorization
// @description               JWT token (Bearer <token>)
package main

import (
	c "context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	_ "net/http/pprof" // registers /debug/pprof/* on http.DefaultServeMux
	"os"
	"os/signal"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	swaggerdocs "github.com/afa/blueprint/backend/docs/swagger"
	"github.com/gofiber/contrib/swagger"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	stripe "github.com/stripe/stripe-go/v82"
	"github.com/valyala/fasthttp/fasthttpadaptor"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/internal/handlers"
	"github.com/afa/blueprint/backend/internal/infrastructure"
	"github.com/afa/blueprint/backend/internal/infrastructure/storage"
	"github.com/afa/blueprint/backend/migrations"
	"github.com/afa/blueprint/backend/pkg/config"
	"github.com/afa/blueprint/backend/pkg/database"
	bpemail "github.com/afa/blueprint/backend/pkg/email"
	"github.com/afa/blueprint/backend/pkg/llm"
	applog "github.com/afa/blueprint/backend/pkg/logger"
	"github.com/afa/blueprint/backend/pkg/metrics"
	"github.com/afa/blueprint/backend/pkg/middleware"
	"github.com/afa/blueprint/backend/pkg/notify"
	kitmetrics "github.com/afa/blueprint/kit/metrics"
	kitstorage "github.com/afa/blueprint/kit/storage"
)

// shutdownTimeout bounds a graceful shutdown: in-flight requests and
// background workers get this long to finish before the process exits.
const shutdownTimeout = 15 * time.Second

// Build metadata, overridable at link time:
//
//	go build -ldflags "-X main.buildVersion=1.2.3 -X main.buildSHA=$(git rev-parse HEAD) -X main.buildDate=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
//
// Every value falls back to the VCS stamps the Go toolchain embeds, so a plain
// `go build` still answers /version with the real revision.
var (
	buildVersion = ""
	buildSHA     = ""
	buildDate    = ""
)

// resolveBuildInfo returns the version, commit SHA and build date of this
// binary, preferring ldflags, then build info, then "dev"/"unknown".
func resolveBuildInfo() (version, sha, date string) {
	version, sha, date = buildVersion, buildSHA, buildDate
	if info, ok := debug.ReadBuildInfo(); ok {
		if version == "" && info.Main.Version != "" && info.Main.Version != "(devel)" {
			version = info.Main.Version
		}
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				if sha == "" {
					sha = setting.Value
				}
			case "vcs.time":
				if date == "" {
					date = setting.Value
				}
			}
		}
	}
	if version == "" {
		version = "dev"
	}
	if sha == "" {
		sha = "unknown"
	}
	if date == "" {
		date = "unknown"
	}
	return version, sha, date
}

// newBlobStore builds the two-phase, content-addressed store for the
// configured backend, plus the local upload handler that serves the presigned
// PUTs. It mirrors the legacy single-shot factory so both storage surfaces read
// the same configuration.
func newBlobStore(cfg *config.Config, backend string) (*kitstorage.BlobStore, http.Handler, error) {
	var (
		store         domain.ObjectStore
		uploadHandler http.Handler
		err           error
	)
	if backend == "s3" {
		store, err = kitstorage.NewS3Store(kitstorage.S3Config{
			Bucket:          cfg.StorageS3Bucket,
			Region:          cfg.StorageS3Region,
			AccessKeyID:     cfg.StorageS3AccessKeyID,
			SecretAccessKey: cfg.StorageS3SecretAccessKey,
			Endpoint:        cfg.StorageS3Endpoint,
			UsePathStyle:    cfg.StorageS3UsePathStyle,
		})
	} else {
		root := cfg.StorageLocalPath
		if root == "" {
			root = cfg.UploadDir
		}
		if root == "" {
			root = "./uploads"
		}
		local, lerr := kitstorage.NewLocalStore(kitstorage.LocalConfig{
			Root:       root,
			BaseURL:    cfg.StorageURLPrefix,
			SigningKey: []byte(cfg.StorageSigningKey),
		})
		if lerr != nil {
			return nil, nil, lerr
		}
		store, uploadHandler = local, local.Handler()
	}
	if err != nil {
		return nil, nil, err
	}
	blobs, err := kitstorage.NewBlobStore(store, kitstorage.BlobConfig{})
	return blobs, uploadHandler, err
}

// versionHandler serves the resolved build metadata at /version.
func versionHandler() fiber.Handler {
	return func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{
			"version":    buildVersion,
			"sha":        buildSHA,
			"build_date": buildDate,
		})
	}
}

func main() {
	cfg := config.Load()

	// Insecure-boot gate: production refuses the template defaults (JWT
	// secret, database credentials, non-TLS frontend URL) with an explicit
	// message instead of serving traffic with published secrets. Development
	// and CI are unaffected.
	if err := cfg.Validate(); err != nil {
		log.Fatalf("Refusing to start: %v", err)
	}

	buildVersion, buildSHA, buildDate = resolveBuildInfo()

	// Lifecycle context — cancelled on SIGINT/SIGTERM. Background workers take
	// it and stop when it is done; the HTTP server drains in-flight requests.
	ctx, stop := signal.NotifyContext(c.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Background workers started below join this group so shutdown can wait
	// for them to finish before the process exits.
	var backgroundWorkers sync.WaitGroup

	// Stripe
	stripe.Key = cfg.StripeKey

	// Database
	pool, err := database.NewPool(cfg.DBURL)
	if err != nil {
		log.Fatalf("DB connection failed: %v", err)
	}
	defer pool.Close()
	log.Println("Connected to PostgreSQL")

	// Migrations
	if err := database.RunMigrations(migrations.FS, cfg.DBMURL); err != nil {
		pool.Close()
		log.Fatalf("Migrations failed: %v", err)
	}
	log.Println("Migrations applied")

	// Redis (optional — continue if not available)
	rdb, err := database.NewRedisClient(cfg.RedisURL)
	if err != nil {
		log.Printf("Redis not available: %v (continuing without cache)", err)
	} else {
		log.Println("Connected to Redis")
	}

	// Sentry (optional): without SENTRY_DSN the reporter is nil and every
	// capture is a no-op, so the app runs normally.
	sentry, err := middleware.NewSentry(middleware.SentryConfig{
		DSN:         cfg.SentryDSN,
		Environment: cfg.SentryEnvironment,
		Release:     buildVersion + "@" + buildSHA,
	})
	if err != nil {
		log.Printf("Sentry disabled: %v", err)
		sentry = nil
	}
	if sentry.Enabled() {
		log.Printf("Sentry enabled (environment=%s)", cfg.SentryEnvironment)
	}

	// Fiber app
	app := fiber.New(fiber.Config{
		// Every error the app returns is turned into a response here.
		ErrorHandler: handlers.ErrorHandler,
	})

	// Drain bookkeeping: shutdown closes the listener and waits for the
	// requests already inside to finish before Fiber's shutdown runs, because
	// fasthttp cancels in-flight request contexts the moment it is asked to
	// shut down. Requests that arrive during the drain window are refused so
	// the wait stays bounded.
	var (
		inFlight    atomic.Int64
		drainSignal = make(chan struct{})
	)
	app.Use(func(c *fiber.Ctx) error {
		select {
		case <-drainSignal:
			return fiber.NewError(fiber.StatusServiceUnavailable, "server is shutting down")
		default:
		}
		inFlight.Add(1)
		defer inFlight.Add(-1)
		return c.Next()
	})

	app.Use(recover.New())
	// Correlation first, so the id is in Locals before anything logs it, and
	// Sentry wraps the rest of the chain to capture 5xx errors and panics.
	app.Use(middleware.RequestID())
	app.Use(middleware.SentryMiddleware(sentry))
	app.Use(logger.New())
	app.Use(cors.New(cors.Config{
		AllowOrigins:     cfg.FrontendURL + ", http://localhost:5173, http://localhost:3000, http://localhost, https://*.ngrok-free.app, https://*.ngrok-free.dev",
		AllowCredentials: true,
		AllowHeaders:     "Origin, Content-Type, Accept, Authorization",
	}))

	// Security headers and request size limit
	app.Use(middleware.SecurityHeaders())
	app.Use(middleware.RequestSizeLimit(cfg.MaxRequestBodyMB * 1024 * 1024))
	// Per-route body ceilings (FEAT-016), decided from the request path in
	// fasthttp's HeaderReceived hook — before a single body byte is read.
	// MAX_REQUEST_BODY_MB stays the global ceiling that clamps every route.
	middleware.InstallRouteBodyLimits(app, middleware.DefaultBodyLimits(cfg.StorageURLPrefix), cfg.MaxRequestBodyMB*1024*1024)

	// Prometheus metrics middleware
	app.Use(middleware.PrometheusMiddleware())

	// General API rate limit
	app.Use(middleware.RateLimit(rdb, middleware.RateLimitConfig{
		Max:     cfg.RateLimitAPI,
		Window:  time.Minute,
		KeyFunc: middleware.KeyByIP,
	}))

	// Prometheus metrics endpoint
	app.Get("/metrics", func(c *fiber.Ctx) error {
		handler := promhttp.Handler()
		fasthttpHandler := fasthttpadaptor.NewFastHTTPHandler(handler)
		fasthttpHandler(c.Context())
		return nil
	})

	// Swagger UI (non-production only)
	if cfg.Env != "production" {
		app.Get("/swagger/*", swagger.New(swagger.Config{
			BasePath:    "/",
			FilePath:    "swagger.json",
			FileContent: []byte(swaggerdocs.SwaggerInfo.ReadDoc()),
			Path:        "/swagger",
		}))
	}

	// Version — build metadata from ldflags with the VCS stamps as fallback;
	// the frontend compares its own injected SHA against this one.
	app.Get("/version", versionHandler())

	// Health check
	app.Get("/healthz", func(c *fiber.Ctx) error {
		if err := pool.Ping(c.Context()); err != nil {
			log.Printf("healthz: database ping failed: %v", err)
			return c.Status(503).JSON(fiber.Map{"db": "down"})
		}
		result := fiber.Map{"db": "ok"}
		if rdb != nil {
			if err := rdb.Ping(c.Context()).Err(); err != nil {
				result["redis"] = "down"
			} else {
				result["redis"] = "ok"
			}
		}
		return c.JSON(result)
	})

	// Storage backend (local or s3)
	resolvedBackend := cfg.StorageBackend
	if resolvedBackend == "" {
		resolvedBackend = "local"
	}
	storageBackend, err := storage.NewFromConfig(ctx, cfg)
	if err != nil {
		log.Fatalf("Storage init failed: %v", err)
	}
	log.Printf("Storage backend: %s", resolvedBackend)

	// Two-phase object storage (FEAT-028/029/030) injected into the admin
	// upload flow. Built from the same cfg as the legacy single-shot storage.
	blobStore, uploadHandler, err := newBlobStore(cfg, resolvedBackend)
	if err != nil {
		log.Fatalf("Object storage init failed: %v", err)
	}
	// Malware scan at upload commit (FEAT-017). CLAMAV_ADDR empty -> NoOp, so an
	// unconfigured deployment behaves exactly as before.
	scannedBlobs := storage.NewScannedBlobStore(blobStore, storage.NewScanner(storage.ScanConfig{Addr: cfg.ClamAVAddr}))

	// Repositories
	userRepo := infrastructure.NewUserRepo(pool)
	flagRepo := infrastructure.NewFeatureFlagRepo(pool)
	waitlistRepo := infrastructure.NewWaitlistRepo(pool)
	bannerRepo := infrastructure.NewBannerRepo(pool)
	linktreeRepo := infrastructure.NewLinktreeRepo(pool)
	brandKitRepo := infrastructure.NewBrandKitRepo(pool)
	emailGroupRepo := infrastructure.NewEmailGroupRepo(pool)
	emailSubRepo := infrastructure.NewEmailSubscriptionRepo(pool)
	userGroupRepo := infrastructure.NewUserGroupRepo(pool)
	productRepo := infrastructure.NewProductRepo(pool)
	categoryRepo := infrastructure.NewCategoryRepo(pool)
	orderRepo := infrastructure.NewOrderRepo(pool)
	couponRepo := infrastructure.NewCouponRepo(pool)
	pixConfigRepo := infrastructure.NewPixConfigRepo(pool)
	securitySettingsRepo := infrastructure.NewSecuritySettingRepo(pool)
	profileRepo := infrastructure.NewUserProfileRepo(pool)

	// Derived gauges (T-28 / FEAT-060). The collector materializes the gauges
	// whose value only SQL and Redis know and registers them, so /metrics
	// exposes them; the worker below refreshes them on its existing tick.
	collectorGauges := []kitmetrics.Gauge{
		{
			Name:   "blueprint_db_pool_connections",
			Help:   "Database pool connections by state",
			Domain: kitmetrics.DomainDatabase,
			Labels: []string{"state"},
			Read: func(ctx c.Context) ([]kitmetrics.Sample, error) {
				stat := pool.Stat()
				return []kitmetrics.Sample{
					{Labels: []string{"open"}, Value: float64(stat.TotalConns())},
					{Labels: []string{"idle"}, Value: float64(stat.IdleConns())},
					{Labels: []string{"in_use"}, Value: float64(stat.AcquiredConns())},
				}, nil
			},
		},
		{
			Name: "blueprint_orders_pending_total",
			Help: "Orders waiting for payment",
			Read: func(ctx c.Context) ([]kitmetrics.Sample, error) {
				var pending float64
				if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM orders WHERE status = 'pending'").Scan(&pending); err != nil {
					return nil, err
				}
				return []kitmetrics.Sample{{Value: pending}}, nil
			},
		},
		{
			Name: "blueprint_users_unverified_total",
			Help: "Registered users whose e-mail is not verified",
			Read: func(ctx c.Context) ([]kitmetrics.Sample, error) {
				var unverified float64
				if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM users WHERE email_verified = false").Scan(&unverified); err != nil {
					return nil, err
				}
				return []kitmetrics.Sample{{Value: unverified}}, nil
			},
		},
		{
			Name:   "blueprint_job_failures_24h",
			Help:   "Job executions that failed in the last 24 hours",
			Domain: kitmetrics.DomainJobs,
			Read: func(ctx c.Context) ([]kitmetrics.Sample, error) {
				var failed float64
				if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM job_executions WHERE status = 'failed' AND started_at > NOW() - INTERVAL '24 hours'").Scan(&failed); err != nil {
					return nil, err
				}
				return []kitmetrics.Sample{{Value: failed}}, nil
			},
		},
	}
	if rdb != nil {
		collectorGauges = append(collectorGauges, kitmetrics.Gauge{
			Name:   "blueprint_cache_keys_total",
			Help:   "Keys held by the cache",
			Domain: kitmetrics.DomainCache,
			Read: func(ctx c.Context) ([]kitmetrics.Sample, error) {
				size, err := rdb.DBSize(ctx).Result()
				if err != nil {
					return nil, err
				}
				return []kitmetrics.Sample{{Value: float64(size)}}, nil
			},
		})
	}
	collector, err := kitmetrics.NewCollector(kitmetrics.CollectorConfig{
		Registerer: prometheus.DefaultRegisterer,
		OnError:    func(name string, err error) { log.Printf("metrics: gauge %s: %v", name, err) },
		Gauges:     collectorGauges,
	})
	if err != nil {
		log.Fatalf("Metrics collector failed: %v", err)
	}
	// The catalog is the declared surface: the collector's gauges joined to the
	// families the shell creates. A family declared twice fails here, at boot,
	// instead of showing up twice in one scrape.
	if _, err := kitmetrics.NewCatalog(append(kitmetrics.BlueprintFamilies(), collector.Families()...)); err != nil {
		log.Fatalf("Metrics catalog failed: %v", err)
	}

	// Gauge metrics updater — a background worker that stops with the
	// lifecycle context, so shutdown does not leave a query in flight.
	backgroundWorkers.Add(1)
	go func() {
		defer backgroundWorkers.Done()
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			var count int64
			_ = pool.QueryRow(ctx, "SELECT COUNT(*) FROM users").Scan(&count)
			metrics.UsersTotal.Set(float64(count))
			_ = pool.QueryRow(ctx, "SELECT COUNT(*) FROM products WHERE is_active = true").Scan(&count)
			metrics.ProductsTotal.Set(float64(count))
			_ = pool.QueryRow(ctx, "SELECT COUNT(*) FROM blog_posts").Scan(&count)
			metrics.BlogPostsTotal.Set(float64(count))
			_ = pool.QueryRow(ctx, "SELECT COUNT(*) FROM waitlist").Scan(&count)
			metrics.WaitlistTotal.Set(float64(count))
			collector.Refresh(ctx)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()

	// Handlers
	authHandler := handlers.NewAuthHandler(userRepo, flagRepo, securitySettingsRepo, rdb, cfg, bpemail.NewNotifier(rdb))
	// The panel owns the live config store; the handlers that must obey a runtime
	// edit share that same store (T-50 hot-swap).
	envConfigHandler := handlers.NewEnvConfigHandler(securitySettingsRepo, flagRepo, cfg)
	cfgStore := envConfigHandler.ConfigStore()
	userHandler := handlers.NewUserHandler(userRepo, profileRepo, securitySettingsRepo, cfgStore)
	securityHandler := handlers.NewSecurityHandler(securitySettingsRepo)
	flagHandler := handlers.NewFeatureFlagHandler(flagRepo)
	waitlistHandler := handlers.NewWaitlistHandler(waitlistRepo)
	adminHandler := handlers.NewAdminHandler(userRepo, bannerRepo, linktreeRepo, brandKitRepo, emailGroupRepo, emailSubRepo, userGroupRepo, storageBackend, scannedBlobs, cfg)
	storeHandler := handlers.NewStoreHandler(productRepo, categoryRepo, orderRepo, couponRepo, cfg)
	couponHandler := handlers.NewCouponHandler(couponRepo)
	paymentHandler := handlers.NewPaymentHandler(orderRepo, userRepo, pixConfigRepo, cfgStore, storageBackend)
	// Alertmanager webhook (T-29 / FEAT-063). The handler fails closed when
	// ALERT_WEBHOOK_TOKEN is unset, so an unconfigured stack never accepts alerts.
	alertsHandler := handlers.NewAlertsHandler(cfg)
	blogRepo := infrastructure.NewBlogRepo(pool)
	blogHandler := handlers.NewBlogHandler(blogRepo, cfg, storageBackend)
	cronJobRepo := infrastructure.NewCronJobRepo(pool)
	jobExecRepo := infrastructure.NewJobExecutionRepo(pool)
	toolRepo := infrastructure.NewAdminToolRepo(pool)
	auditLogRepo := infrastructure.NewAuditLogRepo(pool)
	appLogRepo := infrastructure.NewAppLogRepo(pool)
	logConfigRepo := infrastructure.NewLogConfigRepo(pool)

	// Structured logger
	appLogger := applog.New(appLogRepo, "server")
	appLogger.Info(ctx, "Server starting", map[string]interface{}{"port": cfg.Port})
	app.Use(middleware.AppLog(appLogRepo))

	// Impersonation state lives in Redis with a TTL; the guard that denies
	// mutating requests during an impersonation window runs ahead of every
	// route below (the stop endpoint itself stays reachable).
	impersonationStore := handlers.NewImpersonationStore(rdb, 0)
	app.Use(handlers.DenyImpersonatedWrites(impersonationStore))

	// Job registry + handler
	jobRegistry := handlers.NewJobRegistry()
	jobRegistry.Register("system.noop", func(_ c.Context) (json.RawMessage, error) {
		payload, _ := json.Marshal(map[string]interface{}{
			"ok":          true,
			"executed_at": time.Now().UTC(),
		})
		return payload, nil
	})
	jobRegistry.Register("logs.cleanup", func(ctx c.Context) (json.RawMessage, error) {
		logCfg, err := logConfigRepo.Get(ctx)
		if err != nil {
			return nil, err
		}
		deleted, err := appLogRepo.Cleanup(ctx, logCfg.RetentionDays)
		if err != nil {
			return nil, err
		}
		payload, _ := json.Marshal(map[string]interface{}{
			"deleted":        deleted,
			"retention_days": logCfg.RetentionDays,
		})
		return payload, nil
	})
	// Materialized view refresh (T-20 / FEAT-035). refresh_materialized_view is
	// the SQL function migration 025 installs: it refreshes CONCURRENTLY (a
	// reader keeps the previous snapshot and is never blocked) and its verdict
	// is "refreshed", "fresh" (inside the minimum interval) or "locked"
	// (another refresh holds that view). The scheduler's overlap guard keeps one
	// refresh per view in flight and backs off when a view fails.
	jobRegistry.Register("views.refresh", handlers.MaterializedViewRefreshJob(
		func(ctx c.Context, view string, minInterval time.Duration) (string, error) {
			var verdict string
			if err := pool.QueryRow(ctx,
				"SELECT refresh_materialized_view($1, $2)", view, minInterval).Scan(&verdict); err != nil {
				return "", err
			}
			return verdict, nil
		},
		[]string{"mv_orders_daily", "mv_users_by_tenant"},
		time.Minute,
	))

	// The same refresh as a scheduled job, for deployments that want the DB to
	// own the schedule. Registration alone is inert: it needs a cron_jobs row
	// (name 'metrics-collect', handler 'metrics.collect'), which needs a
	// migration number of its own.
	jobRegistry.Register("metrics.collect", handlers.MetricsCollectorJob(collector))

	// Object storage GC (T-16 / FEAT-026). Only the two transient prefixes are
	// swept: public/ is deliberately out of scope, nothing counts references
	// there yet.
	jobRegistry.Register("storage.gc", handlers.StorageGCJob(
		storage.NewGarbageCollector(blobStore.Store(), []string{"incoming/", "quarantine/"}, 24*time.Hour).Sweep))

	// Notification recovery sweep (T-22 / FEAT-042). At-most-once records a send
	// that failed, or a worker that died mid-send, instead of retrying it; this
	// job reads those receipts back so they reach the job history. It never
	// re-sends a notification.
	jobRegistry.Register("notify.recovery", handlers.NotificationRecoveryJob(notify.NewStore(pool), time.Hour))

	jobsHandler := handlers.NewJobsHandler(cronJobRepo, jobExecRepo, jobRegistry)
	if err := jobsHandler.StartScheduler(ctx); err != nil {
		log.Printf("Failed to start job scheduler: %v", err)
	}

	// Tools + Logs + Legal handlers
	toolsHandler := handlers.NewToolsHandler(toolRepo, cfg)
	logsHandler := handlers.NewLogsHandler(appLogRepo, auditLogRepo, logConfigRepo)
	legalRepo := infrastructure.NewLegalPageRepo(pool)
	legalHandler := handlers.NewLegalHandler(legalRepo)

	// One-shot confirmation tokens for destructive admin operations. Held in
	// memory only (never persisted) with a TTL, so a restart invalidates them.
	confirmationHandler := handlers.NewConfirmationHandler(handlers.NewConfirmationStore(0))

	impersonationHandler := handlers.NewImpersonationHandler(impersonationStore, auditLogRepo, userRepo)
	viewerHandler := handlers.NewViewerHandler(handlers.NewShareLinkStore(rdb, 0), orderRepo)

	// Versioned public API (T-05 / FEAT-007): the store that issues a key is the
	// one that authenticates it, so issuance and auth can never disagree.
	apiKeyStore := handlers.NewPostgresAPIKeyStore(pool)
	apiKeyHandler := handlers.NewAPIKeysHandler(apiKeyStore)
	publicAPIHandler := handlers.NewPublicAPIHandler(flagRepo, bannerRepo)

	// Invites (T-06 / FEAT-008): signed token, queued e-mailed link, single-use
	// redemption. Issuance schedules the message exactly as the auth flows do —
	// the worker owns the provider.
	inviteStore := handlers.NewPostgresInviteStore(pool)
	inviteHandler := handlers.NewInvitesHandler(inviteStore, bpemail.NewNotifier(rdb), securitySettingsRepo, cfg)

	// Assistant envelope (T-26 / FEAT-056): authorization, per-user quota, tool
	// catalog and the propose-then-confirm gate. Sessions, usage and feature
	// configs live in the LLM layer's own store; an unconfirmed proposal stays in
	// memory only, which is why the confirmation token is short-lived.
	llmStore := llm.NewPGStore(pool)
	var assistantProviders []llm.Provider
	if cfg.OpenAIKey != "" {
		assistantProviders = append(assistantProviders, llm.NewOpenAIProvider(llm.OpenAIProviderConfig{
			Name:   "openai",
			APIKey: cfg.OpenAIKey,
		}))
	}
	assistantRegistry := handlers.NewAssistantRegistry()
	for _, tool := range handlers.NewBlogAssistantTools(blogRepo) {
		if err := assistantRegistry.Register(tool); err != nil {
			log.Fatalf("assistant tool catalog: %v", err)
		}
	}
	// Per-feature LLM config (migration 026): the code default below is the
	// fallback and a row in llm_feature_configs shadows it. The manager reads the
	// stored rows as it is built, so a panel override is live from boot; a store
	// failure is logged and the code default stays in effect.
	assistantConfig, err := llm.NewConfigManager(ctx, map[string]llm.FeatureConfig{
		"assistant": {Model: "gpt-4o-mini"},
	}, llmStore)
	if err != nil {
		log.Printf("assistant feature configs: %v (using the code default)", err)
	}
	assistantHandler := handlers.NewAssistant(handlers.AssistantConfig{
		Chat: llm.NewChatService(llm.ChatServiceConfig{
			Store:        llmStore,
			Orchestrator: llm.NewOrchestrator(llm.OrchestratorConfig{Providers: assistantProviders, Usage: llmStore}),
			Config:       assistantConfig,
		}),
		Tools: assistantRegistry,
		Roles: []string{"admin", "operator"},
		Quota: handlers.NewAssistantQuota(60, time.Hour),
	})

	// Routes
	api := app.Group("/api/v1")

	// Per-tier windows (FEAT-009). The limiter reads the tier RequireAuth put
	// on Locals from the access token, so it is mounted *after* RequireAuth on
	// every authenticated surface; a request that never authenticated is
	// refused by RequireAuth and never reaches it. The lifetime window is spent
	// against the durable ledger (migration 027), not Redis.
	tierLimit := middleware.TierRateLimit(rdb, middleware.TierRateLimitConfig{
		Lifetime: middleware.NewPostgresLifetimeLedger(pool),
	})

	auth := api.Group("/auth")
	auth.Post("/register",
		middleware.RateLimit(rdb, middleware.RateLimitConfig{Max: cfg.RateLimitRegister, Window: time.Hour, KeyFunc: middleware.KeyByEmail}),
		authHandler.Register)
	auth.Post("/login",
		middleware.RateLimit(rdb, middleware.RateLimitConfig{Max: cfg.RateLimitAuth, Window: time.Minute, KeyFunc: middleware.KeyByEmail}),
		authHandler.Login)
	auth.Post("/refresh", authHandler.Refresh)
	auth.Post("/logout", authHandler.Logout)
	auth.Get("/me", middleware.RequireAuth(cfg), tierLimit, authHandler.Me)
	auth.Post("/forgot-password",
		middleware.RateLimit(rdb, middleware.RateLimitConfig{Max: cfg.RateLimitForgot, Window: time.Hour, KeyFunc: middleware.KeyByEmail}),
		authHandler.ForgotPassword)
	auth.Post("/reset-password", authHandler.ResetPassword)
	// Public consumption of the verification link: the e-mail points at a GET,
	// JSON clients may POST the token instead.
	auth.Get("/verify-email", authHandler.VerifyEmail)
	auth.Post("/verify-email", authHandler.VerifyEmail)

	// User panel routes
	user := api.Group("/user", middleware.RequireAuth(cfg), tierLimit)
	user.Get("/profile", userHandler.GetProfile)
	user.Put("/profile", userHandler.UpdateProfile)
	user.Put("/password", userHandler.ChangePassword)
	user.Get("/saved-cards", userHandler.ListSavedCards)
	user.Post("/saved-cards", userHandler.CreateSetupIntent)
	user.Delete("/saved-cards/:id", userHandler.DeleteSavedCard)

	api.Get("/features", flagHandler.GetAll)
	admin := api.Group("/admin", middleware.RequireAuth(cfg), middleware.RequireRole("admin"), tierLimit)
	admin.Use(middleware.AuditLog(auditLogRepo))
	admin.Get("/features", flagHandler.GetAll)
	admin.Put("/features/:key", flagHandler.Toggle)

	// Legal pages (public)
	api.Get("/legal", legalHandler.ListActive)
	api.Get("/legal/:slug", legalHandler.GetBySlug)

	// Public content routes
	api.Get("/linktree", middleware.RequireFeature(flagRepo, "linktree_enabled"), func(fc *fiber.Ctx) error {
		items, err := linktreeRepo.List(fc.Context(), true)
		if err != nil {
			return err
		}
		return fc.JSON(items)
	})
	api.Get("/banners", middleware.RequireFeature(flagRepo, "banners_enabled"), func(fc *fiber.Ctx) error {
		items, err := bannerRepo.List(fc.Context(), true)
		if err != nil {
			return err
		}
		return fc.JSON(items)
	})
	api.Get("/brand-kit", middleware.RequireFeature(flagRepo, "brand_kit_enabled"), func(fc *fiber.Ctx) error {
		bk, err := brandKitRepo.Get(fc.Context())
		if err != nil {
			return err
		}
		return fc.JSON(bk)
	})

	api.Post("/waitlist", middleware.RequireFeature(flagRepo, "waitlist_enabled"), waitlistHandler.AddToWaitlist)
	api.Get("/waitlist", middleware.RequireAuth(cfg), middleware.RequireRole("admin"), tierLimit, waitlistHandler.GetWaitlist)

	// Admin routes (admin group already created above)
	admin.Get("/users", adminHandler.ListUsers)
	admin.Put("/users/:id/role", adminHandler.UpdateUserRole)
	admin.Delete("/users/:id", adminHandler.DeleteUser)

	// API keys for the versioned public API (T-05)
	admin.Get("/api-keys", apiKeyHandler.List)
	admin.Post("/api-keys", apiKeyHandler.Issue)
	admin.Delete("/api-keys/:id", apiKeyHandler.Revoke)

	// Invites (T-06)
	admin.Post("/invites", inviteHandler.Create)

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

	// Store — public routes
	api.Get("/products", middleware.RequireFeature(flagRepo, "store_enabled"), storeHandler.ListProducts)
	api.Get("/products/:id", middleware.RequireFeature(flagRepo, "store_enabled"), storeHandler.GetProduct)
	api.Get("/categories", middleware.RequireFeature(flagRepo, "store_enabled"), storeHandler.ListCategories)

	// Store — auth-required routes
	api.Post("/orders", middleware.RequireFeature(flagRepo, "store_enabled"), middleware.RequireAuth(cfg), tierLimit, storeHandler.CreateOrder)
	api.Get("/orders/me", middleware.RequireAuth(cfg), tierLimit, storeHandler.ListMyOrders)

	// Payments
	api.Post("/payments/stripe", middleware.RequireFeature(flagRepo, "payments_stripe"), middleware.RequireAuth(cfg), tierLimit, paymentHandler.CreateStripePayment)
	api.Post("/payments/stripe/webhook", paymentHandler.StripeWebhook)
	api.Post("/payments/pix", middleware.RequireFeature(flagRepo, "payments_pix"), middleware.RequireAuth(cfg), tierLimit, paymentHandler.CreatePixPayment)
	api.Post("/payments/pix/:order_id/receipt", middleware.RequireFeature(flagRepo, "payments_pix"), middleware.RequireAuth(cfg), tierLimit, paymentHandler.UploadPixReceipt)
	admin.Put("/orders/:id/approve-pix", paymentHandler.ApprovePixPayment)
	admin.Get("/pix-config", middleware.RequireFeature(flagRepo, "payments_pix"), paymentHandler.GetPixConfig)
	admin.Put("/pix-config", middleware.RequireFeature(flagRepo, "payments_pix"), paymentHandler.UpdatePixConfig)

	// Coupon — public validate
	api.Post("/coupons/validate", middleware.RequireFeature(flagRepo, "store_enabled"), couponHandler.ValidateCoupon)

	// Store — admin routes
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

	// Coupon — admin routes
	admin.Get("/coupons", couponHandler.AdminListCoupons)
	admin.Post("/coupons", couponHandler.AdminCreateCoupon)
	admin.Delete("/coupons/:id", couponHandler.AdminDeleteCoupon)

	// Blog — public routes
	api.Get("/blog", middleware.RequireFeature(flagRepo, "blog_enabled"), blogHandler.ListPublished)
	api.Get("/blog/rss.xml", middleware.RequireFeature(flagRepo, "blog_enabled"), blogHandler.RSSFeed)
	api.Get("/blog/atom.xml", middleware.RequireFeature(flagRepo, "blog_enabled"), blogHandler.AtomFeed)
	api.Get("/blog/:slug", middleware.RequireFeature(flagRepo, "blog_enabled"), blogHandler.GetBySlug)

	// Blog — admin routes
	admin.Get("/blog", blogHandler.AdminListPosts)
	admin.Post("/blog", blogHandler.AdminCreatePost)
	admin.Put("/blog/:id", blogHandler.AdminUpdatePost)
	admin.Delete("/blog/:id", blogHandler.AdminDeletePost)
	admin.Post("/upload", adminHandler.Upload)

	// Two-phase, content-addressed uploads (FEAT-028/029/030).
	admin.Post("/uploads/initiate", adminHandler.InitiateUpload)
	admin.Post("/uploads/commit", adminHandler.CommitUpload)
	admin.Post("/uploads/:sha256/release", adminHandler.ReleaseUpload)
	admin.Get("/uploads/:sha256", adminHandler.GetUploadStatus)
	admin.Post("/blog/ai-generate", middleware.RequireFeature(flagRepo, "ai_blog_enabled"), blogHandler.AdminAIGenerate)

	// Jobs routes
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

	// Tools routes
	admin.Get("/tools", toolsHandler.ListTools)
	admin.Post("/tools", toolsHandler.CreateTool)
	admin.Put("/tools/:id", toolsHandler.UpdateTool)
	admin.Delete("/tools/:id", toolsHandler.DeleteTool)
	admin.Get("/tools/:id/ping", toolsHandler.PingTool)

	// Logs routes
	admin.Get("/logs/config", logsHandler.GetLogConfig)
	admin.Put("/logs/config", logsHandler.UpdateLogConfig)
	admin.Get("/logs/stream", logsHandler.StreamLogs)
	admin.Get("/logs", logsHandler.ListLogs)
	admin.Post("/logs/cleanup", logsHandler.CleanupLogs)
	admin.Get("/audit", logsHandler.ListAuditLogs)

	// Legal pages admin
	admin.Get("/legal", legalHandler.AdminList)
	admin.Post("/legal", legalHandler.AdminCreate)
	admin.Put("/legal/:id", legalHandler.AdminUpdate)
	admin.Delete("/legal/:id", legalHandler.AdminDelete)

	// Security settings admin
	admin.Get("/security", securityHandler.ListSettings)
	admin.Put("/security/:key", securityHandler.UpdateSetting)

	// Destructive-operation confirmations (one-shot token, memory only)
	admin.Post("/confirmations", confirmationHandler.Issue)
	admin.Post("/confirmations/:token", confirmationHandler.Consume)

	// Impersonation (admin) — paths are fixed: DenyImpersonatedWrites compares
	// handlers.ImpersonationStopPath literally.
	admin.Post("/impersonate", impersonationHandler.Start)
	admin.Get("/impersonate", impersonationHandler.Current)
	admin.Delete("/impersonate", impersonationHandler.Stop)

	// Public share links (viewer) — no session required on the read path.
	api.Post("/share-links", middleware.RequireAuth(cfg), tierLimit, viewerHandler.CreateLink)
	api.Get("/public/viewer/:token", viewerHandler.Viewer)

	// Versioned public API — its own version namespace, authenticated by API key
	// scope instead of a session. No cookie or Authorization header is read, so a
	// machine client authenticates on the key alone.
	publicAPI := app.Group("/api/public/v1",
		middleware.RateLimit(rdb, middleware.RateLimitConfig{Max: cfg.RateLimitAPI, Window: time.Minute, KeyFunc: middleware.KeyByAPIToken}))
	publicAPI.Get("/flags", middleware.RequireAPIKeyScope(apiKeyStore, handlers.ScopeFlagsRead), publicAPIHandler.Flags)
	publicAPI.Get("/banners", middleware.RequireAPIKeyScope(apiKeyStore, handlers.ScopeBannersRead),
		middleware.RequireFeature(flagRepo, "banners_enabled"), publicAPIHandler.Banners)

	// Invite redemption — public, no session: the signed token is the credential,
	// so it is rate limited per IP like the other unauthenticated writes.
	api.Post("/invites/accept",
		middleware.RateLimit(rdb, middleware.RateLimitConfig{Max: cfg.RateLimitAuth, Window: time.Minute, KeyFunc: middleware.KeyByIP}),
		inviteHandler.Accept)

	// Assistant (T-26). The group only requires a session: the envelope authorizes
	// the caller and each tool carries its own roles.
	assistant := api.Group("/assistant", middleware.RequireAuth(cfg), tierLimit)
	assistant.Post("/sessions", assistantHandler.CreateSession)
	assistant.Get("/tools", assistantHandler.ListTools)
	assistant.Post("/sessions/:id/turns", assistantHandler.Turn)
	assistant.Post("/sessions/:id/tools/:tool", assistantHandler.CallTool)
	assistant.Post("/confirmations/:token", assistantHandler.Confirm)

	// Alertmanager webhook (T-29 / FEAT-063). Outside the /api groups on purpose:
	// an internal surface like /metrics, guarded by the shared secret the handler
	// checks and failing closed without one.
	app.Post("/internal/alerts", alertsHandler.ReceiveAlerts)

	// ENV/Config panel
	admin.Get("/config/env", envConfigHandler.GetEnvStatus)
	admin.Get("/config/export", envConfigHandler.ExportEnv)
	admin.Post("/config/import", envConfigHandler.ImportEnv)

	// Static file serving — only registered when running on the local
	// backend. For S3, file URLs are presigned and served by S3 directly,
	// so exposing the local upload dir would only leak local artifacts.
	if resolvedBackend == "local" {
		staticRoot := cfg.StorageLocalPath
		if staticRoot == "" {
			staticRoot = cfg.UploadDir
		}
		staticMount := cfg.StorageURLPrefix
		if staticMount == "" {
			staticMount = "/static"
		}
		app.Static(staticMount, staticRoot)

		if uploadHandler != nil {
			// Presigned PUTs hit the same prefix as static GETs; Static wins
			// GET, this handler serves PUT (and the reads it presigns).
			fast := fasthttpadaptor.NewFastHTTPHandler(uploadHandler)
			app.All(staticMount+"/*", func(c *fiber.Ctx) error {
				fast(c.Context())
				return nil
			})
		}
	} else {
		log.Printf("Static file serving disabled (backend=%s)", resolvedBackend)
	}

	// pprof server (separate from the API). Bind to 127.0.0.1 by default;
	// in containers set PPROF_BIND=0.0.0.0 and gate access at nginx.
	var pprofSrv *http.Server
	if cfg.PprofEnabled {
		addr := net.JoinHostPort(cfg.PprofBind, cfg.PprofPort)
		pprofSrv = &http.Server{
			Addr:              addr,
			ReadHeaderTimeout: 5 * time.Second,
		}
		go func() {
			log.Printf("pprof listening on %s (/debug/pprof/)", addr)
			if err := pprofSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("pprof server error: %v", err)
			}
		}()
	}

	log.Printf("Server starting on :%s", cfg.Port)
	ln, err := net.Listen("tcp", ":"+cfg.Port)
	if err != nil {
		pool.Close()
		log.Fatalf("Server listen failed: %v", err)
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- app.Listener(ln) }()

	select {
	case err := <-serveErr:
		// A failure before shutdown is fatal; once the lifecycle context is
		// done, the accept loop ending is our own listener being closed.
		if err != nil && ctx.Err() == nil {
			pool.Close()
			log.Fatalf("Server error: %v", err)
		}
	case <-ctx.Done():
		log.Println("Shutdown signal received, draining in-flight requests")
	}

	// Shutdown: refuse new requests, let the ones already running finish with a
	// live context, then stop the server, the job scheduler and the background
	// workers, and release the pool. Bounded by shutdownTimeout so a stuck
	// request cannot block a restart forever.
	shutdownCtx, cancelShutdown := c.WithTimeout(c.Background(), shutdownTimeout)
	defer cancelShutdown()

	close(drainSignal)
	if err := ln.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		log.Printf("Listener close: %v", err)
	}
drain:
	for inFlight.Load() > 0 {
		select {
		case <-shutdownCtx.Done():
			log.Printf("Drain deadline reached with %d request(s) still running", inFlight.Load())
			break drain
		case <-time.After(50 * time.Millisecond):
		}
	}

	if err := app.ShutdownWithContext(shutdownCtx); err != nil && !errors.Is(err, net.ErrClosed) {
		log.Printf("HTTP shutdown incomplete: %v", err)
	}
	if err := jobsHandler.Stop(shutdownCtx); err != nil {
		log.Printf("Job scheduler shutdown incomplete: %v", err)
	}
	if pprofSrv != nil {
		if err := pprofSrv.Shutdown(shutdownCtx); err != nil {
			log.Printf("pprof shutdown incomplete: %v", err)
		}
	}
	backgroundWorkers.Wait()
	pool.Close()
	log.Println("Shutdown complete")
}
