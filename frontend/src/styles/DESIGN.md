# Contrato de design system (frontend)

Documento canônico do sistema de design do frontend de `blueprint`.

**Estatuto:** isto é especificação, não descrição. Divergência entre este documento
e o código é **bug** — tratada na revisão com a mesma severidade de um teste que
quebra. Quem muda um token, um nome ou uma fronteira muda este arquivo no mesmo
commit.

Fonte única de valores: [`tokens.css`](./tokens.css). Camada de componentes
compartilhados: [`components.css`](./components.css) (§5). Lint:
[`../../scripts/check-tokens.sh`](../../scripts/check-tokens.sh).

## 1. Camadas

```
┌──────────────────────────────────────────────────────────────────────┐
│ 1. brand-kit runtime (useTheme.ts)                                   │
│    escreve variables inline em <html>: --bg --text --text-h          │
│    --border --code-bg --accent --accent-bg --accent-border           │
│    --social-bg --shadow --sans --heading --mono --filter-icon        │
└───────────────────────────────┬──────────────────────────────────────┘
                                │ alias (var())
                                ▼
┌──────────────────────────────────────────────────────────────────────┐
│ 2. tokens semânticos — o que componente consome                      │
│    --color-surface* --color-text* --color-border* --color-accent*    │
│    --color-{success,warning,danger,info}[-bg]                        │
│    --font-* --space-* --radius-* --shadow-* --focus-*                │
└───────────────────────────────┬──────────────────────────────────────┘
                                │
                                ▼
┌──────────────────────────────────────────────────────────────────────┐
│ 3. componentes compartilhados (styles/components.css),               │
│ 4. utilitários (.u-focus-ring)                                       │
└──────────────────────────────────────────────────────────────────────┘
```

Regras da camada 1 (não negociáveis, porque `useTheme.ts` está fora deste contrato):

- A camada 1 existe **apenas** para o brand-kit. Nenhum componente lê esses nomes;
  eles são "aposentados" para código de componente (§10).
- Os tokens semânticos de cor são **aliases** da camada 1, nunca valores literais.
  É isso que faz uma troca de tema do brand-kit em runtime propagar para todo o app
  sem reescrever componente nenhum.
- O brand-kit só pode escrever nomes da camada 1. Ao ganhar um campo novo, ele
  mapeia para um nome da camada 1 (ou cria um), jamais para um `--color-*`.

## 2. Mapa token → runtime

| Token semântico | Alias de (camada 1) | Sobrescrito pelo brand-kit |
| --- | --- | --- |
| `--color-surface` | `--bg` | sim |
| `--color-surface-subtle` | `--social-bg` | sim |
| `--color-surface-sunken` | `--code-bg` | sim |
| `--color-text` | `--text` | sim |
| `--color-text-heading` | `--text-h` | sim |
| `--color-border` | `--border` | sim |
| `--color-accent` | `--accent` | sim |
| `--color-accent-bg` | `--accent-bg` | sim |
| `--color-accent-border` | `--accent-border` | sim |
| `--shadow-md` | `--shadow` | não |
| `--font-sans` / `--font-heading` / `--font-mono` | `--sans` / `--heading` / `--mono` | sim (via `font_family`, `heading_font`, `mono_font`) |
| `--color-surface-raised`, `--color-text-muted`, `--color-text-on-accent`, `--color-border-strong`, `--color-scrim`, `--color-{success,warning,danger,info}[-bg]`, `--shadow-sm`, `--shadow-lg` | valor próprio por tema | não |

Esse mapa é verificado por `src/styles/__tests__/tokens.smoke.test.ts` (teste
"keeps the semantic layer bound to the brand-kit runtime inputs").

## 3. Tokens obrigatórios

Todos os tokens abaixo são obrigatórios e precisam ter valor **distinto** em tema
claro e escuro. O smoke test falha se algum faltar ou repetir o valor do outro tema.

