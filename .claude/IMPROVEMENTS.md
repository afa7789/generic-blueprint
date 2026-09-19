# Melhorias adiadas — índice

Este arquivo não mantém mais o conteúdo dos itens. O registro curado de cada
item adiado (motivo, repro e gatilho de reabertura) vive em um único lugar:

- **Itens adiados:** `docs/DEFERRED.md` — DEF-001 a DEF-008.
- **Decisões arquiteturais e critérios de reabertura:** `docs/adr/README.md` e
  `docs/adr/ADR-001-fronteira-de-kit.md`.
- **Contrato do pipeline assíncrono e lacunas declaradas:**
  `docs/PIPELINE.md`.

Regra: não duplicar item aqui. Um item novo entra em `docs/DEFERRED.md` com os
três campos obrigatórios; este índice só muda se a localização canônica dos
registros mudar.

## Itens hoje registrados em `docs/DEFERRED.md`

- `DEF-001` — fluxo de verificação de e-mail pela metade.
- `DEF-002` — reset de senha é placeholder.
- `DEF-003` — prefixo de upload controlado pelo cliente.
- `DEF-004` — tabela `health_checks` órfã.
- `DEF-005` — handlers sem cobertura de teste.
- `DEF-006` — runtime assíncrono com workers separados.
- `DEF-007` — envio de e-mail desacoplado da resposta HTTP.
- `DEF-008` — ativação dos subsistemas desligados por flag.


## repo-audit FULL — below the import filter (109 findings)

Recorded, not scheduled. The loop's import filter keeps only actionable + high-confidence +
immediate/high-priority findings; everything else lives here so it is not re-discovered.
Source: `.claude/AUDIT.yaml`.

