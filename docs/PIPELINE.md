# Pipeline assíncrono — documento vivo

Este arquivo é o contrato canônico do fluxo assíncrono do Blueprint: o que
executa fora da requisição HTTP, como o trabalho é enfileirado, retentado e
observado, e quais partes do contrato ainda não estão implementadas.

## Contrato de atualização (obrigatório)

Qualquer mudança que toque uma **superfície de contrato** abaixo altera este
documento **no mesmo commit** que o código. PR que mude o contrato sem
atualizar este arquivo é rejeitado na revisão — a verificação é o diff, não a
intenção.

Uma superfície de contrato é:

- nome/estrutura de filas, streams e consumer groups;
- envelope da mensagem (campos, versionamento, chave de idempotência);
- política de retry, backoff e dead-letter;
- nomes de variáveis de ambiente e limites de concorrência de worker;
- estágios do pipeline e a ordem entre eles;
- garantia de entrega (at-most-once/at-least-once) de cada efeito;
- quem executa o trabalho (processo HTTP vs. processo worker).

Mudança que não toca nenhuma dessas superfícies (refatoração interna de um
handler, por exemplo) não precisa atualizar este documento.

Este documento não substitui o ADR: uma decisão arquitetural do pipeline é
registrada em `docs/adr/ADR-NNN-*.md` (ver `docs/adr/README.md`) e este arquivo
linka o ADR.

## Estado atual (as-is)

O que existe hoje no repositório, verificável por leitura:

- **Agendador in-process.** O processo HTTP cria o agendador no boot
  (`handlers.NewJobsHandler(...).StartScheduler(...)` em
  `backend/cmd/server/main.go`) usando `robfig/cron`, com todos os handlers
  registrados no mesmo processo que serve as rotas. Trabalho pesado roda inline
  na API.
- **Persistência de jobs.** `cron_jobs` e `job_executions`
  (`backend/migrations/010_create_jobs.up.sql`) guardam definição e histórico de
  execução; a execução em si é do agendador in-process.
- **Worker separado.** `backend/cmd/worker` roda como processo próprio e
  consome `blueprint:jobs`; o processo HTTP só publica (`queue.Enqueue` = um
  XADD). Streams, consumer groups e dead-letter são criados no boot de forma
  idempotente e mensagens órfãs de worker morto são reivindicadas (XPending +
  XClaim) antes do loop de leitura — `backend/kit/queue`, testado com miniredis
  e com Redis real (17 testes).
- **Handlers registrados.** `system.noop`, `logs.cleanup`, `views.refresh`,
  `metrics.collect`, `storage.gc`, `notify.recovery` (`backend/cmd/server/main.go`)
  e, no worker, `mail.send` e `notify.send`.
- **Redis** é usado para cache, rate limit, tokens e para a fila. Os streams e
  consumer groups existem (`kit/queue`).
- **E-mail transacional existe.** `backend/kit/email` (SMTP/Resend/NoOp) e o
  envio sai do processo HTTP: a API enfileira e o worker entrega, com retry e
  dead-letter. Registro e recuperação de senha usam esse caminho.
- **Pipeline multi-estágio (motor, sem consumidor).**
  `backend/internal/application/pipeline` executa estágios declarados em ordem com
  estado por estágio endereçado por fingerprint versionado
  (`backend/internal/application/cache`); a persistência durável é a tabela
  `pipeline_stage_states` (migration 033). Nenhum job ou rota monta um pipeline
  ainda, então nada executa estágios em produção — ver `docs/DEFERRED.md`.

Consequência do estado atual: o contrato alvo da fila está implementado e
observável (worker separado, DLQ, clamp de concorrência, at-most-once). O que
falta é o consumidor do motor de pipeline, declarado abaixo.

## Contrato alvo

Direção declarada pelas features `FEAT-020` e dependentes (ainda **não
implementada**, ver inventário de lacunas):

- O processo HTTP **nunca** executa trabalho pesado inline; trabalho é
  consumido por processo worker separado.
- Fila única sobre Redis Streams com consumer groups criados no boot de forma
  **idempotente** (reexecutar o boot não falha).
- ACK independente do resultado: mensagem que falha sempre vai para dead-letter
  e não trafega em loop.
- Semeáforo de vagas por worker, configurável por env com clamp.
- Garantia **at-most-once** para efeitos de notificação.
- Pipeline multi-estágio, com estado de job persistido entre estágios — motor e
  persistência prontos (`internal/application/pipeline`, migration 033); falta o
  job que o executa, que é o que mantém `GAP-020` aberto.

O contrato só é considerado implementado quando os critérios de aceitação de
`FEAT-020` forem observáveis por comando; até lá, este documento descreve o
alvo e aponta a lacuna.

## Inventário de lacunas declaradas

Lacunas declaradas são partes do contrato alvo ausentes hoje. Ficam aqui, e não
em backlog informal, para que nenhum leitor presuma comportamento que não existe.

| Lacuna | Descrição | Estado | Rastreio |
| --- | --- | --- | --- |
| `GAP-021` | Consumidor do motor de pipeline: nenhum job ou rota executa estágios hoje | INCOMPLETE | `docs/DEFERRED.md` |

Fechadas nesta trilha (saíram da tabela na mesma mudança que as implementou, como
esta seção exige): `GAP-020` (worker separado + streams/consumer groups
idempotentes: `cmd/worker` + `kit/queue`), `GAP-004` (e-mail enfileirado no
worker com retry, dead-letter e histórico: `pkg/email` + `mail.send`),
`GAP-022` (ACK independente do resultado, dead-letter e clamp 1..16 por env:
`kit/queue`) e `GAP-016` (limite de corpo por rota no `HeaderReceived` do
fasthttp: `pkg/middleware/bodylimit.go`). Cada uma tem prova por comando no
relatório da tarefa que a fechou.

Uma lacuna declarada que passa a ter implementação sai desta tabela na mesma
mudança; uma lacuna que deixa de ser prioridade vai para `docs/DEFERRED.md`
com motivo, repro e gatilho de reabertura — não fica suspensa aqui.

## Disciplina de deferimento

Todo item adiado tem motivo, repro e gatilho de reabertura registrados em
`docs/DEFERRED.md`. Um item sem os três campos não é um item adiado; é um
esquecimento. Este documento não duplica o registro: aponta para ele.

## Subsistema pronto mas dormente

Um subsistema pode ser mergeado pronto e desligado, desde que gated por uma
feature flag da tabela `feature_flags` (`RequireFeature` em
`backend/pkg/middleware/feature_flags.go`) e que exista **plano de ativação
versionado**. Regras:

- Desligado por flag, o subsistema **não aparece para o usuário**: rota gated,
  sem link em nav, sem CTA, sem item de menu.
- O plano de ativação e limpeza fica versionado (`docs/DEFERRED.md` ou
  `.claude/PLAN.md`) e diz o que liga a flag, o que prova que funciona e quando
  o código condicional é removido.
- Sem plano escrito, o dormente é proibido: vira meio-caminho indetectável.

## Verificação

- Nenhum import de `backend/internal/**` por módulos de `backend/kit/**`
  (fronteira definida em `docs/adr/ADR-001-fronteira-de-kit.md`).
- `cron_jobs`/`job_executions` continuam sendo a persistência até o contrato
  alvo; qualquer mudança nelas passa por este documento.
- Efeitos de notificação devem poder ser provados at-most-once quando a lacuna
  `GAP-022` for fechada.
