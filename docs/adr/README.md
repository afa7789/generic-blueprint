# Processo de ADR

Decisões arquiteturais do Blueprint são registradas como ADRs versionados neste
diretório. Uma decisão que vive só em conversa, issue ou comentário de PR não é
uma decisão: não tem critério de reabertura e não pode ser auditada.

## Numeração e nomes

- Formato: `docs/adr/ADR-NNN-<slug-curto>.md`, `NNN` com três dígitos e zero à
  esquerda (`ADR-001`, `ADR-002`, ...).
- O número é sequencial, atribuído no momento da criação e **nunca reutilizado**.
- Um ADR que perde validade **não é apagado nem renomeado**: muda de `Status` e
  aponta para o ADR que o substitui. O histórico é o produto.
- Rascunhos de decisão ainda não aceita usam `Status: proposto` e o mesmo
  esquema de numeração (o número é reservado).

## Quando um ADR é obrigatório

Um ADR novo é obrigatório quando a mudança toca qualquer um destes pontos:

- fronteira de módulo/pacote (o que pode ou não ser importado por outro módulo);
- contrato do pipeline assíncrono (ver `docs/PIPELINE.md`);
- modelo de dados com migração destrutiva ou irreversível;
- troca de provedor externo com contrato próprio (pagamento, e-mail, storage,
  observabilidade);
- autenticação, autorização ou isolamento entre tenants;
- qualquer decisão que outro repositório deverá repetir ou importar.

Mudança de implementação que não altera contrato não precisa de ADR. Na dúvida,
o critério é: "outro fork precisaria copiar esta decisão?". Se sim, é ADR.

## Ciclo de vida

`proposto` → `aceito` | `rejeitado`; `aceito` → `substituído por ADR-NNN` |
`obsoleto`.

Só existe uma decisão vigente por assunto. Dois ADRs aceitos que se contradizem
são um defeito de processo: reabra um deles no mesmo PR.

## Critérios de reabertura

Um ADR aceito **deve** ser reaberto quando qualquer um destes gatilhos ocorrer.
Reabrir não é editar o texto da decisão original: é criar um ADR novo (ou mudar
o `Status` do antigo) e linkar os dois.

1. **Premissa caiu** — uma premissa declarada em `Contexto` deixou de valer
   (versão de linguagem/runtime, limite de plataforma, provedor descontinuado).
2. **Contrato contradito** — uma mudança mergeada contradiz a decisão. Para o
   pipeline, o gatilho é a atualização correspondente em `docs/PIPELINE.md`.
3. **Drift entre receptores** — duas ou mais cópias/forkes divergiram da decisão
   (a decisão original não está sendo seguida na prática).
4. **Falha real atribuída à decisão** — um incidente ou bug em produção tem
   causa atribuída à decisão registrada.
5. **Critério de aceitação não cumprido** — o teste que defende a decisão falha,
   ou o comportamento aceito não é observável por comando.
6. **ADRs contraditórios** — um ADR novo contradiz este sem o substituir.

Reabertura sem gatilho explícito não é permitida: mudar uma decisão aceita por
preferência estética, sem que um dos itens acima ocorra, é ruído de processo.

## Artefatos de revisão versionados

O artefato de revisão precede a implementação: plano, revisão e checklist ficam
versionados no repositório **antes** do código da mudança.

- Decisão arquitetural: `docs/adr/ADR-NNN-*.md`.
- Inventário de itens adiados: `docs/DEFERRED.md`.
- Plano/roadmap de produto: `.claude/PLAN.md`.
- Contrato do pipeline: `docs/PIPELINE.md`.
- Contrato do kit de harnesses e specs: `docs/HARNESS-KIT.md`
  (`@afa/bp-harness-kit`, versão em `.ux-review/package.json`).

Revisão de pares rejeita PR que implemente uma decisão sem o ADR correspondente,
ou que mude o contrato do pipeline sem atualizar `docs/PIPELINE.md`.

## Verificação

- Todo ADR aceito tem a seção `Critérios de reabertura` preenchida com gatilhos
  verificáveis (não "se necessário").
- Nenhum par de ADRs aceitos se contradiz sem link de substituição.
- `docs/PIPELINE.md` referencia os ADRs que afetam o pipeline, e o ADR referencia
  o contrato que ele altera.

## Como criar um ADR

1. Copie `docs/adr/TEMPLATE.md` para `docs/adr/ADR-NNN-<slug>.md` com o próximo
   número livre.
2. Preencha `Contexto`, `Decisão`, `Consequências`, `Alternativas` e os
   `Critérios de reabertura`.
3. Abra o PR com o ADR. Se a decisão altera o contrato do pipeline, atualize
   `docs/PIPELINE.md` no mesmo commit.
