package main

import (
	"bytes"
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	// Registers the "postgres" driver checkPostgres opens. Without it every
	// PostgreSQL probe fails with "unknown driver".
	_ "github.com/lib/pq"

	kitmetrics "github.com/afa/blueprint/kit/metrics"
)

//go:embed dashboard.html
var dashboardHTML string

var httpDotHTML = template.Must(template.New("dashboard").Parse(dashboardHTML))

type CheckType int

const (
	TypeCritical CheckType = iota
	TypeDegraded
	TypeAlert
	TypeInfo
)

type CheckStatus int

const (
	StatusUnknown CheckStatus = iota
	StatusUp
	StatusDown
)

type HealthCheck struct {
	Name    string      `json:"name"`
	Type    string      `json:"type"`
	Status  string      `json:"status"`
	Message string      `json:"message,omitempty"`
	Details interface{} `json:"details,omitempty"`
}

type HealthResponse struct {
	Status    string        `json:"status"`
	Timestamp string        `json:"timestamp"`
	Uptime    string        `json:"uptime"`
	Cached    bool          `json:"cached"`
	Checks    []HealthCheck `json:"checks"`
}

var (
	startTime  = time.Now()
	lastStatus string
	cfg        config

	// The probe table, the kind of each probe, and the checker built from them
	// in main. The handler serves the cached report the checker holds.
	healthProbes []probe
	probeKinds   map[string]string
	checker      *kitmetrics.Checker
)

// reportTTL is how long a report is served before the next caller triggers a new
// round of checks, and roundTimeout the deadline of one round.
const (
	reportTTL    = 15 * time.Second
	roundTimeout = 10 * time.Second
)

type config struct {
	DBURL            string
	RedisURL         string
	APIURL           string
	SMTPHost         string
	SMTPPort         string
	TelegramBotToken string
	TelegramAPIURL   string
	BackupPath       string
	DiskThreshold    int
}

