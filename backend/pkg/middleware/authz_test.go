package middleware_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"

	"github.com/afa/blueprint/backend/pkg/middleware"
)

type ownedDoc struct {
	ID      string
	OwnerID string
}

func docOwner(d *ownedDoc) string { return d.OwnerID }

func authzApp(docs map[string]*ownedDoc, calls *int) *fiber.App {
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("user_id", c.Get("X-User"))
		c.Locals("role", c.Get("X-Role"))
		return c.Next()
	})
	app.Get("/docs/:id", func(c *fiber.Ctx) error {
		*calls++
		doc, err := middleware.LoadOwned(c, c.Params("id"), func(_ context.Context, id string) (*ownedDoc, error) {
			d, ok := docs[id]
			if !ok {
				return nil, middleware.ErrResourceNotFound
			}
			return d, nil
		}, docOwner, "admin")
		if err != nil {
			return err
		}
		return c.JSON(fiber.Map{"id": doc.ID})
	})
	return app
}

func get(t *testing.T, app *fiber.App, path, user, role string) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if user != "" {
		req.Header.Set("X-User", user)
	}
	if role != "" {
		req.Header.Set("X-Role", role)
	}
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	return resp.StatusCode
}

func TestLoadOwned_OwnResource(t *testing.T) {
	calls := 0
	app := authzApp(map[string]*ownedDoc{"d1": {ID: "d1", OwnerID: "user-1"}}, &calls)

	if got := get(t, app, "/docs/d1", "user-1", "user"); got != 200 {
		t.Fatalf("owner should read own resource: got %d", got)
	}
}

func TestLoadOwned_ThirdPartyResourceIsMaskedAsNotFound(t *testing.T) {
	calls := 0
	app := authzApp(map[string]*ownedDoc{"d1": {ID: "d1", OwnerID: "user-2"}}, &calls)

	got := get(t, app, "/docs/d1", "user-1", "user")
	if got == fiber.StatusForbidden {
		t.Fatal("third-party resource must not be reported as 403")
	}
	if got != fiber.StatusNotFound {
		t.Fatalf("third-party resource must be masked as 404, got %d", got)
	}
}

func TestLoadOwned_MissingResourceIsNotFound(t *testing.T) {
	calls := 0
	app := authzApp(map[string]*ownedDoc{}, &calls)

	if got := get(t, app, "/docs/absent", "user-1", "user"); got != fiber.StatusNotFound {
		t.Fatalf("missing resource must be 404, got %d", got)
	}
}

func TestLoadOwned_OwnerlessResourceIsNotFound(t *testing.T) {
	calls := 0
	app := authzApp(map[string]*ownedDoc{"d1": {ID: "d1"}}, &calls)

	if got := get(t, app, "/docs/d1", "user-1", "user"); got != fiber.StatusNotFound {
		t.Fatalf("ownerless resource must be 404, got %d", got)
	}
}

func TestLoadOwned_AnonymousCallerIsNotFound(t *testing.T) {
	calls := 0
	app := authzApp(map[string]*ownedDoc{"d1": {ID: "d1", OwnerID: "user-1"}}, &calls)

	if got := get(t, app, "/docs/d1", "", ""); got != fiber.StatusNotFound {
		t.Fatalf("anonymous caller must be 404, got %d", got)
	}
}

func TestLoadOwned_StaffBypassesOwnership(t *testing.T) {
	calls := 0
	app := authzApp(map[string]*ownedDoc{"d1": {ID: "d1", OwnerID: "user-2"}}, &calls)

	if got := get(t, app, "/docs/d1", "admin-1", "admin"); got != 200 {
		t.Fatalf("staff must bypass ownership: got %d", got)
	}
}

func TestLoadOwned_EmptyIDDoesNotLoad(t *testing.T) {
	calls := 0

	// "/docs/" does not match the :id route; call the helper directly instead.
	fa := fiber.New()
	var status int
	fa.Get("/", func(c *fiber.Ctx) error {
		_, err := middleware.LoadOwned(c, "", func(_ context.Context, _ string) (*ownedDoc, error) {
			calls++
			return nil, middleware.ErrResourceNotFound
		}, docOwner)
		if err != nil {
			var fe *fiber.Error
			if errors.As(err, &fe) {
				status = fe.Code
				return nil
			}
			return err
		}
		status = 200
		return nil
	})
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	resp, err := fa.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if status != fiber.StatusNotFound {
		t.Fatalf("empty id must be 404, got %d", status)
	}
	if calls != 0 {
		t.Fatalf("empty id must not hit the loader, loader called %d times", calls)
	}
}

func TestLoadOwned_LoaderFailureIsPropagated(t *testing.T) {
	fa := fiber.New()
	fa.Get("/", func(c *fiber.Ctx) error {
		_, err := middleware.LoadOwned(c, "d1", func(_ context.Context, _ string) (*ownedDoc, error) {
			return nil, errors.New("connection reset")
		}, docOwner)
		return err
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-User", "user-1")
	resp, err := fa.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != fiber.StatusInternalServerError {
		t.Fatalf("unexpected loader error must surface as 500, got %d", resp.StatusCode)
	}
}

func TestLoadOwned_PgxNoRowsIsNotFound(t *testing.T) {
	fa := fiber.New()
	fa.Get("/", func(c *fiber.Ctx) error {
		_, err := middleware.LoadOwned(c, "d1", func(_ context.Context, _ string) (*ownedDoc, error) {
			return nil, pgx.ErrNoRows
		}, docOwner)
		return err
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-User", "user-1")
	resp, err := fa.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("pgx.ErrNoRows must be masked as 404, got %d", resp.StatusCode)
	}
}

func TestLoadOwned_NilResourceIsNotFound(t *testing.T) {
	fa := fiber.New()
	fa.Get("/", func(c *fiber.Ctx) error {
		_, err := middleware.LoadOwned(c, "d1", func(_ context.Context, _ string) (*ownedDoc, error) {
			return nil, nil
		}, docOwner)
		return err
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-User", "user-1")
	resp, err := fa.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("nil resource must be 404, got %d", resp.StatusCode)
	}
}