- AUDIT-004 [moderate/security/None/actionable] useTheme.applyTheme injects unsanitized brand-kit strings into a <style> element (CSS injection) -> frontend/src/composables/useTheme.ts
- AUDIT-005 [moderate/security/None/actionable] Admin/AI-authored HTML is rendered with v-html and no sanitizer anywhere in the stack -> frontend/src/views/LegalPage.vue
- AUDIT-006 [moderate/security/None/actionable] pprof is bound to 0.0.0.0 in the dev stack and the nginx allow-list cannot deny it -> docker-compose.yml
- AUDIT-018 [moderate/correctness/None/needs_investigation] Order creation never decrements product stock, so the out-of-stock check cannot track sales -> backend/internal/handlers/store.go
- AUDIT-019 [moderate/duplication/None/actionable] Coupon validity rules are duplicated in order creation with divergent failure semantics -> backend/internal/handlers/store.go
- AUDIT-020 [moderate/dead_code/None/actionable] BlogHandler.AdminUploadCover is unregistered dead code; the admin UI uploads covers through /admin/upload -> backend/internal/handlers/blog.go
- AUDIT-021 [moderate/dead_code/None/actionable] sqlc-generated query layer has no consumer and duplicates the hand-written repository -> backend/internal/infrastructure/sqlc
- AUDIT-022 [moderate/testing/None/needs_investigation] Kit modules sit outside every test, lint, vet and reachability lane -> Makefile
- AUDIT-023 [moderate/testing/None/actionable] kit/pix, the PIX BRCode payload generator, has no test anywhere -> backend/kit/pix/brcode.go
- AUDIT-024 [moderate/reliability/None/actionable] SMTPMailer.Send ignores its context and net/smtp dials without a timeout -> backend/kit/email/smtp.go
- AUDIT-025 [moderate/simplification/None/actionable] Self-marked pass-through shims over kit packages remain in pkg -> backend/pkg/database/db.go
- AUDIT-026 [moderate/configuration_hygiene/None/actionable] Config fields are written by Load and never read -> backend/pkg/config/config.go
- AUDIT-027 [moderate/correctness/None/actionable] Telegram alert URL is built with unescaped interpolation and its response is ignored -> backend/cmd/health/main.go
- AUDIT-028 [moderate/duplication/None/actionable] Test harness re-registers the server route table and has already diverged from it -> backend/internal/testutil/harness.go
- AUDIT-029 [moderate/duplication/None/actionable] 19 admin child routes repeat the parent's requiresAuth/requiresRole meta that vue-router already merges -> frontend/src/router/index.ts
- AUDIT-030 [moderate/duplication/None/actionable] AdminLayout, UserLayout and StoreLayout are three copies of one sidebar shell -> frontend/src/views/Admin/AdminLayout.vue
- AUDIT-031 [moderate/contract_consistency/None/actionable] Order status to tone map duplicated five times and contradicts itself -> frontend/src/views/User/UserOrders.vue
- AUDIT-032 [moderate/contract_consistency/None/actionable] Destructive flows use native confirm()/alert() instead of the ConfirmDialog primitive -> frontend/src/components/common/ConfirmDialog.vue
- AUDIT-033 [moderate/contract_consistency/None/actionable] Focus styling in pages bypasses the focus tokens and .u-focus-ring -> frontend/src/views/Login.vue
- AUDIT-034 [moderate/correctness/None/actionable] Form labels are not associated with their inputs -> frontend/src/views/User/UserPassword.vue
- AUDIT-035 [moderate/correctness/None/actionable] Click actions placed on non-interactive elements are unreachable by keyboard -> frontend/src/components/common/UpdateToast.vue
- AUDIT-036 [moderate/reliability/None/actionable] Direct fetch calls bypass the typed API client and skip the response status check -> frontend/src/views/Admin/AdminBlog.vue
- AUDIT-037 [moderate/reliability/None/actionable] Generator rewrite steps no-op silently when their literal anchors change, with no verification of the produced clone -> cmd/blueprint/scaffold.go
- AUDIT-038 [moderate/testing/None/actionable] cmd/blueprint has no tests for its non-trivial rewrite logic -> cmd/blueprint/main.go
- AUDIT-039 [moderate/contract_consistency/None/actionable] The documented data-testid locator convention is neither followed by the in-scope suites nor enforced by any lane -> e2e/README.md
- AUDIT-040 [moderate/dependency_hygiene/None/actionable] The published harness kit imports 'playwright' while its manifest declares only an optional @playwright/test peer -> .ux-review/package.json
- AUDIT-043 [moderate/configuration_hygiene/None/actionable] Production PGWEB_URL points at the health-monitor port and no pgweb service exists -> scripts/setup-vps.sh
- AUDIT-044 [moderate/contract_consistency/None/actionable] Committed OpenAPI spec is stale and has no freshness gate -> Makefile
- AUDIT-045 [moderate/duplication/None/actionable] The released binary list lives in four places -> Makefile
- AUDIT-046 [moderate/testing/None/actionable] The integration lane re-runs the unit suite because no test uses the tag -> .github/workflows/ci.yml
- AUDIT-047 [moderate/developer_experience/None/actionable] Local gate never runs sqlc diff or go vet, and `make check` mutates instead of checking -> lefthook.yml
- AUDIT-048 [moderate/observability/None/actionable] Production Prometheus scrapes /healthz while the app publishes /metrics -> scripts/setup-vps.sh
- AUDIT-049 [moderate/contract_consistency/None/actionable] Pages use raw px for spacing, typography and radius, which the lint does not measure -> frontend/src/components/admin/HelperBox.vue
- AUDIT-050 [low/correctness/None/actionable] pixConfigRepo.Update targets a hard-coded primary key while Get reads LIMIT 1 -> backend/internal/infrastructure/adapter.go
- AUDIT-052 [low/duplication/None/actionable] Mailer provider selection is implemented twice with divergent fallback semantics -> backend/pkg/email/mailer.go
- AUDIT-053 [low/duplication/None/actionable] Probe name/type duplicated in every check, and probe status round-trips through kitmetrics.Status -> backend/cmd/health/main.go
- AUDIT-054 [low/reliability/None/actionable] Redis probe reads the DBSIZE reply and discards it, then reports DBSIZE OK -> backend/cmd/health/main.go
- AUDIT-055 [low/testing/None/actionable] The health binary has no tests despite owning 10 probes, status mapping and alerting -> backend/cmd/health/main.go
- AUDIT-056 [low/performance/None/actionable] Two /api/v1/auth/me requests fire on a cold load (main.ts and the router guard) -> frontend/src/main.ts
- AUDIT-057 [low/duplication/None/actionable] Role hierarchy is encoded twice: rolesFor() in services/access.ts and isOperator in stores/auth.ts -> frontend/src/services/access.ts
- AUDIT-059 [low/configuration_hygiene/None/actionable] Go and Bun versions are literals in two workflow files -> .github/workflows/ci.yml
- AUDIT-060 [low/duplication/None/actionable] handlers.MailNotifier is a duplicate of kit/email.Mailer -> backend/internal/handlers/auth.go
- AUDIT-061 [low/legacy/None/actionable] createOrderRequest.Shipping is a legacy request alias with no producer -> backend/internal/handlers/store.go
- AUDIT-062 [low/duplication/None/actionable] Blog list returns the same array under both 'data' and 'posts' -> backend/internal/handlers/blog.go
- AUDIT-063 [low/correctness/None/actionable] RetryExecution accepts an execution id from another job and ignores it -> backend/internal/handlers/jobs.go
- AUDIT-064 [low/contract_consistency/None/needs_investigation] GET /orders/me is the only store route with no store_enabled gate -> backend/cmd/server/main.go
- AUDIT-065 [low/simplification/None/actionable] ReadOnly is an always-true field on three response/store structs -> backend/internal/handlers/viewer.go
- AUDIT-066 [low/duplication/None/needs_investigation] In-memory map+mutex+TTL-reap store is reimplemented six times -> backend/internal/handlers/auth.go
- AUDIT-067 [low/dead_code/None/actionable] Seven kit storage re-exports in domain/storage.go have no consumers -> backend/internal/domain/storage.go
- AUDIT-068 [low/dead_code/None/actionable] Unused exported accessors on the storage implementations -> backend/internal/infrastructure/storage/s3.go
- AUDIT-069 [low/dead_code/None/actionable] domain.HealthCheck struct is unused and mirrors the orphan health_checks table -> backend/internal/domain/entity.go
- AUDIT-070 [low/dead_code/None/actionable] ErrQuarantined and IsQuarantined can never be produced or called -> backend/kit/storage/storage.go
- AUDIT-071 [low/duplication/None/actionable] metrics BlueprintFamilies hand-duplicates the shell metric definitions with no cross-check -> backend/kit/metrics/catalog.go
- AUDIT-072 [low/performance/None/actionable] S3Store.Put buffers the whole object in memory while LocalStore streams -> backend/kit/storage/s3.go
- AUDIT-073 [low/reliability/None/actionable] RateLimit evaluates the counter with context.Background(), discarding the request context -> backend/kit/middleware/ratelimit.go
- AUDIT-074 [low/observability/None/actionable] AppErrorsTotal metric is registered but never incremented -> backend/pkg/metrics/metrics.go
- AUDIT-077 [low/duplication/None/actionable] RequestSizeLimit duplicates the kit per-route/global body ceiling -> backend/pkg/middleware/security.go
- AUDIT-078 [low/configuration_hygiene/None/actionable] SecurityHeaders reads ENV/FRONTEND_URL directly, duplicating config.Load -> backend/pkg/middleware/security.go
- AUDIT-080 [low/reliability/None/actionable] Logger spawns an unbounded goroutine per database log write -> backend/pkg/logger/logger.go
- AUDIT-081 [low/dead_code/None/actionable] Unused CheckType and CheckStatus enums in the health binary -> backend/cmd/health/main.go
- AUDIT-082 [low/dead_code/None/actionable] checkBackup's empty-path guard is unreachable -> backend/cmd/health/main.go
- AUDIT-083 [low/dependency_hygiene/None/actionable] lib/pq is a second Postgres driver pulled in only by the health probe -> backend/cmd/health/main.go
- AUDIT-084 [low/dead_code/None/actionable] Harness.StorageHandler and Harness.StorageRoot are exported with no external consumer -> backend/internal/testutil/harness.go
- AUDIT-085 [low/configuration_hygiene/None/actionable] TELEGRAM_CHAT_ID bypasses loadConfig while every other setting goes through it -> backend/cmd/health/main.go
- AUDIT-086 [low/dead_code/None/actionable] --filter-icon is a layer-1 token whose only consumer is the dead #social rule -> frontend/src/styles/tokens.css
- AUDIT-087 [low/dead_code/None/actionable] siteModules exposes write-only state: ready, loading and bannersEnabled have no reader -> frontend/src/services/siteModules.ts
- AUDIT-088 [low/dead_code/None/actionable] formatRelativeTime (and FORMAT_LOCALE export) has no production consumer -> frontend/src/utils/format.ts
- AUDIT-089 [low/simplification/None/actionable] formatCurrency has two import paths: utils/currency.ts and the re-export in utils/format.ts -> frontend/src/utils/format.ts
- AUDIT-090 [low/reliability/None/actionable] cart store parses localStorage without a guard and persists items but not discount/couponCode -> frontend/src/stores/cart.ts
- AUDIT-091 [low/dead_code/None/actionable] requiresEntitlement is a route-meta branch no route sets -> frontend/src/services/routeGuard.ts
- AUDIT-092 [low/dead_code/None/needs_investigation] entitlements.ready is write-only; setEntitlements/resetEntitlements have no production caller -> frontend/src/services/entitlements.ts
- AUDIT-093 [low/contract_consistency/None/actionable] AccessibilityBar conveys its state only through color -> frontend/src/components/common/AccessibilityBar.vue
- AUDIT-095 [low/duplication/None/actionable] The visually-hidden utility is duplicated under two names and lives in two components -> frontend/src/App.vue
- AUDIT-096 [low/type_safety/None/actionable] Four explicit any types remain in view and component code -> frontend/src/views/Admin/AdminConfig.vue
- AUDIT-097 [low/correctness/None/actionable] Retrying a job execution toggles the panel twice to force a refresh -> frontend/src/views/Admin/AdminJobs.vue
- AUDIT-098 [low/correctness/None/actionable] Waitlist CSV export does not escape field content -> frontend/src/views/Admin/AdminWaitlist.vue
- AUDIT-099 [low/correctness/None/actionable] Saved-card add reports a hardcoded coming-soon message for both success and failure -> frontend/src/views/User/UserCards.vue
- AUDIT-100 [low/duplication/None/actionable] Landing page hardcodes the product roadmap and derives completion stats from it -> frontend/src/views/Landing.vue
- AUDIT-101 [low/contract_consistency/None/needs_investigation] Views defensively accept two response envelope shapes from the same endpoints -> frontend/src/views/Blog/BlogIndex.vue
- AUDIT-102 [low/dead_code/None/actionable] capture-level console_errors is built and discarded; the same data already travels in capture.gate.console_errors -> .ux-review/tools/run.mjs
- AUDIT-103 [low/dead_code/None/actionable] render() computes and returns { mounted } that no caller reads -> .ux-review/tools/render.mjs
- AUDIT-104 [low/dead_code/None/actionable] 16 of 54 fixture entries are never matched in a full run and no gate reports unused fixtures -> .ux-review/fixtures/auth.json
- AUDIT-105 [low/duplication/None/actionable] The 24px WCAG 2.5.8 target-size floor is declared in two harnesses with independent values -> e2e/coverage/support.ts
- AUDIT-106 [low/dead_code/None/actionable] dark-mode.spec.ts branches on the testid a11y-drawer-opener, which exists nowhere in the app -> e2e/coverage/dark-mode.spec.ts
- AUDIT-107 [low/testing/None/actionable] keyboard-aria.spec.ts keeps a tablist test that can never run because no tablist exists in the app -> e2e/coverage/keyboard-aria.spec.ts
- AUDIT-108 [low/duplication/None/actionable] smoke and auth specs assert the same cookie-transplant session behaviour -> e2e/smoke.spec.ts
- AUDIT-109 [low/configuration_hygiene/None/actionable] RECORDER_FALSE_POSITIVES and RECORDER_REPORT_DIR are read by the harness but documented nowhere and absent from the kit env contract -> e2e/recorder/journey.recorder.ts
- AUDIT-111 [low/duplication/None/actionable] The journey-recorder report schema exists twice — TypeScript interfaces and a JSON Schema — with no check linking them -> e2e/recorder/findings.ts
- AUDIT-114 [low/configuration_hygiene/None/actionable] TELEGRAM_API_URL is documented but never set, leaving telegram-emulator inert -> docker-compose.yml
- AUDIT-115 [low/reliability/None/actionable] Makefile pins two tools with a written reason and runs two others at @latest -> Makefile
- AUDIT-116 [low/configuration_hygiene/None/actionable] docker-compose configures storage only through the legacy aliases and repeats defaults -> docker-compose.yml
- AUDIT-117 [low/contract_consistency/None/actionable] Grafana admin credentials are stated three different ways -> Makefile
- AUDIT-121 [low/over_engineering/None/actionable] Recorder finding schema reserves an 'action' category and 'interaction-failed' kind that nothing produces -> e2e/recorder/findings.ts
- AUDIT-122 [informational/simplification/None/actionable] MemoryStore ships in the production pipeline package but is consumed only by its tests -> backend/internal/application/pipeline/pipeline_store.go
- AUDIT-123 [informational/configuration_hygiene/None/actionable] database.NewPool hardcodes pool sizing with no configuration surface -> backend/kit/database/db.go
- AUDIT-124 [informational/observability/None/needs_investigation] SSL probe only TCP-dials localhost:443 and never inspects TLS -> backend/cmd/health/main.go
- AUDIT-125 [informational/developer_experience/None/actionable] backend/test/e2e holds in-process harness tests and is not run by the e2e lane -> backend/test/e2e/http_flow_test.go
- AUDIT-126 [informational/dead_code/None/actionable] EntitlementGate has no consumer anywhere in the app, the showcase or e2e -> frontend/src/components/common/EntitlementGate.vue
- AUDIT-129 [informational/configuration_hygiene/None/actionable] .gitignore enumerates produced binaries per cmd dir but not for cmd/blueprint or machine-local .claude state -> .gitignore
- AUDIT-130 [informational/legacy/None/needs_investigation] Two storage abstractions remain live side by side: legacy single-shot and two-phase blob store -> backend/cmd/server/main.go
- AUDIT-134 [informational/dead_code/None/needs_investigation] Exported kit accessors with no consumer anywhere in the tree -> backend/kit/storage/s3.go
- AUDIT-137 [informational/architecture/None/actionable] Dependency-free SigV4 signer in the storage kit is a justified exception with a verification gap -> backend/kit/storage/sigv4.go
- AUDIT-139 [informational/simplification/None/actionable] normalizePath is a no-op with a misleading cardinality comment -> backend/pkg/middleware/prometheus.go
- AUDIT-141 [informational/dead_code/None/actionable] UsageAggregate.String has no caller -> backend/pkg/llm/cost.go
- AUDIT-142 [informational/simplification/None/actionable] Logger variadic metadata accepts a list but uses only the first element -> backend/pkg/logger/logger.go
- AUDIT-147 [informational/dead_code/None/actionable] healthProbes is a package-level variable used only inside main -> backend/cmd/health/main.go
- AUDIT-152 [informational/dead_code/None/actionable] api.download has no production caller (only api.test.ts) -> frontend/src/services/api.ts
- AUDIT-158 [informational/dead_code/None/actionable] Chart primitives have no production consumer; readChartPalette has no consumer at all -> frontend/src/components/charts/BarChart.vue
- AUDIT-159 [informational/testing/None/actionable] Several component specs assert internal BEM class names or incidental counts -> frontend/src/components/common/__tests__/StatusBadge.spec.ts

