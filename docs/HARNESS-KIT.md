# Kit de harnesses e specs (FEAT-164)

Contrato canônico do kit que versiona os harnesses e specs reaproveitáveis do
Blueprint: o catálogo de telas e a pipeline de UX, o harness e2e e sua convenção
de `data-testid`, o contrato de design system e o processo de ADR. O kit existe
porque os três forks da base reescreveram cada um destes artefatos
independentemente — aqui eles são **consumíveis por versão**, não copiados.

**Coordenada:** `@afa/bp-harness-kit@0.1.0` (`.ux-review/package.json`).
**Tag:** `bp-harness-kit/v0.1.0` — mesmo esquema `<nome>/vX.Y.Z` dos kits Go
(`docs/adr/ADR-001-fronteira-de-kit.md`).

## 1. O que o consumidor fornece

Um projeto novo **não copia arquivos** do harness: ele instala o kit na versão
escolhida e aponta as variáveis abaixo para os seus próprios artefatos. O kit lê
o catálogo, valida contra o router do consumidor e captura a aplicação do
consumidor; nada aqui embute rotas, telas ou endpoints do Blueprint.

### Variáveis de ambiente — pipeline de UX

Lidas por `.ux-review/tools/config.mjs` (`resolveConfig`), com o default à
direita. `make ux-review` e `node .ux-review/tools/run.mjs` são os mesmos
caminhos.

| Variável | Default | O que o consumidor aponta |
| --- | --- | --- |
| `UX_PROJECT_ROOT` | `process.cwd()` | Raiz do projeto consumidor (base de todos os defaults) |
| `UX_FRONTEND_SRC` | `<root>/frontend/src` | Árvore de fonte onde o catálogo valida os componentes |
| `UX_ROUTER` | `<UX_FRONTEND_SRC>/router/index.ts` | Módulo que declara a tabela `const routes` |
| `UX_CATALOGUE` | `<root>/.ux-review/screens.yaml` | Catálogo de telas (formato versão 1) |
| `UX_BUDGET` | `<root>/.ux-review/budget.yaml` | Orçamento de qualidade (normas WCAG + tetos) |
| `UX_FIXTURES` | `<root>/.ux-review/fixtures` | Respostas determinísticas da API |
| `UX_OUT` | `<root>/.ux-review/out` | Relatório, inventário e capturas geradas |
| `UX_BASE_URL` | `http://localhost` | Aplicação sob revisão (`--base-url` tem precedência) |

### Variáveis de ambiente — harness e2e

Lidas por `playwright.config.ts`, `e2e/global-setup.ts` e `e2e/helpers/seed.ts`.

| Variável | Default | O que o consumidor aponta |
| --- | --- | --- |
| `E2E_BASE_URL` | `http://localhost` | Stack sob teste (base URL do Playwright) |
| `E2E_PROJECT_ROOT` | `process.cwd()` | Raiz onde o `docker compose` do seed é executado |
| `E2E_COMPOSE_FILE` | `docker-compose.yml` na raiz | Compose file usado pelo seed |
| `E2E_DB_SERVICE` | `postgres` | Serviço cujo `psql` o seed chama |
| `E2E_DB_USER` | `blueprint` | Usuário do banco do seed |
| `E2E_DB_NAME` | `blueprint` | Banco do seed |
| `E2E_REDIS_SERVICE` | `redis` | Serviço cujos contadores `rl:*` o seed reseta |

O kit não embute um runtime além do Node: a pipeline é Node puro (JS + YAML +
Chromium via `playwright`); o seed e2e é o único ponto que assume um stack
concreto, e assume **apenas** `docker compose` — trocar o adapter de seed é
permitido pela fronteira, desde que o contrato de helpers (§3) seja mantido.

## 2. Entry points (o que o consumidor chama)

| Entry point | Papel |
| --- | --- |
| `ux-review` (bin) = `.ux-review/tools/run.mjs` | Pipeline catálogo → captura → auditoria → relatório. Flags: `--list`, `--screen`, `--state`, `--viewport`, `--repeat`, `--out`, `--base-url` |
| `.ux-review/tools/catalogue.mjs` | Biblioteca: `loadProject()`, `validateCatalogue()`, `parseRouteTable()`, `routeMatches()` |
| `.ux-review/tools/config.mjs` | `resolveConfig(env)` — toda a tabela de `UX_*`, resolvível sem mexer em `process.env` |
| `.ux-review/tools/{mocks,render,audit,report}.mjs` | Camadas do pipeline, consumíveis isoladamente |
| `playwright.config.ts` + `e2e/helpers/{api,seed}.ts` | Harness e2e: `npx playwright test` na raiz |
| `frontend/DESIGN.md` | Contrato de design system (o consumidor instancia na §2) |
| `docs/adr/` | Processo de ADR (`README.md` define numeração, gatilhos e obrigatoriedade) |

Consumo por versão, sem cópia, é uma destas formas:

```bash
npm install @afa/bp-harness-kit@0.1.0          # registry
npm install github:<repo>#bp-harness-kit/v0.1.0 # por tag no git
```

O pacote publica `tools/**`; o consumidor importa pelos subpaths
(`@afa/bp-harness-kit/catalogue`, `/config`, `/report`, …) ou usa o bin.

## 3. Contrato do kit

O kit é a soma dos artefatos abaixo **na mesma versão**. Mudança de formato em
qualquer um sobe a versão do kit; mudança só de valores/instância não sobe.

| Artefato | Contrato |
| --- | --- |
| Catálogo de telas | `screens.yaml` versão 1: tela, rota, componente, papel, estados, endpoints. Editá-lo muda o que é capturado sem tocar código; catálogo inválido falha antes de abrir o browser |
| Relatório | Schema `blueprint.ux-review/1.0` (`report.mjs`): captura, auditoria, determinismo, mocks e orçamento num único JSON |
| Helpers e2e | Superfície exportada por `e2e/helpers/api.ts` e `e2e/helpers/seed.ts` (nomes fixados por `check-kit.mjs`); auth por transplant de cookie, e-mail único por execução e seed SQL idempotente |
| Convenção de testid | Atributo único `data-testid`, formato `<feature>-<elemento>[-qualificador]` kebab-case (detalhe em `e2e/README.md`) |
| Design system | `frontend/DESIGN.md`: camadas, invariantes e enforcement que toda instância cumpre |
| Processo de ADR | `docs/adr/README.md`: numeração imutável, gatilhos de reabertura, o que exige ADR |

## 4. Verificação por comando

```sh
node .ux-review/tools/check-kit.mjs                       # contrato do kit: version, artefatos, exports, env, runtime
node --test .ux-review/tools/__tests__/pipeline.test.mjs  # decisões da pipeline
npx playwright test --list                                # harness e2e raiz enxerga os specs
node .ux-review/tools/run.mjs --list                      # catálogo do consumidor
```

`check-kit.mjs` falha (exit 1) quando: a versão não é semver, um artefato do §3
sumiu, um export fixado dos helpers mudou, um módulo da pipeline importa pacote
não declarado (runtime além do Node) ou deriva o root da própria instalação.

## 5. Fronteira (o que continua no shell clonado)

Views, componentes visuais, `frontend/src/styles` (a instância do design system),
`cmd/`, `internal/`, `migrations/` e `playwright.config.ts` permanecem no shell
clonado — o kit versiona os **harnesses e specs**, não o produto. A decisão e o
gate de elegibilidade estão em `docs/adr/ADR-001-fronteira-de-kit.md`; a decisão
de versionar estes artefatos está em `docs/adr/ADR-002-kit-de-harnesses.md`.
