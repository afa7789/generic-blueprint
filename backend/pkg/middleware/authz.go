package middleware

import (
	"context"
	"errors"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
)

// ErrResourceNotFound is the sentinel a Loader must return (directly or wrapped)
// when the requested resource does not exist. A missing resource and a resource
// owned by somebody else are then indistinguishable to the caller.
var ErrResourceNotFound = errors.New("resource not found")

// Loader loads a resource by its identifier. It must return
// ErrResourceNotFound when the resource is absent.
type Loader[T any] func(ctx context.Context, id string) (*T, error)

// OwnerOf extracts the owner identifier from a resource. It must return an empty
// string when the resource has no owner.
type OwnerOf[T any] func(resource *T) string

// CheckOwned authorizes access to a resource owned by ownerID.
//
// Resources owned by a third party are masked as fiber.StatusNotFound, never as
// fiber.StatusForbidden, so a caller cannot tell a foreign identifier apart from
// an inexistent one. Callers whose role is listed in staffRoles bypass the
// ownership check.
func CheckOwned(c *fiber.Ctx, ownerID string, staffRoles ...string) error {
	if isStaff(c, staffRoles) {
		return nil
	}

	caller, _ := c.Locals("user_id").(string)
	if caller == "" || ownerID == "" || ownerID != caller {
		return fiber.NewError(fiber.StatusNotFound, "not found")
	}
	return nil
}

// LoadOwned loads a resource by id and authorizes access to it in a single place.
//
// It is the only ownership check resource handlers are expected to call: a
// third-party resource is reported exactly like an absent one (404), a resource
// the caller owns is returned, and staff roles bypass ownership. Load errors
// other than "not found" (and pgx.ErrNoRows, which existing repositories return
// for absent rows) are propagated unchanged.
func LoadOwned[T any](c *fiber.Ctx, id string, load Loader[T], ownerOf OwnerOf[T], staffRoles ...string) (*T, error) {
	if id == "" {
		return nil, fiber.NewError(fiber.StatusNotFound, "not found")
	}

	resource, err := load(c.Context(), id)
	if err != nil {
		if errors.Is(err, ErrResourceNotFound) || errors.Is(err, pgx.ErrNoRows) {
			return nil, fiber.NewError(fiber.StatusNotFound, "not found")
		}
		return nil, err
	}
	if resource == nil {
		return nil, fiber.NewError(fiber.StatusNotFound, "not found")
	}

	if err := CheckOwned(c, ownerOf(resource), staffRoles...); err != nil {
		return nil, err
	}
	return resource, nil
}

func isStaff(c *fiber.Ctx, roles []string) bool {
	if len(roles) == 0 {
		return false
	}
	role, _ := c.Locals("role").(string)
	for _, r := range roles {
		if role == r {
			return true
		}
	}
	return false
}