## Documentation findings (12)

Routed here by the filter's documentation rule. A `docs-audit` pass is the natural owner.

- AUDIT-041 [moderate/documentation/None/actionable] docs/DEFERRED.md DEF-001 and DEF-002 describe flows the code now implements -> docs/DEFERRED.md
- AUDIT-042 [moderate/documentation/None/actionable] README Quick Start publishes ports docker-compose never exposes -> README.md
- AUDIT-051 [low/documentation/None/actionable] kit/README current-state section describes an older tree and omits four existing modules -> backend/kit/README.md
- AUDIT-058 [low/documentation/None/actionable] DESIGN.md is stale against the code in two sections (brand-kit runtime claims and the migration-debt table) -> frontend/src/styles/DESIGN.md
- AUDIT-094 [low/documentation/None/actionable] Token-lint exemption comments explain a hit the lint cannot produce -> frontend/src/views/Admin/AdminLayout.vue
- AUDIT-110 [low/documentation/None/actionable] e2e/README.md omits the coverage and recorder lanes, and the visual README describes a wait the spec does not perform -> e2e/README.md
- AUDIT-112 [low/documentation/None/actionable] check-kit pins ADR-001 as the kit artefact but not ADR-002, the decision that versions the harnesses -> .ux-review/tools/check-kit.mjs
- AUDIT-113 [low/documentation/None/actionable] .claude/IMPROVEMENTS.md index is one entry behind docs/DEFERRED.md -> .claude/IMPROVEMENTS.md
- AUDIT-118 [low/documentation/None/actionable] frontend/README documents module toggles no code reads -> frontend/README.md
- AUDIT-119 [low/documentation/None/actionable] DEPLOY.md promises a proxy-config rollback no artifact can trigger -> DEPLOY.md
- AUDIT-120 [low/documentation/None/actionable] .claude/PLAN.md is the declared product plan but holds an unrelated scratch note -> .claude/PLAN.md
- AUDIT-128 [informational/documentation/None/actionable] Admin help text promises drag-to-reorder while the UI offers arrow buttons -> frontend/src/views/Admin/AdminLinktree.vue
