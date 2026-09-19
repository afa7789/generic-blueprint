# Contrato do kit de design system (stack-agnóstico)

Artefato versionado do kit de harnesses e specs (FEAT-164), consumido por
qualquer projeto novo que adote o Blueprint. Isto é **especificação**: o projeto
consumidor instancia o contrato no stack dele, e divergência entre o contrato e
a implementação é bug.

**Versão:** acompanha `@afa/bp-harness-kit` (ver `docs/HARNESS-KIT.md`).
**Instância no shell:** [`src/styles/DESIGN.md`](./src/styles/DESIGN.md) — o
contrato aplicado ao frontend Vue deste repositório, com valores, tabelas de
token e lint próprios. Este arquivo não repete aquelas tabelas; ele define o que
qualquer instância precisa cumprir e onde o consumidor conecta a sua.

## 1. O que o kit versiona

O contrato de design system tem quatro partes. Um projeto que consome o kit
fornece uma instância de cada uma; o kit fixa o formato e as invariantes.

| Parte | O que é | O consumidor fornece |
| --- | --- | --- |
| Camada de valores | Fonte única de valores bruto (brand-kit, tema do tenant) | O arquivo de valores e o runtime que os escreve |
| Camada semântica | Nomes que componente consome | O mapa nome-semântico → valor |
| Primitivas de estado | `loading`, `empty`, `error` e o estado normal de dados | Os componentes que as renderizam |
| Convenção de testid | Atributo `data-testid` estável entre camadas | Nenhuma: a convenção é do kit (ver `e2e/README.md`) |

## 2. Invariantes (não negociáveis)

1. **Camada de valores ≠ camada semântica.** Componente nunca lê o nome bruto do
   brand-kit: ele lê o nome semântico, que é um alias. Trocar o tema em runtime
   propaga sem reescrever componente.
2. **Sem literal de cor, raio, espaçamento ou tipografia em componente.** Valor
   que não está na escala é constante de layout e pode ser literal; cor, raio,
   espaçamento e tipografia não. O kit exige um lint que varra a fonte de
   componente e falhe em literal ou nome aposentado.
3. **Paridade claro/escuro.** Todo token obrigatório tem valor distinto nos dois
   temas. O kit exige um teste que falhe quando um faltar ou repetir o valor do
   outro tema.
4. **Piso WCAG.** Texto normal ≥ 4.5:1 e texto grande/ícone/borda de controle ≥
   3:1 nos dois temas; foco sempre visível por token de foco; estado nunca só
   por cor; alvo de toque ≥ 24×24 px; layout sobrevive a `zoom 200%` e a
   `prefers-reduced-motion`.
5. **Estado é primitiva, não texto solto.** Toda tela que busca dados
   implementa `loading`, `empty` e `error` (o catálogo de telas declara quais
   estados existem, ver `.ux-review/screens.yaml`), e a falha de carregamento
   renderiza o estado de erro da primitiva — nunca quebra a tela.

## 3. Enforcement (verificado por comando, não por revisão)

No shell, a instância é verificada por:

```sh
bash frontend/scripts/check-tokens.sh              # literais e tokens aposentados
cd frontend && npx vitest run src/styles            # paridade de temas e contraste
```

O consumidor deve ligar um lint equivalente ao CI dele. O kit não embute o lint
— ele embute a **exigência** de existir um, porque sem lint o contrato degrada
para descrição.

A trilha de acessibilidade (`contrast`, `target`, `overflow`) da pipeline de UX
mede o resultado renderizado contra este contrato; as normas vivem em
`.ux-review/budget.yaml` e as violações aparecem no relatório com norma WCAG,
seletor e valor medido.

## 4. Fronteiras explícitas

- **Não** é biblioteca de componentes publicada. Componentes visuais ficam no
  shell clonado (`docs/adr/ADR-001-fronteira-de-kit.md`).
- **Não** cobre movimento/animação, cor de terceiros, página/rota ou estado de
  dados como *valor* — apenas como forma (as primitivas de estado da §2.5).
- **Não** versiona tokens como pacote separado: o kit versiona o contrato de
  design system; os valores são do consumidor.

## 5. Como evoluir

Mudança que altera o formato (as invariantes da §2 ou as partes da §1) sobe a
versão do kit em `.ux-review/package.json` e é registrada em `docs/HARNESS-KIT.md`.
Mudança que só altera valores do shell não muda o kit: atualiza a instância
(`src/styles/DESIGN.md`) e `tokens.css` no mesmo commit.
