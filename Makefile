.PHONY: up down logs backend frontend build deploy ngrok \
	test test-backend test-kit test-blueprint test-harness test-frontend test-integration \
	lint lint-backend lint-frontend lint-ci lint-blueprint lint-kit-boundary lint-kit \
	fmt fmt-backend fmt-frontend fmt-check \
	typecheck tidy vet \
	deadcode deadcode-backend deadcode-frontend \
	security-scan bench \
	vulncheck swagger e2e visual check ci clean help seed install-hooks \
	dev-up dev-down dev-env dev-backend dev-test test-scripts \
	ux-review ux-review-test check-harness-kit check-frontend-kit new-project build-blueprint

# === Local Development (tudo via Docker, 1 porta) ===

up:
	@docker compose up -d --build
	@echo ""
	@echo "  ┌──────────────┬──────────────────────────────────────┐"
	@echo "  │ Service      │ URL                                  │"
	@echo "  ├──────────────┼──────────────────────────────────────┤"
	@echo "  │ App          │ http://localhost                     │"
	@echo "  │ API          │ http://localhost/api/v1/...          │"
	@echo "  │ Health       │ http://localhost/healthz             │"
	@echo "  │ pgweb        │ http://localhost/pgweb/              │"
	@echo "  │ Grafana      │ http://localhost/grafana/ (admin/bp) │"
	@echo "  │ Prometheus   │ http://localhost/prometheus/         │"
	@echo "  │ pgAdmin      │ http://localhost:5050                │"
	@echo "  │ Mailhog      │ http://localhost:8025                │"
	@echo "  │ Telegram     │ http://localhost:8899                │"
	@echo "  └──────────────┴──────────────────────────────────────┘"
	@echo ""
	@echo "  Share: ngrok http 80"
	@echo ""
	@echo "  Logs:   make logs"
	@echo "  Stop:   make down"
	@echo "  Share:  make ngrok"

down:
	docker compose down

logs:
	docker compose logs -f

logs-backend:
	docker compose logs -f backend

logs-frontend:
	docker compose logs -f frontend

# Share via ngrok (single port)
ngrok:
	@echo "Sharing http://localhost:80 via ngrok..."
	@echo "Run: ngrok http 80"
	@ngrok http 80

# === Run without Docker (local Go + Bun) ===

backend:
	@set -a && . ./.env && set +a && cd backend && go run ./cmd/server

frontend:
	cd frontend && bun run dev

# === Build (production binaries) ===

## Binaries shipped by `make build-backend`, as <output-name>:<cmd dir>.
## Add a new backend/cmd/<dir> here — the recipe never changes.
BACKEND_BINS ?= api:server health:health worker:worker

