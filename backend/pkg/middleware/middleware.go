package middleware

import (
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"

	"github.com/afa/blueprint/backend/pkg/config"
)

// SessionTokenAudience is the audience of a bearer session token. An invite
// token is signed with the same secret over the same registered claims, so the
// audience is the only thing that tells the two apart: RequireAuth demands this
// value (and the HS256 algorithm), which is what stops a link token — which
// carries no user_id and can name role=admin — from authenticating as a session.
const SessionTokenAudience = "session"

type Claims struct {
	UserID string `json:"user_id"`
	Role   string `json:"role"`
	// Tier is the plan the user belongs to (users.tier, migration 024). It is
	// the source TierFromLocals reads; an empty or unknown value is free.
	Tier string `json:"tier"`
	jwt.RegisteredClaims
}

func RequireAuth(cfg *config.Config) fiber.Handler {
	return func(c *fiber.Ctx) error {
		tokenStr := ""
		auth := c.Get("Authorization")
		if strings.HasPrefix(auth, "Bearer ") {
			tokenStr = auth[7:]
		} else {
			tokenStr = c.Cookies("access_token")
		}
		if tokenStr == "" {
			return c.Status(401).JSON(fiber.Map{"error": "unauthorized"})
		}

		claims := &Claims{}
		token, err := jwt.ParseWithClaims(tokenStr, claims, func(*jwt.Token) (interface{}, error) {
			return []byte(cfg.JWTSecret), nil
		},
			jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
			jwt.WithAudience(SessionTokenAudience),
		)
		if err != nil || !token.Valid {
			return c.Status(401).JSON(fiber.Map{"error": "invalid token"})
		}

		c.Locals("user_id", claims.UserID)
		c.Locals("role", claims.Role)
		c.Locals("tier", claims.Tier)
		return c.Next()
	}
}

func RequireRole(roles ...string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		role, _ := c.Locals("role").(string)
		// A role is a fact about an account: a token with no user_id (an invite
		// token, say) must not satisfy a role check even if it names the role.
		if userID, _ := c.Locals("user_id").(string); userID == "" {
			return c.Status(403).JSON(fiber.Map{"error": "forbidden"})
		}
		for _, r := range roles {
			if role == r {
				return c.Next()
			}
		}
		return c.Status(403).JSON(fiber.Map{"error": "forbidden"})
	}
}
