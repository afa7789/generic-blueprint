// Command seed applies a deterministic demo profile to the database.
//
// Idempotency: every row is keyed by a UUID derived from a fixed namespace
// plus a stable string key, and each INSERT uses ON CONFLICT DO NOTHING.
// Re-running the command therefore inserts nothing, never duplicates a row
// and never rewrites an existing id. All writes happen in one transaction,
// so a failure halfway leaves the database untouched.
//
// Usage:
//
//	cd backend && go run ./cmd/seed
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/afa/blueprint/backend/migrations"
	"github.com/afa/blueprint/backend/pkg/config"
	"github.com/afa/blueprint/backend/pkg/database"
)

// seedNamespace is the fixed UUID namespace for every id derived by this
// command. Changing it forks the demo profile: the next run would create a
// second set of rows instead of reusing the existing ones.
var seedNamespace = uuid.MustParse("b9f8c1de-6a2e-4f5b-9d3a-1c7e5f2a4b60")

// demoPassword is the password of the seeded demo accounts. Override with
// SEED_DEMO_PASSWORD when the demo profile lands on a shared environment.
func demoPassword() string {
	if p := os.Getenv("SEED_DEMO_PASSWORD"); p != "" {
		return p
	}
	return "demo1234"
}

// rowID derives the deterministic UUID for a row of the demo profile.
// kind separates namespaces so "user:admin" and "plan:admin" differ.
func rowID(kind, key string) string {
	return uuid.NewSHA1(seedNamespace, []byte(kind+"\x00"+key)).String()
}

type seedUser struct {
	Key   string
	Email string
	Name  string
	Role  string
}

type seedPlan struct {
	Key      string
	Name     string
	Discount float64
}

type seedCategory struct {
	Key  string
	Name string
	Slug string
}

type seedProduct struct {
	Key      string
	Name     string
	Desc     string
	Price    float64
	Stock    int
	Category string // seedCategory.Key
}

type demoData struct {
	Users      []seedUser
	Plans      []seedPlan
	Categories []seedCategory
	Products   []seedProduct
}

// demoProfile is the demonstration dataset: roles (users), plans (discount
// groups) and the store catalog (categories + products).
func demoProfile() demoData {
	return demoData{
		Users: []seedUser{
			{Key: "admin", Email: "admin@blueprint.local", Name: "Blueprint Admin", Role: "admin"},
			{Key: "user", Email: "user@blueprint.local", Name: "Blueprint Demo", Role: "user"},
		},
		Plans: []seedPlan{
			{Key: "free", Name: "Free", Discount: 0},
			{Key: "pro", Name: "Pro", Discount: 10},
			{Key: "enterprise", Name: "Enterprise", Discount: 20},
		},
		Categories: []seedCategory{
			{Key: "courses", Name: "Courses", Slug: "courses"},
			{Key: "ebooks", Name: "E-books", Slug: "ebooks"},
			{Key: "licenses", Name: "Licenses", Slug: "licenses"},
		},
		Products: []seedProduct{
			{Key: "license-pro", Name: "Blueprint Pro License", Desc: "Commercial license for one product.", Price: 149.00, Stock: 999, Category: "licenses"},
			{Key: "course-go", Name: "Go + Fiber Course", Desc: "Build the backend from scratch.", Price: 249.00, Stock: 100, Category: "courses"},
			{Key: "course-vue", Name: "Vue 3 Deep Dive", Desc: "Composition API, routing and state.", Price: 199.00, Stock: 100, Category: "courses"},
			{Key: "ebook-design", Name: "Design System E-book", Desc: "Tokens, components and documentation.", Price: 39.90, Stock: 500, Category: "ebooks"},
			{Key: "ebook-deploy", Name: "Deploy Playbook", Desc: "Ship the stack to a VPS.", Price: 59.90, Stock: 500, Category: "ebooks"},
		},
	}
}

// counters tracks how many rows a seed step inserted versus found already
// present.
type counters struct {
	inserted int
	existing int
}

func (c *counters) add(inserted bool) {
	if inserted {
		c.inserted++
		return
	}
	c.existing++
}