| Família | Tokens |
| --- | --- |
| superfície | `--color-surface`, `--color-surface-raised`, `--color-surface-subtle`, `--color-surface-sunken` |
| texto | `--color-text`, `--color-text-heading`, `--color-text-muted`, `--color-text-on-accent` |
| borda | `--color-border`, `--color-border-strong` |
| acento | `--color-accent`, `--color-accent-bg`, `--color-accent-border` |
| status | `--color-success`, `--color-success-bg`, `--color-warning`, `--color-warning-bg`, `--color-danger`, `--color-danger-bg`, `--color-info`, `--color-info-bg` |

Os pares vivem em três blocos de `tokens.css`: `:root` (claro),
`@media (prefers-color-scheme: dark) { :root:not([data-theme='light']) }` (escuro
automático) e `[data-theme='dark']` (escuro explícito). O tema claro explícito é o
próprio `:root`, porque o bloco escuro automático é excluído quando
`data-theme="light"` está presente. Os dois blocos escuros são idênticos e o smoke
test falha se divergirem.

Alto contraste: `.high-contrast` (e `.high-contrast[data-theme='dark']`) sobrescrevem
a camada 1 com `!important`; os tokens semânticos acompanham por serem aliases.

Contraste do texto secundário: `--color-text-muted` é calibrado para passar AA
(≥ 4.5:1, texto normal) sobre as superfícies de texto, nos dois temas. Razões medidas
(WCAG 2.x, luminância sRGB): claro `#726d7a` = 5.02:1 sobre `--color-surface` e
`--color-surface-raised`, 4.51:1 sobre `--color-surface-sunken`; escuro `#8b93a1` =
5.78:1 sobre `--color-surface`, 5.24:1 sobre `--color-surface-raised` e
`--color-surface-sunken`. `--color-surface-subtle` fica fora da medição automática por
ser composta em runtime (alpha sobre o que estiver atrás). O smoke test
(`src/styles/__tests__/tokens.smoke.test.ts`, teste "keeps `--color-text-muted` at WCAG
AA…") mede cada par e falha se algum cair abaixo de 4.5:1.

## 4. Escalas

| Escala | Tokens |
| --- | --- |
| tipografia | `--font-sans`, `--font-heading`, `--font-mono`, `--font-size-xs…4xl`, `--font-weight-regular/medium/semibold/bold`, `--line-height-tight/snug/normal/relaxed`, `--letter-spacing-tight/snug/normal/wide` |
| espaçamento | `--space-0…12` (base 4px, linear) |
| raio | `--radius-xs/sm/lg/xl/full` + `--radius-md` |
| elevação | `--shadow-sm`, `--shadow-md`, `--shadow-lg` (dependem do tema) |
| foco | `--focus-ring-width`, `--focus-ring-offset`, `--focus-ring-color`, `--focus-ring` |

Valor de layout que não está na escala (altura de um spacer, largura de um
container, ângulo de transform) é constante de layout e pode ficar literal. Cor,
raio, espaçamento e tipografia não: esses vêm da escala.

## 5. Utilitários e camada de componentes

| Classe | Efeito |
| --- | --- |
| `.u-focus-ring` | `outline` + `outline-offset` via tokens de foco, em `:focus-visible` |

Utilitário novo só entra quando tem pelo menos um consumidor real na mesma
mudança. Classes utilitárias não substituem componente: são o piso de
comportamento (foco, densidade) para as primitivas.

### 5.1 Classes de componente compartilhadas (`styles/components.css`)

Camada 3 do §1. Vivem num único arquivo global — `src/views/**` as consome e
**não** redefine nenhuma delas. Exceção de layout da página (`align-self`,
`flex`, `width`, `display: flex` do diálogo) continua no bloco scoped da view,
com **apenas** a propriedade excepcional.

| Classe | Papel |
| --- | --- |
| `.btn`, `.btn-primary`, `.btn-secondary`, `.btn-danger`, `.btn-ghost`, `.btn-sm` | botão. As variantes são autossuficientes: `class="btn btn-primary"` e `class="btn-primary"` renderizam o mesmo botão |
| `.modal-overlay`, `.modal`, `.modal-actions` | diálogo: overlay rolável (sobrevive a zoom 200%), painel fluido até `max-width`, rodapé de ações |
| `.modal h2` / `.modal h3`, `.modal label:not(.checkbox-label)`, `.modal input`/`select`/`textarea` | cromo de formulário dentro do modal |
| `.form-group` | grupo de campo (rótulo + controle) |
| `.checkbox-label` | rótulo de checkbox em linha, imune ao rótulo em coluna do modal |
| `.error` | bloco de erro (alerta com `--color-danger*`) |

Nenhuma delas exige `!important`: a ordem de origem (base → variante → estado)
resolve a cascata, e `:not()` isola os casos que antes precisavam de override.
Componente que quer um estilo *inline* (não o bloco) declara a exceção no próprio
componente, como `WaitlistForm.vue` faz para `.message.error`.

## 6. Registro de componentes compartilhados

Componentes em `src/components/**` são compartilhados: qualquer mudança visual
precisa passar por tokens, e componente novo precisa entrar nesta tabela.

| Componente | Camada | Responsabilidade |
| --- | --- | --- |
| `common/AccessibilityBar.vue` | shell | barra de acessibilidade (contraste, fonte) |
| `common/ComboBox.vue` | primitiva | combobox acessível: navegação por teclado, `role=combobox`, anúncio ARIA |
| `common/ConfirmDialog.vue` | primitiva | diálogo por promise: foco preso, ESC, retorno de foco |
| `common/DataCard.vue` | primitiva | cartão de dado/KPI com contrato de hover |
| `common/DataTable.vue` | primitiva | tabela genérica (ordenação, paginação, skeleton, vazio, erro, colunas persistidas por usuário) |
| `common/DrawerPanel.vue` | primitiva | drawer inerte: foco preso, scroll do body bloqueado, foco devolvido ao fechar |
| `common/DropdownMenu.vue` | primitiva | menu suspenso acessível com navegação por setas |
| `common/DynamicFooter.vue` | shell | rodapé dirigido por feature flags |
| `common/EmptyState.vue` | primitiva | estado vazio com título, descrição e CTA opcional |
| `common/EntitlementGate.vue` | gate | bloqueio de conteúdo por entitlement |
| `common/PwaInstallPrompt.vue` | shell | convite de instalação da PWA |
| `common/StatusBadge.vue` | primitiva | badge de estado: tom semântico + ícone + rótulo |
| `common/UpdateToast.vue` | shell | aviso de atualização disponível |
| `charts/BarChart.vue` | primitiva | barras SVG da paleta dos tokens |
| `charts/DonutChart.vue` | primitiva | donut SVG da paleta dos tokens, legenda em texto |
| `charts/SeriesChart.vue` | primitiva | série/linha SVG da paleta dos tokens |
| `admin/HelperBox.vue` | admin | caixa de ajuda contextual |
| `landing/WaitlistForm.vue` | landing | captura de e-mail da waitlist |

A paleta de gráficos é parte do contrato: `components/charts/chart.ts` exporta
`CHART_SERIES_TOKENS` (nomes de token), `CHART_PALETTE` (referências `var()`, para
CSS/SVG) e `readChartPalette()` (valores resolvidos, para canvas). Consumidor JS de
gráfico **não** declara cor própria — lê a paleta, e trocar o tema troca as cores.

`src/views/**` são páginas, não primitivas: podem compor componentes deste registro,
mas não definem estilo compartilhado novo — nem recopiam as classes do §5.1
(`.btn*`, `.modal*`, `.form-group`, `.checkbox-label`, `.error`) no bloco scoped.
Uma cópia local é bug, não estilo de página; o que sobra na view é só a exceção de
layout do §5.1.

## 7. Checklist WCAG

Antes de considerar um componente pronto:

- [ ] Contraste de texto ≥ 4.5:1 (texto normal) e ≥ 3:1 (texto grande, ícone, borda
      de controle) nos **dois** temas. Tokens de status do tema claro são escolhidos
      para passar em texto sobre `--color-surface`. `--color-text-muted` é o par
      automatizado: o smoke test de tokens mede-o contra `--color-surface`,
      `--color-surface-raised` e `--color-surface-sunken` nos dois temas (§3); os
      demais pares são conferidos na revisão.
- [ ] Todo elemento interativo tem estado de foco visível via tokens de foco
      (`--focus-ring*`), nunca `outline: none` sem substituto.
- [ ] Estado nunca é comunicado só por cor (status tem rótulo/ícone).
- [ ] Layout sobrevive a `zoom 200%` e a `prefers-reduced-motion`.
- [ ] Alvo de toque ≥ 24×24 px efetivos.
- [ ] `.high-contrast` mantém contraste ≥ 7:1.

## 8. Fronteiras explícitas (o que NÃO faz parte)

- **Não** é biblioteca de componentes publicada nem tema Tailwind. É CSS de
  aplicação: custom properties + utilitários, sem build step de tema.
- **Não** substitui o brand-kit. O brand-kit continua sendo a fonte de valores por
  tenant; o sistema de tokens é a camada de nomes por onde ele passa.
- **Não** cobre movimento/animação. `prefers-reduced-motion` e a camada de
  acessibilidade pertencem à trilha de primitivas acessíveis.
- **Não** cobre página/rota, nem estado de dados. Tokens são estilo, não
  comportamento.
- **Não** cobre cor de terceiros: marcas de provedor de pagamento, ícones e logos
  ficam fora da escala de status.
- **Não** versiona tokens como pacote separado por enquanto.

## 9. Enforcement: lint de tokens

```bash
bash frontend/scripts/check-tokens.sh              # varre frontend/src
bash frontend/scripts/check-tokens.sh src/views    # varre um caminho
```

Falha (exit 1) ao encontrar em fonte de componente (`.vue`, `.css`, `.ts`, `.tsx`,
`.html`):

- **hex literal** — `#fff`, `#1f2028`, `#12345678`;
- **token aposentado** — §10.

Dispensas: `src/styles/tokens.css` (a camada de valores) e `__tests__/` (asserções).

Uso recomendado em CI/pre-commit, conforme a dívida for paga:

```bash
cd frontend && bash scripts/check-tokens.sh
```

Enquanto a dívida da §11 não zerar, a lane deve rodar reportando o resultado sem
bloquear o merge; ao zerar, passa a bloquear. A ligação no workflow é da trilha de
CI (`.github/workflows/**`).

## 10. Tokens aposentados

Componente não lê a camada 1. Estes nomes, portanto, estão aposentados **para
código de componente** e aparecem no lint:

`--bg`, `--text`, `--text-h`, `--border`, `--code-bg`, `--accent`, `--accent-bg`,
`--accent-border`, `--social-bg`, `--shadow`, `--sans`, `--heading`, `--mono`.

Mapa de substituição: §2 (todos têm equivalente semântico). Continua válido usar
nomes derivados — `--shadow-md`, `--color-text`, `--font-sans` — porque o limite do
padrão é o nome exato.

Aposentar um token novo: adicionar a substituição em §2, entrar na lista acima, no
lista do lint (`RETIRED_RE` em `check-tokens.sh`) e no mesmo commit.

## 11. Dívida de migração

Medido no commit que introduziu este contrato (`bash frontend/scripts/check-tokens.sh`):

| Item | Valor |
| --- | --- |
| violações | 996 |
| arquivos | 50 |
| hex literal | 228 |
| token aposentado | 768 |

Nenhum componente fora deste contrato foi migrado nesta entrega: `style.css` e a
camada de tokens são a única superfície tokenizada. A varredura do lint lista
arquivo e linha de cada pendência — é o plano de migração, não um aviso decorativo.
Pagar a dívida é trabalho das trilhas seguintes; a lista encolhe por arquivo, e o
lint reexibe o total a cada execução.

## 12. Como evoluir

- **Adicionar token**: valor em `tokens.css`, entrada em §3 ou §4, par claro/escuro
  se for cor, e na lista do smoke test se for obrigatório.
- **Renomear token**: renomear em `tokens.css`, todos os consumidores no mesmo
  commit (sem alias de compatibilidade) e este documento. Nome antigo entra em §10 e
  no `RETIRED_RE`.
- **Remover token**: só depois de zerar consumidores; então sai daqui e do smoke test.
