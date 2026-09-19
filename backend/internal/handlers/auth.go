package handlers

import (
	"context"
	"log"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"

	kitemail "github.com/afa/blueprint/kit/email"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/pkg/config"
	"github.com/afa/blueprint/backend/pkg/metrics"
	"github.com/afa/blueprint/backend/pkg/middleware"
)

type AuthHandler struct {
	users    domain.UserRepository
	flags    domain.FeatureFlagRepository
	settings domain.SecuritySettingRepository
	cfg      *config.Config
	failures *loginFailureStore
	tokens   *resetTokenStore
	notifier MailNotifier
}

// MailNotifier schedules one transactional message for asynchronous delivery.
// backend/pkg/email's Notifier is the production implementation; tests
// substitute a recorder so the single-use link it carries is observable.
type MailNotifier interface {
	Send(ctx context.Context, msg kitemail.Message) error
}

// NewAuthHandler wires the auth flows. rdb backs the login-failure and
// single-use token stores; notifier schedules transactional mail. Both may be
// nil — the stores fall back to in-process state and the notifier is a no-op,
// which is what lets tests run without Redis or a mail provider.
func NewAuthHandler(users domain.UserRepository, flags domain.FeatureFlagRepository, settings domain.SecuritySettingRepository, rdb *redis.Client, cfg *config.Config, notifier MailNotifier) *AuthHandler {
	return &AuthHandler{
		users:    users,
		flags:    flags,
		settings: settings,
		cfg:      cfg,
		failures: newLoginFailureStore(rdb),
		tokens:   newResetTokenStore(rdb),
		notifier: notifier,
	}
}

// Token namespaces and lifetimes for the single-use flows. A reset link is
// short-lived; a verification link must survive a user checking e-mail later.
const (
	resetTokenNamespace  = "reset"
	verifyTokenNamespace = "verify"

	resetTokenTTL  = 30 * time.Minute
	verifyTokenTTL = 24 * time.Hour
)

// resetTokenStore holds the single-use tokens behind password reset and e-mail
// verification. Redis is the production store, shared across instances;
// without it (single-instance deployments, tests) an in-process map with the
// same expiry semantics is used, mirroring loginFailureStore.
type resetTokenStore struct {
	rdb *redis.Client

	mu      sync.Mutex
	entries map[string]tokenEntry
}

type tokenEntry struct {
	userID    string
	expiresAt time.Time
}

func newResetTokenStore(rdb *redis.Client) *resetTokenStore {
	return &resetTokenStore{rdb: rdb, entries: make(map[string]tokenEntry)}
}

// maxTrackedTokens bounds the in-memory fallback, exactly as
// maxTrackedFailures bounds the login-failure map.
const maxTrackedTokens = 1024

// put stores userID under a namespaced token for ttl.
func (s *resetTokenStore) put(ctx context.Context, namespace, token, userID string, ttl time.Duration) {
	if s.rdb != nil {
		s.rdb.Set(ctx, namespace+":"+token, userID, ttl)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.entries) >= maxTrackedTokens {
		s.sweepExpired(time.Now())
	}
	s.entries[namespace+":"+token] = tokenEntry{userID: userID, expiresAt: time.Now().Add(ttl)}
}

