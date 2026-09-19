package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	// HTTP metrics
	HTTPRequestsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "blueprint_http_requests_total",
		Help: "Total HTTP requests",
	}, []string{"method", "path", "status"})

	HTTPRequestDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "blueprint_http_request_duration_seconds",
		Help:    "HTTP request duration",
		Buckets: prometheus.DefBuckets,
	}, []string{"method", "path"})

	// Auth metrics
	AuthLoginsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "blueprint_auth_logins_total",
		Help: "Total login attempts",
	}, []string{"status"}) // success, failed

	AuthRegistrationsTotal = promauto.NewCounter(prometheus.CounterOpts{
		Name: "blueprint_auth_registrations_total",
		Help: "Total registrations",
	})

	// Users
	UsersTotal = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "blueprint_users_total",
		Help: "Total registered users",
	})

	// Store metrics
	OrdersTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "blueprint_orders_total",
		Help: "Total orders created",
	}, []string{"status", "payment_method"})

	OrdersRevenue = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "blueprint_orders_revenue_total",
		Help: "Total revenue in cents",
	}, []string{"payment_method"})

	ProductsTotal = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "blueprint_products_total",
		Help: "Total active products",
	})

	// Blog
	BlogPostsTotal = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "blueprint_blog_posts_total",
		Help: "Total blog posts",
	})

	// Waitlist
	WaitlistTotal = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "blueprint_waitlist_total",
		Help: "Total waitlist entries",
	})

	// Rate limiting
	RateLimitHits = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "blueprint_rate_limit_hits_total",
		Help: "Rate limit hits (429 responses)",
	}, []string{"key_type"}) // ip, email

	// Errors
	AppErrorsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "blueprint_errors_total",
		Help: "Total application errors",
	}, []string{"source"})

	// Cron scheduler. A run the overlap guard or the failure backoff refused is
	// counted here under its own status, so a job that silently stops running is
	// visible next to the runs that happened.
	CronJobRunsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "blueprint_cron_job_runs_total",
		Help: "Total cron job executions by handler and outcome",
	}, []string{"handler", "status"}) // success, failed, skipped_overlap, skipped_backoff

	CronJobDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "blueprint_cron_job_duration_seconds",
		Help:    "Cron job execution duration",
		Buckets: prometheus.DefBuckets,
	}, []string{"handler"})

	// Materialized view refresh (FEAT-035): the outcome of every attempt per
	// view, including the two skips, plus the age of the last snapshot that was
	// actually rebuilt.
	MatviewRefreshTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "blueprint_matview_refresh_total",
		Help: "Materialized view refresh attempts by view and outcome",
	}, []string{"view", "status"}) // refreshed, fresh, locked, failed

	MatviewRefreshDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "blueprint_matview_refresh_duration_seconds",
		Help:    "Materialized view refresh duration",
		Buckets: prometheus.DefBuckets,
	}, []string{"view"})

	MatviewLastSuccess = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "blueprint_matview_last_success_timestamp_seconds",
		Help: "Unix timestamp of the last successful refresh per materialized view",
	}, []string{"view"})
)
