package testutil

// In-memory fakes for the repositories and external boundaries that are not
// covered by mocks.go. They mirror the observable behaviour of the Postgres
// adapters closely enough to drive the HTTP layer in-process: Create assigns
// an ID when the caller left it empty (the real column has a uuid default) and
// stamps timestamps, reads return copies, and singleton config rows return a
// zero-value row instead of an error.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/google/uuid"
)

// ---- MockSecuritySettingRepo ----

type MockSecuritySettingRepo struct {
	mu       sync.RWMutex
	settings map[string]*domain.SecuritySetting // keyed by Key
}

func NewMockSecuritySettingRepo() *MockSecuritySettingRepo {
	return &MockSecuritySettingRepo{settings: make(map[string]*domain.SecuritySetting)}
}

func (m *MockSecuritySettingRepo) GetAll(_ context.Context) ([]domain.SecuritySetting, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	all := make([]domain.SecuritySetting, 0, len(m.settings))
	for _, s := range m.settings {
		all = append(all, *s)
	}
	return all, nil
}

func (m *MockSecuritySettingRepo) GetByKey(_ context.Context, key string) (*domain.SecuritySetting, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.settings[key]
	if !ok {
		return nil, errors.New("not found")
	}
	copy := *s
	return &copy, nil
}

func (m *MockSecuritySettingRepo) Update(_ context.Context, key, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.settings[key]
	if !ok {
		return errors.New("not found")
	}
	s.Value = value
	s.UpdatedAt = time.Now()
	return nil
}

// ---- MockWaitlistRepo ----

type MockWaitlistRepo struct {
	mu      sync.RWMutex
	entries map[string]*domain.WaitlistEntry // keyed by ID
}

func NewMockWaitlistRepo() *MockWaitlistRepo {
	return &MockWaitlistRepo{entries: make(map[string]*domain.WaitlistEntry)}
}

func (m *MockWaitlistRepo) Add(_ context.Context, entry *domain.WaitlistEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if entry.ID == "" {
		entry.ID = uuid.NewString()
	}
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now()
	}
	copy := *entry
	m.entries[entry.ID] = &copy
	return nil
}

func (m *MockWaitlistRepo) ExistsByEmail(_ context.Context, email string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, e := range m.entries {
		if e.Email == email {
			return true, nil
		}
	}
	return false, nil
}

func (m *MockWaitlistRepo) List(_ context.Context) ([]domain.WaitlistEntry, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	all := make([]domain.WaitlistEntry, 0, len(m.entries))
	for _, e := range m.entries {
		all = append(all, *e)
	}
	return all, nil
}

// ---- MockBannerRepo ----

type MockBannerRepo struct {
	mu      sync.RWMutex
	banners map[string]*domain.Banner // keyed by ID
}

func NewMockBannerRepo() *MockBannerRepo {
	return &MockBannerRepo{banners: make(map[string]*domain.Banner)}
}

func (m *MockBannerRepo) List(_ context.Context, activeOnly bool) ([]domain.Banner, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	all := make([]domain.Banner, 0, len(m.banners))
	for _, b := range m.banners {
		if activeOnly && !b.IsActive {
			continue
		}
		all = append(all, *b)
	}
	return all, nil
}

func (m *MockBannerRepo) Create(_ context.Context, b *domain.Banner) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if b.ID == "" {
		b.ID = uuid.NewString()
	}
	copy := *b
	m.banners[b.ID] = &copy
	return nil
}

func (m *MockBannerRepo) Update(_ context.Context, b *domain.Banner) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.banners[b.ID]; !ok {
		return errors.New("not found")
	}
	copy := *b
	m.banners[b.ID] = &copy
	return nil
}

func (m *MockBannerRepo) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.banners, id)
	return nil
}

// ---- MockLinktreeRepo ----

type MockLinktreeRepo struct {
	mu    sync.RWMutex
	items map[string]*domain.LinktreeItem // keyed by ID
}

func NewMockLinktreeRepo() *MockLinktreeRepo {
	return &MockLinktreeRepo{items: make(map[string]*domain.LinktreeItem)}
}

func (m *MockLinktreeRepo) List(_ context.Context, activeOnly bool) ([]domain.LinktreeItem, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	all := make([]domain.LinktreeItem, 0, len(m.items))
	for _, i := range m.items {
		if activeOnly && !i.IsActive {
			continue
		}
		all = append(all, *i)
	}
	return all, nil
}