build-backend:
	@for spec in $(BACKEND_BINS); do \
		name=$${spec%%:*}; dir=$${spec##*:}; \
		test -d backend/cmd/$$dir || { echo "backend/cmd/$$dir is listed in BACKEND_BINS but does not exist"; exit 1; }; \
		echo "==> build/blueprint-$$name (backend/cmd/$$dir)"; \
		( cd backend && CGO_ENABLED=0 go build -ldflags="-s -w" -o ../build/blueprint-$$name ./cmd/$$dir ) || exit 1; \
	done

build-frontend:
	cd frontend && bun run build

build: build-backend build-frontend

# === Project generator (cmd/blueprint) ===
# Clones this repo's shell into a new project, rewrites its module path and its
# operational identity, and imports the kit modules instead of copying them.

## Build the project generator into build/blueprint-new.
build-blueprint:
	@mkdir -p build
	cd cmd/blueprint && GOWORK=off go build -o ../../build/blueprint-new .

## Scaffold a new project from this shell (kits imported, never copied).
##   make new-project NAME=acme-shop
##   make new-project NAME=acme-shop NEW_DIR=/tmp/acme-shop NEW_ARGS="-module github.com/acme/acme-shop/backend"
NEW_DIR ?= ../$(NAME)
new-project: build-blueprint
	@test -n "$(NAME)" || { echo "Usage: make new-project NAME=<name> [NEW_DIR=<dir>] [NEW_ARGS=<flags>]"; exit 1; }
	./build/blueprint-new new -dir $(NEW_DIR) $(NEW_ARGS) $(NAME)

# === Deploy (VPS) — immutable artifacts via CI ===
# Production deploys run automatically via GitHub Actions (deploy.yml).
# The commands below are kept for manual/emergency use on the VPS.

deploy-backend:
	bash scripts/deploy.sh --backend

deploy-frontend:
	bash scripts/deploy.sh --frontend

deploy:
	bash scripts/deploy.sh --all

deploy-dry:
	bash scripts/deploy.sh --all --dry-run

deploy-native:
	@echo "Usage: make deploy-native RELEASE_ID=<sha>"
	@echo "  Run this ON THE VPS after CI uploads the release artifact."
	bash scripts/deploy-native.sh "$(RELEASE_ID)"

# === Quality: test, lint, format, typecheck ===

## Run all tests (backend + frontend, kit modules and the project generator
## included) — the CI `unit` lane
test: test-backend test-kit test-blueprint test-frontend

## Integration lane: the destructive, database-backed tests behind the
## `integration` build tag. They drop schema public and truncate receipt tables,
## so the lane only ever points at a throwaway Postgres/Redis: TEST_DATABASE_URL
## and REDIS_URL are the explicit opt-in, and DATABASE_URL is never consulted —
## the same rule as the migrations suite's own guard (bp-audit-008). With neither
## variable set the lane discovers the embedded dev stack (scripts/dev_stack.sh,
## also throwaway) and refuses when that is not up, rather than skipping silently.
## Packages run serially (`-p 1`) because they share one throwaway database: the
## migrations suite drops the public schema the notification tests write to.
test-integration:
	@set -eu; \
	dsn="$${TEST_DATABASE_URL:-}"; redis="$${REDIS_URL:-}"; \
	if [ -z "$$dsn" ] || [ -z "$$redis" ]; then \
		env_file=backend/tmp/devstack/dev.env; \
		if [ -f "$$env_file" ]; then \
			echo "[integration] TEST_DATABASE_URL/REDIS_URL unset — using the throwaway embedded dev stack ($$env_file)"; \
			[ -n "$$dsn" ] || dsn="$$(sed -n 's/^DATABASE_URL=//p' "$$env_file")"; \
			[ -n "$$redis" ] || redis="$$(sed -n 's/^REDIS_URL=//p' "$$env_file")"; \
		fi; \
	fi; \
	if [ -z "$$dsn" ] || [ -z "$$redis" ]; then \
		echo "[integration] refusing to run: set TEST_DATABASE_URL and REDIS_URL to a throwaway Postgres/Redis." >&2; \
		echo '[integration] e.g. make dev-up && eval "$$(scripts/dev_stack.sh env)".' >&2; \
		echo "[integration] DATABASE_URL alone is never used: the suite drops schema public." >&2; \
		exit 1; \
	fi; \
	cd backend && TEST_DATABASE_URL="$$dsn" REDIS_URL="$$redis" \
		go test ./... -race -count=1 -tags=integration -p 1

test-backend:
	cd backend && go test ./... -race -count=1

## Test: every kit module, walked the same way `lint-kit` walks them (every
## backend/kit/*/go.mod) with GOWORK=off. `cd backend && go test ./...` never
## crosses into a separate module, so without this target a kit failing test —
## or a kit's test at all — executes in no lane. The module count is printed so
## a traversal that matches nothing fails loudly instead of reporting success.
test-kit:
	@modules=0; failed=0; \
	for gomod in backend/kit/*/go.mod; do \
		[ -f "$$gomod" ] || continue; \
		dir=$${gomod%/go.mod}; \
		modules=$$((modules + 1)); \
		echo "==> go test $$dir"; \
		( cd "$$dir" && GOWORK=off go test ./... -race -count=1 ) || failed=$$((failed + 1)); \
	done; \
	if [ "$$modules" -eq 0 ]; then \
		echo "FAIL: no kit module found (backend/kit/*/go.mod)"; exit 1; \
	fi; \
	if [ "$$failed" -ne 0 ]; then \
		echo "FAIL: $$failed of $$modules kit module(s) failed"; exit 1; \
	fi; \
	echo "OK: $$modules kit module(s) tested"

## Test: the project generator module (cmd/blueprint). It is its own Go module,
## so `go test ./...` from backend/ never crosses into it — without this target
## the generator's own tests (including the kit-mount regression that is the
## fail-before proof of the scaffold fix) execute in no lane. GOWORK=off tests
## it against its own go.mod, the way it is built.
test-blueprint:
	cd cmd/blueprint && GOWORK=off go test ./... -race -count=1

