# Registro de deferimentos

Itens deliberadamente adiados, com motivo, repro e gatilho de reabertura. Este
é o registro curado — não um backlog informal. Um item só entra aqui se tiver os
três campos preenchidos; item sem repro ou sem gatilho é um esquecimento, não um
deferimento.

Formato de cada entrada:

- **Estado:** deferido | resolvido | ativado
- **Motivo:** por que não foi feito agora
- **Repro:** comando ou passo que observa o estado atual
- **Gatilho de reabertura:** evento verificável que obriga a retomar o item
- **Origem:** spec/tarefa/ADR que rege o item

Quando um gatilho dispara, o item sai daqui, vira tarefa rastreável e, se
alterar contrato, atualiza o documento correspondente no mesmo commit
(`docs/PIPELINE.md` para pipeline, `docs/adr/` para decisão arquitetural).

## DEF-001 — Fluxo de verificação de e-mail pela metade

- **Estado:** deferido
- **Motivo:** o fluxo está pela metade. Com a flag
  `email_verification_required` ligada, `AuthHandler.Register`
  (`backend/internal/handlers/auth.go`) grava a chave Redis `verify:<token>`,
  mas não há envio de e-mail (placeholder marcado no próprio arquivo) e não
  existe rota que consuma o token. Com a flag desligada (default), o registro
  auto-verifica via `users.VerifyEmail`. Logo, o token nunca é consumível em
  nenhum dos dois caminhos.
- **Repro:** `grep -rn "verify-email" backend --include=*.go` não retorna nada
  (nenhuma rota de consumo); `grep -rn "verify:" backend/internal` acha só a
  escrita em `auth.go`.
- **Gatilho de reabertura:** existir mailer transacional (FEAT-001) e runtime
  assíncrono (FEAT-020) implementados, ou regressão que exija gate de
  `email_verified` no login.
- **Origem:** FEAT-003, FEAT-001, FEAT-020; tarefa T-02.

## DEF-002 — Reset de senha é placeholder (não troca a senha)

- **Estado:** deferido
- **Motivo:** `AuthHandler.ResetPassword` retorna sucesso sem trocar o hash;
  `ForgotPassword` é no-op. Remover as rotas quebraria o link "esqueci a senha"
  da UI. Depende do mesmo pré-requisito de envio de e-mail do DEF-001.
- **Repro:** `POST /api/v1/auth/forgot-password` retorna sucesso sem enviar
  e-mail; `POST /api/v1/auth/reset-password` com token não altera o hash da
  senha.
- **Gatilho de reabertura:** mailer transacional implementado (FEAT-001) mais
  armazenamento de token com TTL; ou incidente de segurança atribuído ao
  placeholder.
- **Origem:** FEAT-002; tarefa T-02.

## DEF-003 — Prefixo de upload controlado pelo cliente

- **Estado:** deferido
- **Motivo:** `POST /api/v1/admin/upload` aceita o campo `prefix` (allowlist:
  `uploads`, `covers`, `banners`, `linktree`, `brand-kit`, `products`) e devolve
  `{url}`. Foi a correção para alinhar o backend ao padrão upload-before-create
  que o frontend já usava. O prefixo ser controlado pelo cliente é aceitável com
  allowlist, mas não é o desenho final.
- **Repro:** `POST /api/v1/admin/upload` com `prefix` fora da allowlist é
  rejeitado; dentro dela, define o diretório de destino.
- **Gatilho de reabertura:** migração para S3/CDN — presigned URLs devem ser
  emitidas nesta superfície, tirando a decisão de caminho do cliente.
- **Origem:** `.claude/IMPROVEMENTS.md` (histórico); superfície citada em
  `docs/PIPELINE.md`.

## DEF-004 — Tabela `health_checks` órfã

- **Estado:** deferido
- **Motivo:** a migration `008_create_health.up.sql` cria `health_checks`, mas
  nenhum código lê ou escreve nela (`cmd/health` é sonda síncrona que devolve
  JSON). Dropar a migration in-place quebra produção.
- **Repro:** `grep -rn "health_checks" backend/internal backend/cmd` não
  retorna leitura nem escrita.
- **Gatilho de reabertura:** decidir entre gravar histórico em `cmd/health`
  (útil) ou criar migration de `DROP TABLE` com `.down.sql` correspondente.
- **Origem:** migration 008; `.claude/IMPROVEMENTS.md` (histórico).

## DEF-005 — Handlers sem cobertura de teste

- **Estado:** deferido
- **Motivo:** métodos de handler em `internal/handlers/admin.go`, `blog.go` e
  `auth.go` têm 0% de cobertura. São rotas vivas com chamadas do frontend; não é
  código morto, é dívida de regressão. Cobertura só entra se uma falha plausível
  fizer o teste falhar (regra do harness).
- **Repro:** relatório de cobertura dos handlers listados em 0%.
- **Gatilho de reabertura:** um bug plausível escapar sem teste que o pegue, ou
  tarefa que altere o comportamento desses handlers (então o teste entra junto).
- **Origem:** `.claude/IMPROVEMENTS.md` (histórico).

## DEF-006 — Runtime assíncrono com workers separados

- **Estado:** deferido
- **Motivo:** hoje o agendador de cron roda in-process no processo HTTP
  (`robfig/cron` em `backend/cmd/server/main.go`) e não há stream/consumer group
  nem worker separado. A trilha de kit precede esta tarefa de propósito
  (`critical_path_note`).
- **Repro:** `grep -rn "XReadGroup\|XGroupCreate" backend` não retorna nada; o
  agendador é criado no boot do servidor HTTP.