func (m *MockLinktreeRepo) Create(_ context.Context, item *domain.LinktreeItem) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if item.ID == "" {
		item.ID = uuid.NewString()
	}
	copy := *item
	m.items[item.ID] = &copy
	return nil
}

func (m *MockLinktreeRepo) Update(_ context.Context, item *domain.LinktreeItem) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.items[item.ID]; !ok {
		return errors.New("not found")
	}
	copy := *item
	m.items[item.ID] = &copy
	return nil
}

func (m *MockLinktreeRepo) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.items, id)
	return nil
}

func (m *MockLinktreeRepo) Reorder(_ context.Context, items []domain.LinktreeItem) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, item := range items {
		existing, ok := m.items[item.ID]
		if !ok {
			continue
		}
		existing.OrderIndex = item.OrderIndex
	}
	return nil
}

// ---- MockBrandKitRepo ----

type MockBrandKitRepo struct {
	mu   sync.RWMutex
	kit  *domain.BrandKit
	seen bool
}

func NewMockBrandKitRepo() *MockBrandKitRepo {
	return &MockBrandKitRepo{}
}

func (m *MockBrandKitRepo) Get(_ context.Context) (*domain.BrandKit, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if !m.seen {
		return &domain.BrandKit{}, nil
	}
	copy := *m.kit
	return &copy, nil
}

func (m *MockBrandKitRepo) Upsert(_ context.Context, bk *domain.BrandKit) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	bk.UpdatedAt = time.Now()
	copy := *bk
	m.kit, m.seen = &copy, true
	return nil
}

// ---- MockEmailGroupRepo ----

type MockEmailGroupRepo struct {
	mu     sync.RWMutex
	groups map[string]*domain.EmailGroup // keyed by ID
}

func NewMockEmailGroupRepo() *MockEmailGroupRepo {
	return &MockEmailGroupRepo{groups: make(map[string]*domain.EmailGroup)}
}

func (m *MockEmailGroupRepo) List(_ context.Context) ([]domain.EmailGroup, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	all := make([]domain.EmailGroup, 0, len(m.groups))
	for _, g := range m.groups {
		all = append(all, *g)
	}
	return all, nil
}

func (m *MockEmailGroupRepo) Create(_ context.Context, g *domain.EmailGroup) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if g.ID == "" {
		g.ID = uuid.NewString()
	}
	copy := *g
	m.groups[g.ID] = &copy
	return nil
}

func (m *MockEmailGroupRepo) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.groups, id)
	return nil
}

// ---- MockEmailSubscriptionRepo ----

type MockEmailSubscriptionRepo struct {
	mu   sync.RWMutex
	subs map[string]*domain.EmailSubscription // keyed by ID
}

func NewMockEmailSubscriptionRepo() *MockEmailSubscriptionRepo {
	return &MockEmailSubscriptionRepo{subs: make(map[string]*domain.EmailSubscription)}
}

func (m *MockEmailSubscriptionRepo) Add(_ context.Context, sub *domain.EmailSubscription) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if sub.ID == "" {
		sub.ID = uuid.NewString()
	}
	if sub.SubscribedAt.IsZero() {
		sub.SubscribedAt = time.Now()
	}
	copy := *sub
	m.subs[sub.ID] = &copy
	return nil
}

func (m *MockEmailSubscriptionRepo) ListByGroup(_ context.Context, groupID string) ([]domain.EmailSubscription, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	all := make([]domain.EmailSubscription, 0, len(m.subs))
	for _, s := range m.subs {
		if s.GroupID != nil && *s.GroupID == groupID {
			all = append(all, *s)
		}
	}
	return all, nil
}

func (m *MockEmailSubscriptionRepo) Deactivate(_ context.Context, email string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.subs {
		if s.Email == email {
			s.IsActive = false
		}
	}
	return nil
}

// ---- MockUserGroupRepo ----

type MockUserGroupRepo struct {
	mu     sync.RWMutex
	groups map[string]*domain.UserGroup // keyed by ID
}

func NewMockUserGroupRepo() *MockUserGroupRepo {
	return &MockUserGroupRepo{groups: make(map[string]*domain.UserGroup)}
}

func (m *MockUserGroupRepo) List(_ context.Context) ([]domain.UserGroup, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	all := make([]domain.UserGroup, 0, len(m.groups))
	for _, g := range m.groups {
		all = append(all, *g)
	}
	return all, nil
}

