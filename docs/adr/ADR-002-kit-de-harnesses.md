# ADR-002 — Harnesses e specs como kit versionado (agnóstico de stack)

- **Status:** aceito
- **Data:** 2026-09-19
- **Substitui:** nenhum
- **Substituído por:** nenhum

## Contexto

Os forks do Blueprint reinventaram, cada um por conta própria, os mesmos
harnesses de qualidade (`.buildmap/feature-gaps.yaml`, `GAP-164`):

- catálogo de telas + captura determinística, escritos duas vezes (umcentavo
  `.ux-review/ui-catalog.yaml` + `.ux-review/harness/*`; astral
  `frontend/.ux-review/{ui-catalog.yaml,harness/*}` — cópia independente);
- contrato de helpers e2e + convenção de `data-testid` (eapbuild
  `e2e/helpers/{api.ts,seed.ts}` + `e2e/README.md` — contrato próprio);
- contrato de design system e processo de ADR, repetidos em todo fork.

O ADR-001 fixa a fronteira de kit para a **lógica** (módulos Go sob
`backend/kit/**`, pacote npm `@afa/bp-kit`) e mantém views/componentes no shell.
Ele não cobre os harnesses e specs: são artefatos Node/YAML que não são runtime
de produto e não cabem em `backend/kit/**`.

Premissas verificáveis:

1. O drift é real e a reinvenção é independente: os três exemplos acima
   existem em repositórios distintos, sem cópia byte-idêntica entre eles.
2. Os harnesses são agnósticos de stack por natureza: a pipeline fala HTTP,
   YAML e um browser; o consumidor é quem diz qual é a aplicação, o router e a
   árvore de fonte.
3. O único ponto que assume um stack concreto é o seed e2e, e assume apenas
   `docker compose`.
4. O Node é o único runtime comum aos forks; publicar o kit como pacote npm não
   adiciona runtime novo.

## Decisão

Os harnesses e specs passam a ser **um kit versionado**, não scripts locais:

1. **Coordenada única.** `@afa/bp-harness-kit`, versão em
   `.ux-review/package.json`, tag `bp-harness-kit/vX.Y.Z` (mesmo esquema
   `<nome>/vX.Y.Z` do ADR-001). A versão acompanha o trio
   catálogo/pipeline, harness e2e e contrato de design system.
2. **Configuração pelo consumidor, não pelo repositório.** Toda path que a
   pipeline lê é fornecida por variável de ambiente (`UX_*`) com default local;
   nenhum módulo deriva a raiz do projeto da própria localização de instalação.
   O mesmo vale para o harness e2e (`E2E_*`).
3. **Contrato explícito e verificado por comando.** `docs/HARNESS-KIT.md` é o
   documento que o consumidor lê — versão, tabela exata de env vars e entry
   points. `node .ux-review/tools/check-kit.mjs` falha quando um artefato do
   contrato sumiu, um export fixado dos helpers e2e mudou, um módulo importa
   pacote não declarado ou deriva o root da instalação.
4. **Fronteira.** O kit versiona o catálogo (formato v1), a pipeline, o
   contrato de helpers e2e, a convenção de `data-testid`, o contrato de design
   system e o processo de ADR. Views, componentes visuais, a instância de design
   system (`frontend/src/styles/**`), `cmd/`, `internal/`, `migrations/` e o
   `playwright.config.ts` permanecem no shell clonado.

Regras objetivas de evolução: mudança de **formato** (schema do catálogo,
superfície exportada dos helpers, schema do relatório, invariantes do design
system) sobe a versão do kit; mudança só de valores/instância não sobe.

## Consequências

- Um projeto novo instala o kit na versão escolhida e aponta variáveis para os
  seus artefatos; não copia `tools/`, nem os helpers e2e.
- O kit passa a ter um contrato que pode quebrar consumidores: renomear um
  export de `e2e/helpers`, mudar o formato do `screens.yaml` ou o schema do
  relatório passa a ser breaking change e exige bump de versão.
- Custo aceito: `check-kit.mjs` roda no shell de origem (o pacote publicado não
  inclui `e2e/**` nem `docs/**`), então a verificação é de repositório, não de
  tarball. Consumer que só instala o pacote não roda esse check — roda os entry
  points, que é o contrato observável.
- O seed e2e continua assumindo `docker compose`; a fronteira permite trocar o
  adapter, desde que a superfície de helpers seja mantida.

## Alternativas consideradas

- **Manter como scripts locais do shell** — descartada pela evidência de
  `GAP-164`: a reinvenção independente é o problema, e script local é
  exatamente o que foi reinventado.
- **Copiar os harnesses para cada projeto via scaffold** — descartada: cópia
  não carrega versão nem contrato; um bug corrigido no harness não chega ao
  consumidor. É o modo de falha que o ADR-001 já rejeita para lógica.
- **Extrair para `backend/kit/**`** — descartada: é artefato Node/YAML, não
  módulo Go; a fronteira do ADR-001 é de módulo importável, não de pacote npm.
- **Publicar cada harness como pacote separado** (catálogo, e2e, design) —
  descartada: os artefatos compartilham a mesma versão e o mesmo consumidor;
  N pacotes multiplicariam a matriz de compatibilidade sem ganho.

## Critérios de reabertura

- Um kit precisa derivar a raiz do projeto da própria localização para
  funcionar (a configuração por env não se sustenta na prática).
- O drift entre forks cai a zero para um dos artefatos já promovidos (o fork
  parou de divergir: versionar perde sentido).
- Um consumidor instala o pacote e um bug é atribuído ao contrato do kit
  (falha real atribuída à decisão).
- O Node deixa de ser o runtime comum aos forks, ou `docker compose` deixa de
  ser o único pressuposto de stack do seed e2e (a premissa 3 cai).

## Verificação

- `node .ux-review/tools/check-kit.mjs` → `OK: kit @afa/bp-harness-kit@0.1.0 …`.
- `node --test .ux-review/tools/__tests__/pipeline.test.mjs` → 10/10.
- `node .ux-review/tools/run.mjs --list` → lista o catálogo do projeto corrente.
- `npx playwright test --list` → exit 0; `e2e/visual` e `e2e/recorder` listam as
  próprias suítes com os respectivos configs.
- Nenhum módulo de `.ux-review/tools/**` importa pacote fora de
  `{node:*, relativos, js-yaml, playwright}` — verificado pelo check-kit.

## Referências

- `.buildmap/feature-gaps.yaml` → `GAP-164`
- `docs/HARNESS-KIT.md` — contrato do consumidor
- `docs/adr/ADR-001-fronteira-de-kit.md`
- `e2e/README.md`, `.ux-review/README.md`, `frontend/DESIGN.md`