test-frontend:
	cd frontend && bun run test:coverage

## @afa/bp-kit published-surface gate (FEAT-163): build the package the way
## `prepack` publishes it, then prove the surface is logic-only — the four logic
## layers and no import of the visual shell. `frontend/kit/bp-kit/check-logic-only.sh`
## documents `sh check-logic-only.sh` as verification by command; this target is
## the lane that runs it, against the artefact a consumer actually installs.
check-frontend-kit:
	cd frontend/kit/bp-kit && bun run build && sh check-logic-only.sh

## Lint (static analysis). Backend uses golangci-lint; frontend uses vue-tsc typecheck.
lint: lint-kit-boundary lint-kit lint-backend lint-frontend lint-blueprint

## Lint lane as CI runs it: vet + golangci-lint + vue-tsc.
lint-ci: vet lint-kit-boundary lint-kit lint-backend lint-frontend lint-blueprint

## Kit gates. `backend/kit/**` are seven separate Go modules, so the backend run
## (`./...` from backend/) never sees them: they need their own gate.
## Reached from `make lint` (pre-push hook) and `make lint-ci` (CI), so the command
## a human runs is the command the gate runs.
##
## Boundary: no kit module may import backend/internal/** (rule 3).
lint-kit-boundary:
	@sh backend/kit/check-boundary.sh

## Lint: golangci-lint per kit module with the backend config and GOWORK=off.
## Same traversal as check-boundary.sh (every backend/kit/*/go.mod) so the two kit
## gates agree on what a kit module is. GOWORK=off keeps each module linted against
## its own go.mod, exactly as it is published and consumed.
lint-kit:
	@GOLANGCI=$$(command -v golangci-lint || ls $$(go env GOPATH)/bin/golangci-lint 2>/dev/null); \
	if [ -z "$$GOLANGCI" ]; then \
		echo "golangci-lint not found. Install: brew install golangci-lint"; exit 1; \
	fi; \
	modules=0; failed=0; \
	for gomod in backend/kit/*/go.mod; do \
		[ -f "$$gomod" ] || continue; \
		dir=$${gomod%/go.mod}; \
		modules=$$((modules + 1)); \
		echo "==> golangci-lint $$dir"; \
		( cd "$$dir" && GOWORK=off "$$GOLANGCI" run --config ../../.golangci.yml ./... ) || failed=$$((failed + 1)); \
	done; \
	if [ "$$modules" -eq 0 ]; then \
		echo "FAIL: no kit module found (backend/kit/*/go.mod)"; exit 1; \
	fi; \
	if [ "$$failed" -ne 0 ]; then \
		echo "FAIL: $$failed of $$modules kit module(s) with lint findings"; exit 1; \
	fi; \
	echo "OK: $$modules kit module(s) linted"

lint-backend:
	@GOLANGCI=$$(command -v golangci-lint || ls $$(go env GOPATH)/bin/golangci-lint 2>/dev/null); \
	if [ -z "$$GOLANGCI" ]; then \
		echo "golangci-lint not found. Install: brew install golangci-lint"; exit 1; \
	fi; \
	cd backend && $$GOLANGCI run --build-tags=$(INTEGRATION_TAGS) ./...

## The generator is its own module (cmd/blueprint), so `lint-backend` never sees
## it; it runs under the backend config to keep one bar for the whole repo.
lint-blueprint:
	@GOLANGCI=$$(command -v golangci-lint || ls $$(go env GOPATH)/bin/golangci-lint 2>/dev/null); \
	if [ -z "$$GOLANGCI" ]; then \
		echo "golangci-lint not found. Install: brew install golangci-lint"; exit 1; \
	fi; \
	cd cmd/blueprint && GOWORK=off $$GOLANGCI run --config ../../backend/.golangci.yml ./...

lint-frontend: typecheck

typecheck:
	# `vue-tsc -b` (build mode) is what `bun run build` runs and is the only form that
	# type-checks the referenced projects: the root tsconfig has `files: []`, so a bare
	# `vue-tsc --noEmit` checks nothing and this lane was vacuous.
	cd frontend && bun run vue-tsc -b