func loadConfig() config {
	return config{
		DBURL:            getEnv("DATABASE_URL", "postgres://localhost:5432/db"),
		RedisURL:         getEnv("REDIS_URL", "redis://localhost:6379"),
		APIURL:           getEnv("API_URL", "http://localhost:8080"),
		SMTPHost:         getEnv("SMTP_HOST", "localhost"),
		SMTPPort:         getEnv("SMTP_PORT", "587"),
		TelegramBotToken: getEnv("TELEGRAM_BOT_TOKEN", ""),
		TelegramAPIURL:   getEnv("TELEGRAM_API_URL", "https://api.telegram.org"),
		BackupPath:       getEnv("BACKUP_PATH", "/backups"),
		DiskThreshold:    getEnvInt("DISK_THRESHOLD", 20),
	}
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func getEnvInt(key string, defaultValue int) int {
	if value := os.Getenv(key); value != "" {
		if v, err := strconv.Atoi(value); err == nil {
			return v
		}
	}
	return defaultValue
}

// probeHTTP is the client the network probes use. http.Get has no deadline of
// its own, so a provider that accepts the connection and never answers would
// hold the probe — and the health report — open.
var probeHTTP = &http.Client{Timeout: 5 * time.Second}

// probe is one service check of this binary, adapted to the kit checker. kind is
// the check type this binary has always published ("critical", "degraded",
// "alert" or "info"); name is the check name published in the report.
type probe struct {
	name  string
	kind  string
	check kitmetrics.Check
}

func newProbe(name, kind string, run func() HealthCheck) probe {
	return probe{
		name: name,
		kind: kind,
		check: kitmetrics.Check{
			Name:     name,
			Critical: kind == "critical",
			// The probe itself decides what it found; the kit only adds the
			// parallelism, the round deadline and the cached report.
			Run: func(context.Context) (kitmetrics.CheckOutcome, error) {
				row := run()
				return kitmetrics.CheckOutcome{
					Status: probeStatus(row.Status),
					Detail: row.Message,
					Meta:   row.Details,
				}, nil
			},
		},
	}
}

// probes are the checks of this binary, in the order the dashboard shows them.
func probes() []probe {
	return []probe{
		newProbe("Redis", "critical", checkRedis),
		newProbe("PostgreSQL", "critical", checkPostgres),
		newProbe("SMTP", "degraded", checkSMTP),
		newProbe("Telegram Bot", "degraded", checkTelegram),
		newProbe("Disk", "alert", checkDisk),
		newProbe("Memory", "info", checkMemory),
		newProbe("Backup", "alert", checkBackup),
		newProbe("SSL", "degraded", checkSSL),
		newProbe("Frontend", "degraded", checkFrontend),
		newProbe("API", "critical", checkAPI),
	}
}

// probeStatus maps the status string a probe reports onto the kit's verdict.
func probeStatus(status string) kitmetrics.Status {
	switch status {
	case "down":
		return kitmetrics.StatusDown
	case "unknown":
		return kitmetrics.StatusUnknown
	default:
		return kitmetrics.StatusUp
	}
}

// rowStatus is the inverse of probeStatus, so the response keeps the strings its
// consumers parse. A degraded verdict is not "up": it maps to "down".
func rowStatus(status kitmetrics.Status) string {
	switch status {
	case kitmetrics.StatusUp:
		return "up"
	case kitmetrics.StatusUnknown:
		return "unknown"
	default:
		return "down"
	}
}

// rowsFromReport turns a cached report into the rows the dashboard and the JSON
// consumers have always seen.
func rowsFromReport(report kitmetrics.Report) []HealthCheck {
	rows := make([]HealthCheck, 0, len(report.Checks))
	for _, check := range report.Checks {
		rows = append(rows, HealthCheck{
			Name:    check.Name,
			Type:    probeKinds[check.Name],
			Status:  rowStatus(check.Status),
			Message: check.Detail,
			Details: check.Meta,
		})
	}
	return rows
}

// overallStatus words the aggregate verdict the way this binary publishes it.
func overallStatus(status kitmetrics.Status) string {
	switch status {
	case kitmetrics.StatusDown:
		return "unhealthy"
	case kitmetrics.StatusDegraded:
		return "degraded"
	default:
		return "healthy"
	}
}

func checkRedis() HealthCheck {
	addr := strings.TrimPrefix(cfg.RedisURL, "redis://")
	if !strings.Contains(addr, ":") {
		addr += ":6379"
	}

	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return HealthCheck{Name: "Redis", Type: "critical", Status: "down", Message: err.Error()}
	}
	defer func() { _ = conn.Close() }()

	// DialTimeout only bounds the dial: without a deadline of its own, a peer
	// that accepts the connection and never answers would block the read below
	// forever.
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	if _, err := conn.Write([]byte("*1\r\n$4\r\nPING\r\n")); err != nil {
		return HealthCheck{Name: "Redis", Type: "critical", Status: "down", Message: err.Error()}
	}
	buf := make([]byte, 32)
	n, _ := conn.Read(buf)
	if n == 0 || !bytes.Contains(buf[:n], []byte("PONG")) {
		return HealthCheck{Name: "Redis", Type: "critical", Status: "down", Message: "No PONG response"}
	}

	if _, err := conn.Write([]byte("*2\r\n$6\r\nDBSIZE\r\n")); err != nil {
		return HealthCheck{Name: "Redis", Type: "critical", Status: "down", Message: err.Error()}
	}
	n, _ = conn.Read(buf)
	_ = n

	return HealthCheck{Name: "Redis", Type: "critical", Status: "up", Message: "PING + DBSIZE OK"}
}

func checkPostgres() HealthCheck {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	db, err := sql.Open("postgres", cfg.DBURL)
	if err != nil {
		return HealthCheck{Name: "PostgreSQL", Type: "critical", Status: "down", Message: err.Error()}
	}
	defer func() { _ = db.Close() }()

	if err := db.PingContext(ctx); err != nil {
		return HealthCheck{Name: "PostgreSQL", Type: "critical", Status: "down", Message: err.Error()}
	}

	var count int
	err = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = 'public'").Scan(&count)
	msg := fmt.Sprintf("%d tables", count)
	if err != nil {
		msg = "connected"
	}

	return HealthCheck{Name: "PostgreSQL", Type: "critical", Status: "up", Message: msg}
}

func checkSMTP() HealthCheck {
	addr := net.JoinHostPort(cfg.SMTPHost, cfg.SMTPPort)
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return HealthCheck{Name: "SMTP", Type: "degraded", Status: "down", Message: err.Error()}
	}
	defer func() { _ = conn.Close() }()
	return HealthCheck{Name: "SMTP", Type: "degraded", Status: "up", Message: "TCP dial OK"}
}