func (m *MockUserGroupRepo) Create(_ context.Context, g *domain.UserGroup) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if g.ID == "" {
		g.ID = uuid.NewString()
	}
	copy := *g
	m.groups[g.ID] = &copy
	return nil
}

func (m *MockUserGroupRepo) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.groups, id)
	return nil
}

// ---- MockCronJobRepo ----

type MockCronJobRepo struct {
	mu   sync.RWMutex
	jobs map[string]*domain.CronJob // keyed by ID
}

func NewMockCronJobRepo() *MockCronJobRepo {
	return &MockCronJobRepo{jobs: make(map[string]*domain.CronJob)}
}

func (m *MockCronJobRepo) List(_ context.Context) ([]domain.CronJob, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	all := make([]domain.CronJob, 0, len(m.jobs))
	for _, j := range m.jobs {
		all = append(all, *j)
	}
	return all, nil
}

func (m *MockCronJobRepo) FindByID(_ context.Context, id string) (*domain.CronJob, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	j, ok := m.jobs[id]
	if !ok {
		return nil, errors.New("not found")
	}
	copy := *j
	return &copy, nil
}

func (m *MockCronJobRepo) Create(_ context.Context, job *domain.CronJob) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if job.ID == "" {
		job.ID = uuid.NewString()
	}
	if job.CreatedAt.IsZero() {
		job.CreatedAt = time.Now()
	}
	copy := *job
	m.jobs[job.ID] = &copy
	return nil
}

func (m *MockCronJobRepo) Update(_ context.Context, job *domain.CronJob) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.jobs[job.ID]; !ok {
		return errors.New("not found")
	}
	copy := *job
	m.jobs[job.ID] = &copy
	return nil
}

func (m *MockCronJobRepo) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.jobs, id)
	return nil
}

func (m *MockCronJobRepo) UpdateLastRun(_ context.Context, id string, lastRun time.Time, nextRun *time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	if !ok {
		return errors.New("not found")
	}
	j.LastRunAt = &lastRun
	j.NextRunAt = nextRun
	return nil
}

// ---- MockJobExecutionRepo ----

type MockJobExecutionRepo struct {
	mu         sync.RWMutex
	executions map[string]*domain.JobExecution // keyed by ID
}

func NewMockJobExecutionRepo() *MockJobExecutionRepo {
	return &MockJobExecutionRepo{executions: make(map[string]*domain.JobExecution)}
}

func (m *MockJobExecutionRepo) Create(_ context.Context, exec *domain.JobExecution) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if exec.ID == "" {
		exec.ID = uuid.NewString()
	}
	if exec.StartedAt.IsZero() {
		exec.StartedAt = time.Now()
	}
	copy := *exec
	m.executions[exec.ID] = &copy
	return nil
}

func (m *MockJobExecutionRepo) Update(_ context.Context, exec *domain.JobExecution) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.executions[exec.ID]; !ok {
		return errors.New("not found")
	}
	copy := *exec
	m.executions[exec.ID] = &copy
	return nil
}

func (m *MockJobExecutionRepo) FindByID(_ context.Context, id string) (*domain.JobExecution, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	e, ok := m.executions[id]
	if !ok {
		return nil, errors.New("not found")
	}
	copy := *e
	return &copy, nil
}

func (m *MockJobExecutionRepo) ListByJob(_ context.Context, jobID string, offset, limit int) ([]domain.JobExecution, int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	all := make([]domain.JobExecution, 0)
	for _, e := range m.executions {
		if e.JobID == jobID {
			all = append(all, *e)
		}
	}
	total := len(all)
	if offset >= total {
		return []domain.JobExecution{}, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return all[offset:end], total, nil
}

// ---- MockAdminToolRepo ----

type MockAdminToolRepo struct {
	mu    sync.RWMutex
	tools map[string]*domain.AdminTool // keyed by ID
}

func NewMockAdminToolRepo() *MockAdminToolRepo {
	return &MockAdminToolRepo{tools: make(map[string]*domain.AdminTool)}
}

func (m *MockAdminToolRepo) List(_ context.Context, activeOnly bool) ([]domain.AdminTool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	all := make([]domain.AdminTool, 0, len(m.tools))
	for _, t := range m.tools {
		if activeOnly && !t.IsActive {
			continue
		}
		all = append(all, *t)
	}
	return all, nil
}

func (m *MockAdminToolRepo) Create(_ context.Context, tool *domain.AdminTool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if tool.ID == "" {
		tool.ID = uuid.NewString()
	}
	copy := *tool
	m.tools[tool.ID] = &copy
	return nil
}

func (m *MockAdminToolRepo) Update(_ context.Context, tool *domain.AdminTool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.tools[tool.ID]; !ok {
		return errors.New("not found")
	}
	copy := *tool
	m.tools[tool.ID] = &copy
	return nil
}

func (m *MockAdminToolRepo) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.tools, id)
	return nil
}