## Format code in place
fmt: fmt-backend fmt-frontend

fmt-backend:
	cd backend && gofmt -s -w . && go vet ./...

## Verify formatting without rewriting. FILES=<list> checks just those paths —
## that is how the pre-commit hook keeps its budget (staged files only).
fmt-check:
	@if [ -n "$(FILES)" ]; then unformatted=$$(gofmt -l $(FILES)); else unformatted=$$(gofmt -l backend); fi; \
	if [ -n "$$unformatted" ]; then echo "gofmt would rewrite:"; echo "$$unformatted"; exit 1; fi

fmt-frontend:
	@echo "(no formatter configured for frontend — skipping)"

## Build tag the database-backed test files carry; the static lanes below pass it
## so tagging a test out of the unit lane does not also tag it out of the gate.
INTEGRATION_TAGS ?= integration

vet:
	cd backend && go vet -tags=$(INTEGRATION_TAGS) ./...

## Vulnerability scan (Go dependencies).
## Pinned on purpose: `@latest` breaks the CI lane whenever x/vuln's own go
## directive moves past the setup-go toolchain (GOTOOLCHAIN=local). Same reason
## CI pins golangci-lint.
vulncheck:
	cd backend && go run golang.org/x/vuln/cmd/govulncheck@v1.7.0 ./...

## Security lane: govulncheck + secret scan (the CI `security` lane's commands).
## gitleaks is optional locally; CI runs it as an action. A missing scanner is
## reported, never silently skipped.
security-scan: vulncheck
	@GITLEAKS=$$(command -v gitleaks || true); \
	if [ -z "$$GITLEAKS" ]; then \
		echo "gitleaks not installed — secret scan skipped (CI runs the gitleaks action). Install: brew install gitleaks"; \
	else \
		$$GITLEAKS detect --no-banner --redact --source .; \
	fi

## Benchmarks: run every Go benchmark, no test body alongside.
bench:
	cd backend && go test ./... -run '^$$' -bench . -benchmem

## Generate OpenAPI/Swagger docs
swagger:
	cd backend && go run github.com/swaggo/swag/cmd/swag@latest init \
		--generalInfo cmd/server/main.go \
		--output docs/swagger \
		--parseDependency --parseDepth 2

## E2E (root Playwright harness; bring the stack up first with `make up`)
e2e:
	npm run test:e2e

## Visual regression snapshots (FEAT-111) — manual lane: run `make up` first; needs a baseline for your platform
# Only the `darwin` baselines are versioned (text rasterisation differs per OS),
# so CI's ubuntu runners have none — this lane stays out of `ci`/`.github/workflows`.
# Determinism check (two runs, sha256 per capture): node e2e/visual/check-determinism.mjs
visual:
	npx playwright test --config e2e/visual/playwright.config.ts

tidy:
	cd backend && go mod tidy

## Dead code inspection (report only — no lane consumes it; not a gate).
## `x/tools/deadcode` computes reachability from ./cmd entrypoints alone, so a
## symbol whose only consumers are tests or another module is reported while
## being live (the vetted rows are in .claude/FALSE_POSITIVES.md), and the
## frontend tools carry no baseline. A report that cannot fail is a report, not a
## gate: read it, decide, and use `make lint-ci` (golangci-lint `unused`) for the
## enforced dead-code bar.
## Backend: golangci-lint (unused/unparam/ineffassign — enforced in lint-backend)
##          + x/tools/deadcode for reachability from main entrypoints.
## Frontend: knip (unused exports/files/deps) + depcheck (orphan package.json deps).
deadcode: deadcode-backend deadcode-frontend

deadcode-backend:
	@echo "==> staticcheck/unused/unparam (via golangci-lint)"
	@$(MAKE) lint-backend
	@echo ""
	@echo "==> deadcode (reachability from ./cmd entrypoints)"
	cd backend && go run golang.org/x/tools/cmd/deadcode@latest ./cmd/...

deadcode-frontend:
	@echo "==> knip (unused exports/files/deps)"
	cd frontend && bunx --bun knip --reporter compact || true
	@echo ""
	@echo "==> depcheck (orphan package.json deps)"
	cd frontend && bunx --bun depcheck || true

## Aggregate checks used locally and in CI
check: fmt-backend lint test