// take consumes a token exactly once and returns the account it belonged to.
// Redis GETDEL makes the check-and-delete atomic, so two concurrent uses
// cannot both succeed; a missing, expired or already-consumed token reports
// false. Remaining outstanding tokens of the same namespace are untouched.
func (s *resetTokenStore) take(ctx context.Context, namespace, token string) (string, bool) {
	key := namespace + ":" + token
	if s.rdb != nil {
		userID, err := s.rdb.GetDel(ctx, key).Result()
		if err != nil {
			return "", false
		}
		return userID, true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[key]
	delete(s.entries, key)
	if !ok || time.Now().After(entry.expiresAt) {
		return "", false
	}
	return entry.userID, true
}

func (s *resetTokenStore) sweepExpired(now time.Time) {
	for key, entry := range s.entries {
		if now.After(entry.expiresAt) {
			delete(s.entries, key)
		}
	}
}

// resetLink is the URL the reset e-mail points at; the frontend page reads the
// token from the query string and posts it back to /auth/reset-password.
func (h *AuthHandler) resetLink(token string) string {
	return h.cfg.FrontendURL + "/reset-password?token=" + url.QueryEscape(token)
}

// verifyLink is the URL the verification e-mail points at.
func (h *AuthHandler) verifyLink(token string) string {
	return h.cfg.FrontendURL + "/verify-email?token=" + url.QueryEscape(token)
}

// scheduleMail hands a message to the async notifier. The error is diagnostic
// only: the HTTP response must not change because the queue was unavailable.
func (h *AuthHandler) scheduleMail(ctx context.Context, to, subject, text string) {
	if h.notifier == nil {
		return
	}
	if err := h.notifier.Send(ctx, kitemail.Message{
		To:      []string{to},
		Subject: subject,
		Text:    text,
	}); err != nil {
		log.Printf("auth: schedule %q to %s: %v", subject, to, err)
	}
}

// defaultBcryptCost is the fallback hashing strength when the deployment does
// not configure one. It matches config.Load's BCRYPT_COST default.
const defaultBcryptCost = 12

// bcryptCost resolves the configured password-hashing cost, falling back to
// defaultBcryptCost when unset or outside bcrypt's accepted range. Every path
// that writes a password hash calls it — register, reset, change and invite
// acceptance — so no flow can install a hash weaker than another wrote.
func bcryptCost(cfg *config.Config) int {
	cost := cfg.BcryptCost
	if cost < bcrypt.MinCost || cost > bcrypt.MaxCost {
		return defaultBcryptCost
	}
	return cost
}

// loginFailureStore counts failed login attempts per account so
// max_login_attempts/login_lock_duration can lock an account. Redis is shared
// across instances; without Redis (single-instance deployments, tests) an
// in-process map with the same expiry semantics is used.
type loginFailureStore struct {
	rdb *redis.Client

	mu      sync.Mutex
	entries map[string]loginFailure
}

type loginFailure struct {
	count     int
	expiresAt time.Time
}

func newLoginFailureStore(rdb *redis.Client) *loginFailureStore {
	return &loginFailureStore{rdb: rdb, entries: make(map[string]loginFailure)}
}

// count returns how many failures are recorded for key and how long the lock
// still lasts. An elapsed window reports zero.
func (s *loginFailureStore) count(ctx context.Context, key string) (int, time.Duration) {
	if s.rdb != nil {
		count, err := s.rdb.Get(ctx, key).Int()
		if err != nil {
			return 0, 0
		}
		ttl, _ := s.rdb.TTL(ctx, key).Result()
		return count, ttl
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[key]
	if !ok || time.Now().After(entry.expiresAt) {
		delete(s.entries, key)
		return 0, 0
	}
	return entry.count, time.Until(entry.expiresAt)
}

// record notes one failed attempt; the lock window starts on the first one and
// is refreshed in memory only when it had already elapsed.
func (s *loginFailureStore) record(ctx context.Context, key string, window time.Duration) {
	if s.rdb != nil {
		count, err := s.rdb.Incr(ctx, key).Result()
		if err != nil {
			return
		}
		if count == 1 {
			s.rdb.Expire(ctx, key, window)
		}
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.entries) >= maxTrackedFailures {
		s.sweepExpired()
	}
	entry, ok := s.entries[key]
	if !ok || time.Now().After(entry.expiresAt) {
		entry = loginFailure{expiresAt: time.Now().Add(window)}
	}
	entry.count++
	s.entries[key] = entry
}

func (s *loginFailureStore) reset(ctx context.Context, key string) {
	if s.rdb != nil {
		s.rdb.Del(ctx, key)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.entries, key)
}

func (s *loginFailureStore) sweepExpired() {
	now := time.Now()
	for key, entry := range s.entries {
		if now.After(entry.expiresAt) {
			delete(s.entries, key)
		}
	}
}

// maxTrackedFailures bounds the in-memory fallback; sweepExpired runs once it
// is reached so a spam of distinct emails cannot grow the map without limit.
const maxTrackedFailures = 1024

// loginFailureKey identifies the account a failed attempt belongs to.
func loginFailureKey(email string) string {
	return "login_fail:" + strings.ToLower(strings.TrimSpace(email))
}

type userResponse struct {
	ID            string    `json:"id"`
	Email         string    `json:"email"`
	Name          *string   `json:"name"`
	Role          string    `json:"role"`
	EmailVerified bool      `json:"email_verified"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func toUserResponse(u *domain.User) userResponse {
	return userResponse{
		ID:            u.ID,
		Email:         u.Email,
		Name:          u.Name,
		Role:          u.Role,
		EmailVerified: u.EmailVerified,
		CreatedAt:     u.CreatedAt,
		UpdatedAt:     u.UpdatedAt,
	}
}

func (h *AuthHandler) generateTokens(userID, role, tier string, policy SecurityPolicy) (accessToken, refreshToken string, err error) {
	// Tier rides in the token so middleware.TierRateLimit can bucket the caller
	// without a database round-trip on every request. It is normalized on read
	// (middleware.NormalizeTier), so an unknown value degrades to free.
	accessClaims := middleware.Claims{
		UserID: userID,
		Role:   role,
		Tier:   tier,
		RegisteredClaims: jwt.RegisteredClaims{
			Audience:  jwt.ClaimStrings{middleware.SessionTokenAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(h.cfg.JWTExpiry)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}
	access := jwt.NewWithClaims(jwt.SigningMethodHS256, accessClaims)
	accessToken, err = access.SignedString([]byte(h.cfg.JWTSecret))
	if err != nil {
		return
	}

	refreshClaims := middleware.Claims{
		UserID: userID,
		Role:   role,
		Tier:   tier,
		RegisteredClaims: jwt.RegisteredClaims{
			Audience:  jwt.ClaimStrings{middleware.SessionTokenAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(policy.SessionMaxAge)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}
	refresh := jwt.NewWithClaims(jwt.SigningMethodHS256, refreshClaims)
	refreshToken, err = refresh.SignedString([]byte(h.cfg.JWTSecret))
	return
}

func (h *AuthHandler) setTokenCookies(c *fiber.Ctx, accessToken, refreshToken string, policy SecurityPolicy) {
	c.Cookie(&fiber.Cookie{
		Name:     "access_token",
		Value:    accessToken,
		HTTPOnly: true,
		Secure:   h.cfg.Env != "development",
		SameSite: "Lax",
		MaxAge:   int(policy.SessionMaxAge.Seconds()), // cookie lives as long as the session; JWT itself validates expiry
		Path:     "/",
	})
	c.Cookie(&fiber.Cookie{
		Name:     "refresh_token",
		Value:    refreshToken,
		HTTPOnly: true,
		Secure:   h.cfg.Env != "development",
		SameSite: "Lax",
		MaxAge:   int(policy.SessionMaxAge.Seconds()),
		Path:     "/", // available on all paths so frontend can auto-refresh
	})
}

// Register godoc
// @Summary     Register a new user
// @Tags        Auth
// @Accept      json
// @Produce     json
// @Param       body body object{email=string,password=string,name=string} true "User credentials"
// @Success     201 {object} map[string]interface{}
// @Failure     400 {object} map[string]interface{}
// @Router      /auth/register [post]
func (h *AuthHandler) Register(c *fiber.Ctx) error {
	var req struct {
		Email    string  `json:"email"`
		Password string  `json:"password"`
		Name     *string `json:"name"`
	}
	if err := c.BodyParser(&req); err != nil {
		return domain.ErrInvalidInput
	}
	if req.Email == "" || req.Password == "" {
		return fiber.NewError(fiber.StatusBadRequest, "email and password are required")
	}

	policy := LoadSecurityPolicy(c.Context(), h.settings)
	if err := policy.ValidatePassword(req.Password); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcryptCost(h.cfg))
	if err != nil {
		return err
	}

	u := &domain.User{
		ID:           uuid.NewString(),
		Email:        req.Email,
		PasswordHash: string(hash),
		Name:         req.Name,
		Role:         "user",
	}
	if err := h.users.Create(c.Context(), u); err != nil {
		return fiber.NewError(fiber.StatusConflict, "email already in use")
	}

	// Check if email verification is required via feature flag
	if h.flags != nil {
		flag, err := h.flags.GetByKey(c.Context(), "email_verification_required")
		if err == nil && flag.Enabled {
			token := uuid.NewString()
			h.tokens.put(c.Context(), verifyTokenNamespace, token, u.ID, verifyTokenTTL)
			h.scheduleMail(c.Context(), u.Email, "Verify your e-mail address",
				"Confirm your address to finish signing up:\n\n"+h.verifyLink(token)+
					"\n\nThe link expires in 24 hours. If you did not sign up, ignore this e-mail.")
			return c.Status(201).JSON(fiber.Map{
				"message":               "registration successful, please verify your email",
				"user":                  toUserResponse(u),
				"verification_required": true,
			})
		}
	}

	// Verification not required — auto-verify
	_ = h.users.VerifyEmail(c.Context(), u.ID)
	u.EmailVerified = true

	accessToken, refreshToken, err := h.generateTokens(u.ID, u.Role, u.Tier, policy)
	if err != nil {
		return err
	}
	h.setTokenCookies(c, accessToken, refreshToken, policy)
	metrics.AuthRegistrationsTotal.Inc()

	return c.Status(201).JSON(fiber.Map{
		"user":         toUserResponse(u),
		"access_token": accessToken,
	})
}

// Login godoc
// @Summary     Login with email and password
// @Tags        Auth
// @Accept      json
// @Produce     json
// @Param       body body object{email=string,password=string} true "Login credentials"
// @Success     200 {object} map[string]interface{}
// @Failure     401 {object} map[string]interface{}
// @Router      /auth/login [post]
func (h *AuthHandler) Login(c *fiber.Ctx) error {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := c.BodyParser(&req); err != nil {
		return domain.ErrInvalidInput
	}

	policy := LoadSecurityPolicy(c.Context(), h.settings)
	failKey := loginFailureKey(req.Email)
	if failures, retryAfter := h.failures.count(c.Context(), failKey); failures >= policy.MaxLoginAttempts {
		metrics.AuthLoginsTotal.WithLabelValues("failed").Inc()
		c.Set(fiber.HeaderRetryAfter, strconv.Itoa(int(retryAfter.Seconds())+1))
		return newHTTPError(fiber.StatusTooManyRequests, "too many failed login attempts", fiber.Map{
			"retry_after": int(retryAfter.Seconds()),
		})
	}

	u, err := h.users.FindByEmail(c.Context(), req.Email)
	if err != nil {
		h.failures.record(c.Context(), failKey, policy.LoginLockDuration)
		metrics.AuthLoginsTotal.WithLabelValues("failed").Inc()
		return fiber.NewError(fiber.StatusUnauthorized, "invalid credentials")
	}

	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(req.Password)); err != nil {
		h.failures.record(c.Context(), failKey, policy.LoginLockDuration)
		metrics.AuthLoginsTotal.WithLabelValues("failed").Inc()
		return fiber.NewError(fiber.StatusUnauthorized, "invalid credentials")
	}
	h.failures.reset(c.Context(), failKey)

	if !u.EmailVerified && h.flags != nil {
		flag, err := h.flags.GetByKey(c.Context(), "email_verification_required")
		if err == nil && flag.Enabled {
			return newHTTPError(fiber.StatusForbidden, "email not verified", fiber.Map{
				"verification_required": true,
			})
		}
	}

	accessToken, refreshToken, err := h.generateTokens(u.ID, u.Role, u.Tier, policy)
	if err != nil {
		return err
	}
	h.setTokenCookies(c, accessToken, refreshToken, policy)
	metrics.AuthLoginsTotal.WithLabelValues("success").Inc()

	return c.JSON(fiber.Map{
		"user":         toUserResponse(u),
		"access_token": accessToken,
	})
}

// Refresh godoc
// @Summary     Refresh access token
// @Tags        Auth
// @Accept      json
// @Produce     json
// @Success     200 {object} map[string]interface{}
// @Failure     401 {object} map[string]interface{}
// @Router      /auth/refresh [post]
func (h *AuthHandler) Refresh(c *fiber.Ctx) error {
	tokenStr := c.Cookies("refresh_token")
	if tokenStr == "" {
		return fiber.NewError(fiber.StatusUnauthorized, "missing refresh token")
	}

	claims := &middleware.Claims{}
	token, err := jwt.ParseWithClaims(tokenStr, claims, func(*jwt.Token) (interface{}, error) {
		return []byte(h.cfg.JWTSecret), nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithAudience(middleware.SessionTokenAudience),
	)
	if err != nil || !token.Valid {
		return fiber.NewError(fiber.StatusUnauthorized, "invalid refresh token")
	}

	// The claim only identifies WHICH account is refreshing; what it may do is
	// read from the database on every refresh. Otherwise a deleted account
	// would keep minting tokens until the refresh token expired, and a role or
	// plan change would not take effect until the next login. A missing account
	// is a dead session: refuse and drop the cookies.
	u, err := h.users.FindByID(c.Context(), claims.UserID)
	if err != nil {
		h.clearTokenCookies(c)
		return fiber.NewError(fiber.StatusUnauthorized, "account no longer exists")
	}

	policy := LoadSecurityPolicy(c.Context(), h.settings)
	accessToken, refreshToken, err := h.generateTokens(u.ID, u.Role, u.Tier, policy)
	if err != nil {
		return err
	}
	h.setTokenCookies(c, accessToken, refreshToken, policy)

	return c.JSON(fiber.Map{"access_token": accessToken})
}

// Logout godoc
// @Summary     Logout and clear auth cookies
// @Tags        Auth
// @Produce     json
// @Success     200 {object} map[string]interface{}
// @Router      /auth/logout [post]
func (h *AuthHandler) Logout(c *fiber.Ctx) error {
	h.clearTokenCookies(c)
	return c.JSON(fiber.Map{"message": "logged out"})
}

// clearTokenCookies expires both auth cookies, so a client stops presenting a
// session the server has decided is over — logout, or a refresh for an account
// that no longer exists.
func (h *AuthHandler) clearTokenCookies(c *fiber.Ctx) {
	c.Cookie(&fiber.Cookie{
		Name:   "access_token",
		Value:  "",
		MaxAge: -1,
		Path:   "/",
	})
	c.Cookie(&fiber.Cookie{
		Name:   "refresh_token",
		Value:  "",
		MaxAge: -1,
		Path:   "/",
	})
}

// Me godoc
// @Summary     Get current user profile
// @Tags        Auth
// @Produce     json
// @Success     200 {object} userResponse
// @Failure     404 {object} map[string]interface{}
// @Security    BearerAuth
// @Router      /auth/me [get]
func (h *AuthHandler) Me(c *fiber.Ctx) error {
	userID, _ := c.Locals("user_id").(string)
	u, err := h.users.FindByID(c.Context(), userID)
	if err != nil {
		return domain.ErrNotFound
	}
	return c.JSON(toUserResponse(u))
}

// ForgotPassword godoc
// @Summary     Request password reset email
// @Tags        Auth
// @Accept      json
// @Produce     json
// @Param       body body object{email=string} true "Registered email"
// @Success     200 {object} map[string]interface{}
// @Router      /auth/forgot-password [post]
func (h *AuthHandler) ForgotPassword(c *fiber.Ctx) error {
	var req struct {
		Email string `json:"email"`
	}
	if err := c.BodyParser(&req); err != nil {
		return domain.ErrInvalidInput
	}

	// The answer is the same whether or not the address is registered: the
	// endpoint must not reveal which e-mails have accounts.
	const sentMessage = "if that email exists, a reset link has been sent"

	u, err := h.users.FindByEmail(c.Context(), req.Email)
	if err != nil {
		return c.JSON(fiber.Map{"message": sentMessage})
	}

	token := uuid.NewString()
	h.tokens.put(c.Context(), resetTokenNamespace, token, u.ID, resetTokenTTL)
	h.scheduleMail(c.Context(), u.Email, "Reset your password",
		"Open this link to choose a new password:\n\n"+h.resetLink(token)+
			"\n\nThe link expires in 30 minutes and can be used once. If you did not ask for it, ignore this e-mail.")

	return c.JSON(fiber.Map{"message": sentMessage})
}

// ResetPassword godoc
// @Summary     Reset password with token
// @Tags        Auth
// @Accept      json
// @Produce     json
// @Param       body body object{token=string,password=string} true "Reset token and new password"
// @Success     200 {object} map[string]interface{}
// @Router      /auth/reset-password [post]
func (h *AuthHandler) ResetPassword(c *fiber.Ctx) error {
	var req struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if err := c.BodyParser(&req); err != nil {
		return domain.ErrInvalidInput
	}
	if req.Token == "" {
		return fiber.NewError(fiber.StatusBadRequest, "token is required")
	}
	if err := CheckPasswordPolicy(c.Context(), h.settings, req.Password); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}

	// The token is consumed before the password is touched, and the consume is
	// a single atomic delete: a second use — including a concurrent one — finds
	// nothing and is refused.
	userID, ok := h.tokens.take(c.Context(), resetTokenNamespace, req.Token)
	if !ok {
		return fiber.NewError(fiber.StatusBadRequest, "invalid or expired reset token")
	}

	u, err := h.users.FindByID(c.Context(), userID)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid or expired reset token")
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcryptCost(h.cfg))
	if err != nil {
		return err
	}
	u.PasswordHash = string(hash)
	if err := h.users.Update(c.Context(), u); err != nil {
		return err
	}

	// A completed reset clears the account's failed-login lock, so the new
	// password is usable immediately instead of waiting out the lock window.
	h.failures.reset(c.Context(), loginFailureKey(u.Email))

	return c.JSON(fiber.Map{"message": "password reset successful"})
}

// VerifyEmail godoc
// @Summary     Consume an e-mail verification token
// @Tags        Auth
// @Produce     json
// @Param       token query string false "Verification token (GET link)"
// @Success     200 {object} map[string]interface{}
// @Failure     400 {object} map[string]interface{}
// @Router      /auth/verify-email [get]
func (h *AuthHandler) VerifyEmail(c *fiber.Ctx) error {
	// The link in the e-mail is clicked, so the token arrives as a query
	// parameter; JSON clients may POST it in the body instead.
	token := c.Query("token")
	if token == "" {
		var req struct {
			Token string `json:"token"`
		}
		if err := c.BodyParser(&req); err != nil {
			return domain.ErrInvalidInput
		}
		token = req.Token
	}
	if token == "" {
		return fiber.NewError(fiber.StatusBadRequest, "token is required")
	}

	// Single use, like the reset flow: the token is deleted as it is read.
	userID, ok := h.tokens.take(c.Context(), verifyTokenNamespace, token)
	if !ok {
		return fiber.NewError(fiber.StatusBadRequest, "invalid or expired verification token")
	}
	if err := h.users.VerifyEmail(c.Context(), userID); err != nil {
		return err
	}
	return c.JSON(fiber.Map{"message": "email verified", "verified": true})
}