// ---- MockAuditLogRepo ----

type MockAuditLogRepo struct {
	mu   sync.RWMutex
	logs []domain.AuditLog
}

func NewMockAuditLogRepo() *MockAuditLogRepo {
	return &MockAuditLogRepo{}
}

func (m *MockAuditLogRepo) Create(_ context.Context, entry *domain.AuditLog) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if entry.ID == "" {
		entry.ID = uuid.NewString()
	}
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now()
	}
	m.logs = append(m.logs, *entry)
	return nil
}

func (m *MockAuditLogRepo) List(_ context.Context, userID, action, resource *string, from, to *time.Time, offset, limit int) ([]domain.AuditLog, int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	filtered := make([]domain.AuditLog, 0, len(m.logs))
	for _, l := range m.logs {
		if userID != nil && (l.UserID == nil || *l.UserID != *userID) {
			continue
		}
		if action != nil && l.Action != *action {
			continue
		}
		if resource != nil && (l.Resource == nil || *l.Resource != *resource) {
			continue
		}
		if from != nil && l.CreatedAt.Before(*from) {
			continue
		}
		if to != nil && l.CreatedAt.After(*to) {
			continue
		}
		filtered = append(filtered, l)
	}
	total := len(filtered)
	if offset >= total {
		return []domain.AuditLog{}, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return filtered[offset:end], total, nil
}

// ---- MockAppLogRepo ----

type MockAppLogRepo struct {
	mu   sync.RWMutex
	seq  int64
	logs []domain.AppLog
}

func NewMockAppLogRepo() *MockAppLogRepo {
	return &MockAppLogRepo{}
}

func (m *MockAppLogRepo) Create(_ context.Context, entry *domain.AppLog) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seq++
	entry.ID = m.seq
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now()
	}
	m.logs = append(m.logs, *entry)
	return nil
}

func (m *MockAppLogRepo) List(_ context.Context, level, source, search *string, from, to *time.Time, offset, limit int) ([]domain.AppLog, int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	filtered := make([]domain.AppLog, 0, len(m.logs))
	for _, l := range m.logs {
		if level != nil && l.Level != *level {
			continue
		}
		if source != nil && (l.Source == nil || *l.Source != *source) {
			continue
		}
		if search != nil && !strings.Contains(l.Message, *search) {
			continue
		}
		if from != nil && l.CreatedAt.Before(*from) {
			continue
		}
		if to != nil && l.CreatedAt.After(*to) {
			continue
		}
		filtered = append(filtered, l)
	}
	total := len(filtered)
	if offset >= total {
		return []domain.AppLog{}, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return filtered[offset:end], total, nil
}

func (m *MockAppLogRepo) LatestSince(_ context.Context, sinceID int64, limit int) ([]domain.AppLog, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]domain.AppLog, 0, limit)
	for _, l := range m.logs {
		if l.ID > sinceID {
			out = append(out, l)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (m *MockAppLogRepo) Cleanup(_ context.Context, olderThanDays int) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cutoff := time.Now().AddDate(0, 0, -olderThanDays)
	kept := m.logs[:0]
	var deleted int64
	for _, l := range m.logs {
		if olderThanDays <= 0 || l.CreatedAt.Before(cutoff) {
			deleted++
			continue
		}
		kept = append(kept, l)
	}
	m.logs = kept
	return deleted, nil
}

// ---- MockLogConfigRepo ----

// MockLogConfigRepo models the single-row log_config table: reading before any
// Update returns the default row rather than an error.
type MockLogConfigRepo struct {
	mu  sync.RWMutex
	cfg domain.LogConfig
}

func NewMockLogConfigRepo() *MockLogConfigRepo {
	return &MockLogConfigRepo{cfg: domain.LogConfig{ID: 1, RetentionDays: 30, MinLevel: "info"}}
}

func (m *MockLogConfigRepo) Get(_ context.Context) (*domain.LogConfig, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	copy := m.cfg
	return &copy, nil
}

func (m *MockLogConfigRepo) Update(_ context.Context, cfg *domain.LogConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg = *cfg
	return nil
}

// ---- MockLegalPageRepo ----

type MockLegalPageRepo struct {
	mu    sync.RWMutex
	pages map[string]*domain.LegalPage // keyed by ID
}

func NewMockLegalPageRepo() *MockLegalPageRepo {
	return &MockLegalPageRepo{pages: make(map[string]*domain.LegalPage)}
}

func (m *MockLegalPageRepo) FindBySlug(_ context.Context, slug string) (*domain.LegalPage, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, p := range m.pages {
		if p.Slug == slug {
			copy := *p
			return &copy, nil
		}
	}
	return nil, errors.New("not found")
}

func (m *MockLegalPageRepo) List(_ context.Context, activeOnly bool) ([]domain.LegalPage, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	all := make([]domain.LegalPage, 0, len(m.pages))
	for _, p := range m.pages {
		if activeOnly && !p.IsActive {
			continue
		}
		all = append(all, *p)
	}
	return all, nil
}

func (m *MockLegalPageRepo) Create(_ context.Context, page *domain.LegalPage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if page.ID == "" {
		page.ID = uuid.NewString()
	}
	page.UpdatedAt = time.Now()
	copy := *page
	m.pages[page.ID] = &copy
	return nil
}

func (m *MockLegalPageRepo) Update(_ context.Context, page *domain.LegalPage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.pages[page.ID]; !ok {
		return errors.New("not found")
	}
	page.UpdatedAt = time.Now()
	copy := *page
	m.pages[page.ID] = &copy
	return nil
}

func (m *MockLegalPageRepo) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.pages, id)
	return nil
}