## Every CI lane, locally. The workflow drives the lane targets one by one
## (security-scan, lint-ci, test-backend/test-kit/test-blueprint/test-frontend,
## check-frontend-kit, test-harness, test-integration, build, e2e); this aggregate
## runs the ones that need no built stack. `test-integration` does need a throwaway
## Postgres/Redis and discovers the embedded dev stack, so run `make dev-up` first
## when no variable is set.
ci: security-scan lint-ci test test-harness check-frontend-kit test-integration
	@echo "CI lanes passed locally."

clean:
	rm -rf build/ frontend/dist/ backend/tmp/

## List every documented target (`## ` line directly above it).
help:
	@awk 'BEGIN { doc = "" } /^## / { if (doc == "") doc = substr($$0, 4); next } /^[a-zA-Z0-9_-]+:/ { split($$0, t, ":"); if (doc != "") printf "  \033[36m%-20s\033[0m %s\n", t[1], doc; doc = "" }' $(MAKEFILE_LIST)

# === Admin User ===

# Promote user to admin (user must already exist - register first at /register)
# make promote-admin email=example@e-mail.com
promote-admin:
	@docker compose exec -T postgres psql -U blueprint -d blueprint -c "UPDATE users SET role = 'admin' WHERE email = '$(email)';"

# === Demo Seed ===

# Apply the deterministic demo profile (roles, plans, catalog). Re-runnable:
# a second run inserts nothing and never rewrites an existing id.
# make seed  — or with a custom password: SEED_DEMO_PASSWORD=... make seed
seed:
	@set -a && . ./.env && set +a && cd backend && go run ./cmd/seed

# === Dev stack without Docker (embedded Postgres + Redis) ===

# Start/stop PostgreSQL and Redis locally, no Docker and no system install.
# `dev-env` prints the DSNs for the shell; `make dev-backend` uses them.
dev-up:
	@scripts/dev_stack.sh up

dev-down:
	@scripts/dev_stack.sh down

dev-env:
	@scripts/dev_stack.sh env

dev-backend:
	@eval "$$(scripts/dev_stack.sh env)" && cd backend && go run ./cmd/server

## Run the backend suite against the embedded stack (requires `make dev-up`)
dev-test:
	@eval "$$(scripts/dev_stack.sh env)" && cd backend && go test ./... -race -count=1

# === Operation script harness (stubs, no host access) ===

## Run scripts/tests/*.sh: deploy/backup flows, success and failure paths
test-scripts:
	@bash scripts/tests/run.sh

# === Git hooks (lefthook) — the single gate before commit/push ===

## Install the git hooks declared in lefthook.yml (pre-commit, commit-msg, pre-push).
## Needed once per clone: hooks live in .git/hooks and are not versioned.
install-hooks:
	@command -v lefthook >/dev/null 2>&1 || { echo "lefthook not found. Install: brew install lefthook"; exit 1; }
	lefthook install
	@lefthook dump >/dev/null && echo "hooks installed — pre-commit (fast lane), commit-msg (commitlint), pre-push (lint + test in parallel)"

# === UX review (T-43: catalogue, capture, audit, consolidated report) ===

## Capture + audit every catalogued screen/state/viewport into .ux-review/out.
## Fails (exit 1) when .ux-review/budget.yaml is violated. UX_BASE_URL defaults
## to http://localhost, so bring the stack up first (`make up`).
##   make ux-review                                  # full matrix
##   make ux-review UX_ARGS="--screen store-index"   # one screen
##   make ux-review UX_ARGS="--repeat 2"             # + reproducibility check
ux-review:
	node .ux-review/tools/run.mjs $(UX_ARGS)

## Decision-level tests of the review pipeline (catalogue, fixtures, budget).
ux-review-test:
	node --test .ux-review/tools/__tests__/*.test.mjs

## Harness-kit contract verifier: version, artefacts, pinned helper exports, the
## env contract and the Node-only runtime — documented as
## `node .ux-review/tools/check-kit.mjs` in docs/HARNESS-KIT.md §4.
check-harness-kit:
	node .ux-review/tools/check-kit.mjs

## Harness-kit lane: the pipeline's decision tests + the kit contract verifier,
## both Node-only (no stack, no browser). This is the target the CI `e2e` lane
## runs, so neither check is left without a runner.
test-harness: ux-review-test check-harness-kit
