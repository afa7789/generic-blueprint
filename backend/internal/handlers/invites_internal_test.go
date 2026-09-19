package handlers

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/pkg/config"
	"github.com/afa/blueprint/backend/pkg/middleware"
)

const testInviteSecret = "invite-test-secret"

func newTestInvite(email string, ttl time.Duration) *Invite {
	return &Invite{
		ID:        "invite-1",
		Email:     email,
		Role:      "admin",
		Tier:      "pro",
		ExpiresAt: time.Now().Add(ttl),
	}
}

// A signed invite round-trips through the parser with its grant and expiry intact.
func TestInviteTokenRoundTrip(t *testing.T) {
	invite := newTestInvite("new@example.com", time.Hour)
	token, err := signInviteToken(testInviteSecret, invite)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}

	claims, err := parseInviteToken(testInviteSecret, token)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if claims.Subject != invite.ID || claims.Email != invite.Email || claims.Role != invite.Role || claims.Tier != invite.Tier {
		t.Fatalf("claims lost the invite: %+v", claims)
	}
	if !claims.ExpiresAt.Before(invite.ExpiresAt.Add(time.Second)) {
		t.Fatalf("claim expiry %s is not the invite expiry %s", claims.ExpiresAt, invite.ExpiresAt)
	}
}

// The token is only worth what its signature is: a tampered payload, a token
// signed with another secret and an elapsed invite are all refused.
func TestInviteTokenRejectsTamperingAndExpiry(t *testing.T) {
	token, err := signInviteToken(testInviteSecret, newTestInvite("new@example.com", time.Hour))
	if err != nil {
		t.Fatalf("sign: %v", err)
	}

	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token is not a JWS: %q", token)
	}
	forgedPayload, err := json.Marshal(map[string]any{"sub": "invite-1", "email": "attacker@example.com", "exp": time.Now().Add(time.Hour).Unix()})
	if err != nil {
		t.Fatalf("encode forged payload: %v", err)
	}
	forged := parts[0] + "." + base64.RawURLEncoding.EncodeToString(forgedPayload) + "." + parts[2]

	for name, candidate := range map[string]string{
		"forged payload": forged,
		"other secret":   mustSign(t, "another-secret", newTestInvite("new@example.com", time.Hour)),
		"expired":        mustSign(t, testInviteSecret, newTestInvite("new@example.com", -time.Minute)),
		"truncated":      token[:len(token)-4],
		"empty":          "",
		"not a token":    "not.a.token",
	} {
		if _, err := parseInviteToken(testInviteSecret, candidate); !errors.Is(err, domain.ErrUnauthorized) {
			t.Fatalf("%s: err = %v, want unauthorized", name, err)
		}
	}
}

// The session token and the invite token share the signing secret, so nothing
// but the audience keeps one from being redeemed as the other.
func TestInviteTokenRejectsSessionToken(t *testing.T) {
	session := middleware.Claims{
		UserID: "user-1",
		Role:   "admin",
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, session).SignedString([]byte(testInviteSecret))
	if err != nil {
		t.Fatalf("sign session token: %v", err)
	}

	if _, err := parseInviteToken(testInviteSecret, token); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("a session token was accepted as an invite: %v", err)
	}
}

// The link is what the recipient opens: it must point at the frontend base and
// carry the token as a query parameter.
func TestInviteLink(t *testing.T) {
	h := NewInvitesHandler(nil, nil, nil, &config.Config{FrontendURL: "https://app.example.com/"})
	if got, want := h.inviteLink("a.b c"), "https://app.example.com/invites/accept?token=a.b+c"; got != want {
		t.Fatalf("inviteLink = %q, want %q", got, want)
	}
}

// The invite e-mail carries the link and the granted plan, and the HTML part
// escapes the link so a token cannot break out of the anchor.
func TestInviteMessage(t *testing.T) {
	invite := newTestInvite("new@example.com", time.Hour)
	link := "https://app.example.com/invites/accept?token=a\"b"

	msg := inviteMessage("from@example.com", invite, link)
	if len(msg.To) != 1 || msg.To[0] != invite.Email {
		t.Fatalf("recipient lost: %+v", msg.To)
	}
	if !strings.Contains(msg.Text, link) || !strings.Contains(msg.Subject, "invite") {
		t.Fatalf("text part does not carry the link: %q", msg.Text)
	}
	if strings.Contains(msg.HTML, `token=a"b`) {
		t.Fatalf("html part did not escape the link: %q", msg.HTML)
	}
	if !strings.Contains(msg.HTML, "pro") {
		t.Fatalf("html part does not name the granted plan: %q", msg.HTML)
	}
}

func mustSign(t *testing.T, secret string, invite *Invite) string {
	t.Helper()
	token, err := signInviteToken(secret, invite)
	if err != nil {
		t.Fatalf("sign with %q: %v", secret, err)
	}
	return token
}