// ---- MockUserProfileRepo ----

type MockUserProfileRepo struct {
	mu       sync.RWMutex
	profiles map[string]*domain.UserProfile // keyed by UserID
}

func NewMockUserProfileRepo() *MockUserProfileRepo {
	return &MockUserProfileRepo{profiles: make(map[string]*domain.UserProfile)}
}

func (m *MockUserProfileRepo) FindByUserID(_ context.Context, userID string) (*domain.UserProfile, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.profiles[userID]
	if !ok {
		return nil, errors.New("not found")
	}
	copy := *p
	return &copy, nil
}

func (m *MockUserProfileRepo) Upsert(_ context.Context, p *domain.UserProfile) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p.ID == "" {
		p.ID = uuid.NewString()
	}
	copy := *p
	m.profiles[p.UserID] = &copy
	return nil
}

// ---- MockPixConfigRepo ----

// MockPixConfigRepo models the single-row pix_config table: reading before any
// Update returns the default (zero) row rather than an error.
type MockPixConfigRepo struct {
	mu  sync.RWMutex
	cfg domain.PixConfig
}

func NewMockPixConfigRepo() *MockPixConfigRepo {
	return &MockPixConfigRepo{cfg: domain.PixConfig{ID: 1}}
}

func (m *MockPixConfigRepo) Get(_ context.Context) (*domain.PixConfig, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	copy := m.cfg
	return &copy, nil
}

func (m *MockPixConfigRepo) Update(_ context.Context, cfg *domain.PixConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg.UpdatedAt = time.Now()
	m.cfg = *cfg
	return nil
}

// ---- MockStorage ----

// MockStorage is an in-memory domain.Storage. Upload returns a stable
// "/static/<key>" path (mirroring LocalStorage) and records the bytes so tests
// can assert what a handler persisted.
type MockStorage struct {
	mu      sync.RWMutex
	objects map[string][]byte
}

func NewMockStorage() *MockStorage {
	return &MockStorage{objects: make(map[string][]byte)}
}

func (m *MockStorage) Upload(_ context.Context, key string, r io.Reader, _ string) (string, error) {
	if key == "" {
		return "", domain.ErrInvalidInput
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.objects[key] = data
	return "/static/" + key, nil
}

func (m *MockStorage) Download(_ context.Context, key string) (io.ReadCloser, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	data, ok := m.objects[key]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (m *MockStorage) Exists(_ context.Context, key string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.objects[key]
	return ok, nil
}

func (m *MockStorage) SignedURL(_ context.Context, key string, _ time.Duration) (string, error) {
	if key == "" {
		return "", domain.ErrInvalidInput
	}
	return "/static/" + key, nil
}

func (m *MockStorage) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.objects, key)
	return nil
}

// Object returns the bytes persisted under key, if any.
func (m *MockStorage) Object(key string) ([]byte, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	data, ok := m.objects[key]
	return data, ok
}
