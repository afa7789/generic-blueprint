package middleware_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"

	"github.com/afa/blueprint/backend/pkg/database"
	"github.com/afa/blueprint/backend/pkg/middleware"
)

func slugLookup(slugs map[string]string) middleware.SlugLookup {
	return func(_ context.Context, slug string) (string, error) {
		return slugs[slug], nil
	}
}

func TestHostTenantResolver_Subdomain(t *testing.T) {
	resolve := middleware.HostTenantResolver("example.com", slugLookup(map[string]string{"acme": "tenant-acme"}))

	cases := []struct {
		host string
		want string
	}{
		{"acme.example.com", "tenant-acme"},
		{"ACME.example.com.", "tenant-acme"},
		{"example.com", ""},
		{"www.example.com", ""},
		{"a.b.example.com", ""},
		{"acme.other.com", ""},
		{"unknown.example.com", ""},
	}
	for _, tc := range cases {
		got, err := resolve(context.Background(), tc.host)
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", tc.host, err)
		}
		if got != tc.want {
			t.Fatalf("%s: expected %q, got %q", tc.host, tc.want, got)
		}
	}
}

func TestHostTenantResolver_NilLookup(t *testing.T) {
	resolve := middleware.HostTenantResolver("example.com", nil)

	got, err := resolve(context.Background(), "acme.example.com")
	if err != nil || got != "" {
		t.Fatalf("nil lookup must resolve to no tenant, got %q, %v", got, err)
	}
}

func TestRequireTenant_ResolvesAndCarriesContext(t *testing.T) {
	app := fiber.New()
	app.Use(middleware.RequireTenant(middleware.HostTenantResolver("example.com", slugLookup(map[string]string{"acme": "tenant-acme"}))))
	app.Get("/", func(c *fiber.Ctx) error {
		fromCtx, ok := database.TenantFromContext(c.Context())
		if !ok {
			t.Fatal("tenant missing from request context")
		}
		fromLocal, _ := c.Locals("tenant_id").(string)
		return c.JSON(fiber.Map{"ctx": fromCtx, "local": fromLocal})
	})

	req := httptest.NewRequest(http.MethodGet, "http://acme.example.com/", nil)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
}

func TestRequireTenant_RejectsRequestWithoutTenant(t *testing.T) {
	app := fiber.New()
	app.Use(middleware.RequireTenant(middleware.HostTenantResolver("example.com", slugLookup(nil))))
	app.Get("/", func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })

	req := httptest.NewRequest(http.MethodGet, "http://example.com/", nil)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("request without a resolved tenant must be rejected, got %d", resp.StatusCode)
	}
}

func TestRequireTenant_ResolverError(t *testing.T) {
	app := fiber.New()
	app.Use(middleware.RequireTenant(func(_ context.Context, _ string) (string, error) {
		return "", errors.New("lookup failed")
	}))
	app.Get("/", func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })

	req := httptest.NewRequest(http.MethodGet, "http://acme.example.com/", nil)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != fiber.StatusInternalServerError {
		t.Fatalf("resolver failure must be 500, got %d", resp.StatusCode)
	}
}

func TestRequireTenant_NilResolver(t *testing.T) {
	app := fiber.New()
	app.Use(middleware.RequireTenant(nil))
	app.Get("/", func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })

	req := httptest.NewRequest(http.MethodGet, "http://acme.example.com/", nil)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != fiber.StatusInternalServerError {
		t.Fatalf("unconfigured resolver must be 500, got %d", resp.StatusCode)
	}
}