func (c counters) String() string {
	return fmt.Sprintf("%d inserted, %d existing", c.inserted, c.existing)
}

type summary struct {
	Users      counters
	Plans      counters
	Categories counters
	Products   counters
}

// seedDemo writes the whole profile through tx. It is a no-op for rows that
// already exist and reports what happened for each group.
func seedDemo(ctx context.Context, tx pgx.Tx, data demoData, passwordHash string) (summary, error) {
	var s summary

	for _, u := range data.Users {
		inserted, err := execute(ctx, tx,
			`INSERT INTO users (id, email, password_hash, name, role, email_verified, email_verified_at)
			 VALUES ($1, $2, $3, $4, $5, true, NOW())
			 ON CONFLICT DO NOTHING`,
			rowID("user", u.Key), u.Email, passwordHash, u.Name, u.Role)
		if err != nil {
			return s, fmt.Errorf("seed user %s: %w", u.Email, err)
		}
		s.Users.add(inserted)
	}

	for _, p := range data.Plans {
		inserted, err := execute(ctx, tx,
			`INSERT INTO user_groups (id, name, discount_percentage)
			 VALUES ($1, $2, $3)
			 ON CONFLICT DO NOTHING`,
			rowID("plan", p.Key), p.Name, p.Discount)
		if err != nil {
			return s, fmt.Errorf("seed plan %s: %w", p.Name, err)
		}
		s.Plans.add(inserted)
	}

	categoryIDs := make(map[string]string, len(data.Categories))
	for _, c := range data.Categories {
		id := rowID("category", c.Key)
		inserted, err := execute(ctx, tx,
			`INSERT INTO categories (id, name, slug)
			 VALUES ($1, $2, $3)
			 ON CONFLICT DO NOTHING`,
			id, c.Name, c.Slug)
		if err != nil {
			return s, fmt.Errorf("seed category %s: %w", c.Slug, err)
		}
		categoryIDs[c.Key] = id
		s.Categories.add(inserted)
	}

	for _, p := range data.Products {
		categoryID, ok := categoryIDs[p.Category]
		if !ok {
			return s, fmt.Errorf("seed product %s: unknown category %q", p.Key, p.Category)
		}
		inserted, err := execute(ctx, tx,
			`INSERT INTO products (id, name, description, price, stock, category_id, images, is_active)
			 VALUES ($1, $2, $3, $4, $5, $6, '[]'::jsonb, true)
			 ON CONFLICT DO NOTHING`,
			rowID("product", p.Key), p.Name, p.Desc, p.Price, p.Stock, categoryID)
		if err != nil {
			return s, fmt.Errorf("seed product %s: %w", p.Name, err)
		}
		s.Products.add(inserted)
	}

	return s, nil
}

// execute runs one idempotent INSERT and reports whether a row was created.
func execute(ctx context.Context, tx pgx.Tx, sql string, args ...any) (bool, error) {
	tag, err := tx.Exec(ctx, sql, args...)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func main() {
	flag.Parse()

	if err := run(context.Background()); err != nil {
		log.Fatalf("seed: %v", err)
	}
}

func run(ctx context.Context) error {
	cfg := config.Load()

	if err := database.RunMigrations(migrations.FS, cfg.DBMURL); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}

	pool, err := database.NewPool(cfg.DBURL)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer pool.Close()

	hash, err := bcrypt.GenerateFromPassword([]byte(demoPassword()), cfg.BcryptCost)
	if err != nil {
		return fmt.Errorf("hash demo password: %w", err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	// No-op once the transaction is committed.
	defer func() {
		if err := tx.Rollback(ctx); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			log.Printf("seed: rollback failed: %v", err)
		}
	}()

	s, err := seedDemo(ctx, tx, demoProfile(), string(hash))
	if err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	log.Printf("seed: demo profile applied")
	log.Printf("  users      %s", s.Users)
	log.Printf("  plans      %s", s.Plans)
	log.Printf("  categories %s", s.Categories)
	log.Printf("  products   %s", s.Products)
	log.Printf("  login      admin@blueprint.local / %s", demoPassword())
	return nil
}