- **Gatilho de reabertura:** qualquer endpoint que passe a executar trabalho
  pesado inline, ou o início da tarefa T-12.
- **Origem:** FEAT-020; `GAP-020`; `docs/PIPELINE.md`.

## DEF-007 — Envio de e-mail desacoplado da resposta HTTP

- **Estado:** deferido
- **Motivo:** depende do mailer (FEAT-001) e do runtime assíncrono (FEAT-020);
  nenhum dos dois existe. Sem fila, a resposta HTTP ficaria presa na latência do
  provedor.
- **Repro:** não há pacote de envio de e-mail em `backend/` (`grep -rn
  "net/smtp\|resend" backend` vazio).
- **Gatilho de reabertura:** FEAT-001 implementada; então enfileirar em worker
  com retry e histórico.
- **Origem:** FEAT-004; `GAP-004`; tarefa T-03.

## DEF-008 — Ativação dos subsistemas desligados por flag

- **Estado:** ativado sob demanda
- **Motivo:** a migration `018_disable_all_feature_flags.up.sql` desliga todas
  as flags e muda o default para `false`; o admin liga o que precisa. Subsistema
  mergeado desligado sem plano de ativação é proibido.
- **Repro:** `SELECT key, enabled FROM feature_flags` retorna todas `false` em
  banco recém-migrado.
- **Gatilho de reabertura:** ao mergear subsistema pronto atrás de flag, é
  obrigatório registrar aqui o plano de ativação e limpeza (o que liga a flag, o
  que prova que funciona, quando o código condicional sai).
- **Origem:** FEAT-149; migration 018; `docs/PIPELINE.md` §Subsistema pronto mas
  dormente.

## DEF-009 — Consumidor do motor de pipeline multi-estágio

- **Estado:** deferido com motivo
- **Motivo:** o motor está pronto e provado (estágios em ordem, estado por estágio
  endereçado por fingerprint, retomada após interrupção, atribuição de falha por
  estágio) e a persistência durável existe (migration 033), mas nenhum job ou
  rota monta um pipeline: nada executa estágios em produção. Não é meio-caminho
  indetectável porque o motor não tem superfície de usuário — não há rota, link,
  CTA nem item de menu a esconder, então não há flag a criar. O que existe é
  código pronto e ocioso, declarado aqui.

  A regra de `docs/PIPELINE.md` §Subsistema pronto mas dormente pede plano de
  ativação versionado: o plano é o job abaixo.
- **Repro:** `grep -rn "pipeline.New(" backend --include=*.go` fora dos testes
  retorna vazio; `SELECT count(*) FROM pipeline_stage_states` em banco migrado
  retorna 0 para sempre, porque nada escreve nela fora dos testes.
- **Gatilho de reabertura:** a primeira feature que precise de trabalho
  multi-estágio (importação em estágios, geração com revisão). A ativação é uma
  linha no registro de jobs: `pipeline.New(infrastructure.NewPipelineStageRepo(pool), ...)`
  com o catálogo de estágios, mais a linha em `cron_jobs` que o agenda — mesmo
  padrão de `views.refresh` e `storage.gc`.
- **Origem:** FEAT-128; `GAP-021`; tarefa T-14; migration 033.

## DEF-010 — Isolamento por tenant inerte em produção

- **Estado:** deferido com motivo
- **Motivo:** o mecanismo existe e é provado, mas está inerte. A migration 023
  habilita RLS na tabela `users` apenas com `ENABLE ROW LEVEL SECURITY`, sem
  `FORCE ROW LEVEL SECURITY`, e a aplicação conecta como `blueprint`, o DONO da
  tabela — o Postgres deixa o dono ignorar as próprias policies, então a policy
  é no-op para o dono. Independentemente disso, o middleware `RequireTenant` só
  é montado no próprio teste, `RunInTenantTx` não tem chamador em produção
  (`backend/internal`, `backend/cmd`) e nenhum arquivo de `internal/` ou `cmd/`
  lê `tenant_id`. O único consumidor é o teste de migração, que provisiona um
  papel `blueprint_tenant_app` que produção nunca usa.

  A consequência é a pior das duas: o repo aparenta ter isolamento ativo quando
  não tem. Qualquer leitura escopada por tenant adicionada pelo caminho normal
  roda como dono e devolve linhas de TODOS os tenants. Ativar exige decisão de
  produto (papel de banco não-dono, mudança de DSN, `FORCE` e mount do
  middleware), que este registro adia; o campo `tenant_id` é transportado pelo
  contexto e pela policy, mas não há caminho de produção que o leia.
- **Repro:** `docker compose exec -T postgres psql -U blueprint -d blueprint -c
  "select relname, relrowsecurity, relforcerowsecurity from pg_class where
  relname='users'"` retorna `t` / `f`; `grep -rn "RunInTenantTx" backend/internal
  backend/cmd --include=*.go` retorna vazio; `grep -rn
  "tenant_id" backend/internal backend/cmd --include=*.go | grep -v _test`
  retorna vazio.
- **Gatilho de reabertura:** decisão de produto de operar multi-tenant de fato —
  um segundo tenant real, ou resolução de tenant por subdomínio em produção.
  Então a ativação é: DSN da aplicação como papel não-dono (com `GRANT` nas
  tabelas), `ALTER TABLE users FORCE ROW LEVEL SECURITY`, `RequireTenant` no
  grupo escopado do roteador e as leituras escopadas via `RunInTenantTx`.
- **Origem:** FEAT-014; `GAP-014`; tarefa T-09; migration 023; achado F1 do
  review de arquitetura.
