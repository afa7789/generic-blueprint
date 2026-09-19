# ADR-001 — Fronteira de kit: shell forkado, módulos importáveis

- **Status:** aceito
- **Data:** 2026-09-18
- **Substitui:** nenhum
- **Substituído por:** nenhum

## Contexto

O Blueprint é a base de outros projetos (derivados/forkes). A pergunta
registrada em `.buildmap/project-evidence.yaml:packaging_analysis` é se o
Blueprint deveria virar biblioteca/pacote importável em vez de ser forkado.

A evidência coletada responde "parcialmente":

- A lógica que se quer compartilhar vive em `backend/internal/` (44 arquivos),
  e o Go proíbe importar código de `internal/` de outro módulo. Sem extração
  para módulos próprios, a única superfície importável é `backend/pkg/`.
- Quatro repos derivados usam quatro module paths distintos e `go.work`
  decorativo (`use ./backend` em três de quatro). Nenhum arquivo de
  `backend/internal/` sobreviveu byte-idêntico entre eles (0 comuns), enquanto
  `backend/migrations/` é quase totalmente idêntico (22/22 e 21/22 nos dois
  derivados que mantêm o diretório, conforme a matriz de divergência).
- Reinvenção é o padrão observado: e-mail (3 forks, 3 contratos independentes),
  métricas (3 forks), middleware (reescrito em 3 de 3 forks, nenhum arquivo
  byte-idêntico). Nenhum fork extraiu; todos reescreveram.

Premissas verificáveis desta decisão:

1. `backend/internal/` é inimportável de outro módulo (regra da linguagem Go).
2. Os derivados continuam sendo forks do shell, não consumidores de um único
   pacote publicado (o módulo HTTP, as views e os componentes visuais não são
   agnósticos de domínio).
3. O drift medido em `project-evidence.yaml:packaging_analysis` é real: há
   preocupações reinterpretadas em dois ou mais forks.

## Decisão

Caminho híbrido: **fork do shell + import dos kits**.

- O shell permanece clonado: `cmd/`, `internal/{handlers,domain,infrastructure}`,
  `migrations/`, `frontend/views` e componentes visuais.
- A lógica compartilhável sai de `internal/` e passa a viver em módulos Go
  próprios sob `backend/kit/<name>/`, com module path
  `github.com/afa/blueprint/kit/<name>` e tag semântica `<name>/vX.Y.Z`.
- O frontend consome apenas lógica (services, composables, stores, utils) via
  `@afa/bp-kit`; componentes visuais ficam no shell.
- A promoção de um pacote a kit é gated pelas quatro regras objetivas
  registradas em `.buildmap/work-dag.yaml:contract.eligibility_gate`:
  1. reinterpretado/reinventado em dois ou mais forks;
  2. drift maior que zero (não sobreviveu byte-idêntico em nenhum fork);
  3. zero import de `backend/internal/**`;
  4. configuração por struct explícita, sem variável global de pacote.
- Regra imposta por comando, não por revisão: nenhum módulo em `backend/kit/**`
  pode importar `backend/internal/**`.

O `go.work` real lista `./backend` e `./kit/*`, tornando cada kit um módulo
versionável de forma independente.

## Consequências

- O que se compartilha ganha tag e versão; o consumidor escolhe a versão em vez
  de copiar bytes.
- O shell continua sendo copiado inteiro, o que preserva a velocidade de criação
  de um projeto novo.
- A regra de gate evita a promoção prematura: pacote idêntico em todos os forks
  (drift zero) não é extraído — cópia é mais barata que versionamento nesse
  caso. A exceção é o piloto T-52.
- Custo aceito: a trilha de kit precede T-01, T-12, T-18 e T-28, porque essas
  tarefas produzem exatamente as primitivas que os três forks reinventaram. Isso
  adiciona um nível de profundidade ao grafo (registrado em
  `.buildmap/work-dag.yaml:critical_path_note`).

## Alternativas consideradas

- **Biblioteca única importável por todos** — descartada: o shell contém
  domínio e UI que não são agnósticos; forçar tudo a virar pacote publicado
  inviabiliza o fork, que continua sendo o modo de criação de projeto novo.
- **Manter só o fork, sem kits** — descartada pela evidência: nenhum fork
  extraiu, todos reescreveram; o conhecimento compartilhado não fica alcançável.
- **Extrair tudo que é idêntico (drift zero)** — descartada: pacote byte-idêntico
  em todos os forks tem cópia mais barata que versionamento, e a semelhança
  tende a ser coincidência de bootstrap, não contrato.

## Critérios de reabertura

- Um kit precisa importar `backend/internal/**` para funcionar (o gate de
  fronteira não se sustenta na prática).
- Um pacote de `internal/` reinterpretado em dois ou mais forks permanece sem
  rota de promoção porque o gate o bloqueia indevidamente.
- O drift entre forks cai a zero para uma preocupação já promovida (o fork
  parou de divergir: versionar perde sentido).
- A plataforma Go passa a permitir importar `internal/` entre módulos, ou
  muda o modelo de módulos/workspace de forma que a premissa 1 caia.
- Um derivado consome `backend/kit/**` publicado e um bug é atribuído ao
  contrato do kit (falha real atribuída à decisão).

## Verificação

- `go.work` lista `./backend` e os módulos de `./kit/*`.
- Nenhum arquivo em `backend/kit/**` importa `backend/internal/**` — verificado
  por comando de busca sobre os imports, não por revisão.
- Cada kit tem module path `github.com/afa/blueprint/kit/<name>` e tag
  `<name>/vX.Y.Z`.

## Referências

- `.buildmap/project-evidence.yaml` → `packaging_analysis`
- `.buildmap/work-dag.yaml` → `contract`, `rules`, `proposed_spec_changes`
  (PSC-01: FEAT-160..FEAT-165 adicionadas por decisão do usuário)
- `docs/adr/README.md`