func checkTelegram() HealthCheck {
	if cfg.TelegramBotToken == "" {
		return HealthCheck{Name: "Telegram Bot", Type: "degraded", Status: "down", Message: "No token configured"}
	}

	url := fmt.Sprintf("%s/bot%s/getMe", cfg.TelegramAPIURL, cfg.TelegramBotToken)
	resp, err := probeHTTP.Get(url)
	if err != nil {
		return HealthCheck{Name: "Telegram Bot", Type: "degraded", Status: "down", Message: err.Error()}
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != 200 {
		return HealthCheck{Name: "Telegram Bot", Type: "degraded", Status: "down", Message: fmt.Sprintf("HTTP %d", resp.StatusCode)}
	}

	return HealthCheck{Name: "Telegram Bot", Type: "degraded", Status: "up", Message: "Bot info retrieved"}
}

func checkDisk() HealthCheck {
	var statfs syscall.Statfs_t
	err := syscall.Statfs("/", &statfs)
	if err != nil {
		return HealthCheck{Name: "Disk", Type: "alert", Status: "unknown", Message: err.Error()}
	}

	available := int64(statfs.Bavail)
	total := int64(statfs.Blocks)
	usedPercent := 100 - int((float64(available)/float64(total))*100)
	threshold := cfg.DiskThreshold

	status := "up"
	if usedPercent > (100 - threshold) {
		status = "down"
	}

	return HealthCheck{
		Name:    "Disk",
		Type:    "alert",
		Status:  status,
		Message: fmt.Sprintf("%d%% used", usedPercent),
		Details: map[string]int64{"used_percent": int64(usedPercent), "total_gb": total / 1_000_000_000, "available_gb": available / 1_000_000_000},
	}
}

func checkMemory() HealthCheck {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)

	used := m.Alloc / 1024 / 1024
	total := m.Sys / 1024 / 1024

	return HealthCheck{
		Name:    "Memory",
		Type:    "info",
		Status:  "up",
		Message: fmt.Sprintf("%d MB / %d MB", used, total),
		Details: map[string]uint64{"alloc_mb": m.Alloc / 1024 / 1024, "sys_mb": m.Sys / 1024 / 1024, "total_alloc_mb": m.TotalAlloc / 1024 / 1024},
	}
}

func checkBackup() HealthCheck {
	path := cfg.BackupPath
	if path == "" {
		return HealthCheck{Name: "Backup", Type: "alert", Status: "down", Message: "No backup path configured"}
	}

	cmd := exec.Command("sh", "-c", fmt.Sprintf("ls -t %s/*.dump.gz 2>/dev/null | head -1", path))
	out, err := cmd.Output()
	if err != nil {
		return HealthCheck{Name: "Backup", Type: "alert", Status: "down", Message: "No backup found"}
	}

	filePath := strings.TrimSpace(string(out))
	if filePath == "" {
		return HealthCheck{Name: "Backup", Type: "alert", Status: "down", Message: "No .dump.gz files"}
	}

	cmd = exec.Command("sh", "-c", fmt.Sprintf("stat -c %%Y %s", filePath))
	out, err = cmd.Output()
	if err != nil {
		return HealthCheck{Name: "Backup", Type: "alert", Status: "down", Message: "Cannot read file time"}
	}

	unixTime, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return HealthCheck{Name: "Backup", Type: "alert", Status: "down", Message: "Cannot parse file time"}
	}

	age := time.Since(time.Unix(unixTime, 0)).Hours()
	status := "up"
	if age > 25 {
		status = "down"
	}

	return HealthCheck{Name: "Backup", Type: "alert", Status: status, Message: fmt.Sprintf("%.1fh old", age), Details: map[string]interface{}{"age_hours": age, "file": filePath}}
}

func checkSSL() HealthCheck {
	conn, err := net.DialTimeout("tcp", ":443", 5*time.Second)
	if err != nil {
		return HealthCheck{Name: "SSL", Type: "degraded", Status: "down", Message: err.Error()}
	}
	defer func() { _ = conn.Close() }()
	return HealthCheck{Name: "SSL", Type: "degraded", Status: "up", Message: "TCP dial :443 OK"}
}

func checkFrontend() HealthCheck {
	paths := []string{"../frontend/dist/index.html", "frontend/dist/index.html", "/app/frontend/dist/index.html"}
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			return HealthCheck{Name: "Frontend", Type: "degraded", Status: "up", Message: "dist/index.html exists"}
		}
	}
	return HealthCheck{Name: "Frontend", Type: "degraded", Status: "down", Message: "dist/index.html not found"}
}

func checkAPI() HealthCheck {
	resp, err := probeHTTP.Get(cfg.APIURL + "/health")
	if err != nil {
		return HealthCheck{Name: "API", Type: "critical", Status: "down", Message: err.Error()}
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 500 {
		return HealthCheck{Name: "API", Type: "critical", Status: "down", Message: fmt.Sprintf("HTTP %d", resp.StatusCode)}
	}

	return HealthCheck{Name: "API", Type: "critical", Status: "up", Message: fmt.Sprintf("HTTP %d", resp.StatusCode)}
}

func sendTelegramAlert(newStatus string) {
	if cfg.TelegramBotToken == "" {
		return
	}

	msg := fmt.Sprintf("🔴 Health Monitor Alert: Status changed to *%s*", newStatus)
	url := fmt.Sprintf("%s/bot%s/sendMessage?text=%s&chat_id=%s", cfg.TelegramAPIURL, cfg.TelegramBotToken, msg, os.Getenv("TELEGRAM_CHAT_ID"))
	resp, err := probeHTTP.Get(url)
	if err != nil {
		return
	}
	defer func() { _ = resp.Body.Close() }()
}

func healthHandler(w http.ResponseWriter, r *http.Request) {
	// The report is served from the cache: a request that arrives while it is
	// fresh runs no probe at all, which is what keeps a load balancer polling
	// this endpoint from doing the work of ten checks.
	report := checker.Report(r.Context())
	checks := rowsFromReport(report)
	status := overallStatus(report.Status)

	if r.URL.Query().Get("format") == "json" {
		w.Header().Set("Content-Type", "application/json")
		if status == "unhealthy" {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_ = json.NewEncoder(w).Encode(HealthResponse{
			Status:    status,
			Timestamp: report.CheckedAt.Format(time.RFC3339),
			Uptime:    time.Since(startTime).String(),
			Cached:    report.Cached,
			Checks:    checks,
		})
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if status == "unhealthy" {
		w.WriteHeader(http.StatusServiceUnavailable)
	}

	data := struct {
		Status    string
		Timestamp string
		Uptime    string
		Checks    []HealthCheck
	}{
		Status:    status,
		Timestamp: report.CheckedAt.Format("2006-01-02 15:04:05"),
		Uptime:    time.Since(startTime).String(),
		Checks:    checks,
	}

	_ = httpDotHTML.Execute(w, data)
}

func main() {
	cfg = loadConfig()

	healthProbes = probes()
	probeKinds = make(map[string]string, len(healthProbes))
	checks := make([]kitmetrics.Check, 0, len(healthProbes))
	for _, p := range healthProbes {
		probeKinds[p.name] = p.kind
		checks = append(checks, p.check)
	}
	var err error
	checker, err = kitmetrics.NewChecker(kitmetrics.CheckerConfig{
		Checks:  checks,
		TTL:     reportTTL,
		Timeout: roundTimeout,
		OnError: func(result kitmetrics.CheckResult) {
			fmt.Printf("health: %s is %s: %s\n", result.Name, result.Status, result.Detail)
		},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "health: %v\n", err)
		os.Exit(1)
	}

	go func() {
		for {
			time.Sleep(60 * time.Second)
			// Refreshing here keeps the cached report warm, so the alert and the
			// requests share one round of checks.
			report := checker.Refresh(context.Background())
			newStatus := overallStatus(report.Status)
			if lastStatus != "" && lastStatus != newStatus && (newStatus == "degraded" || newStatus == "unhealthy") {
				sendTelegramAlert(newStatus)
			}
			lastStatus = newStatus
		}
	}()

	http.HandleFunc("/", healthHandler)
	fmt.Println("Health monitor started on :8081")
	_ = http.ListenAndServe(":8081", nil)
}
