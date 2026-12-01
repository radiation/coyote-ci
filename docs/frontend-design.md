# Coyote CI visual foundation

Design for someone investigating a build: identity, state, time, and the next useful link should be easy to scan. Use Overview as the reference. Keep existing workflows, navigation names, route selection, and authorization intact.

## Themes

Use the semantic custom properties in `frontend/src/styles.css`. The existing theme preference sets `data-theme` on the root; components should not branch on light or dark mode.

| Role | Light | Dark |
| --- | --- | --- |
| Page / main surface | `#F6F1E6` / `#FBF8F2` | `#1E1A17` / `#2A2521` |
| Primary / secondary text | `#2F3540` / `#5F6773` | `#EAE3D8` / `#BDB4A8` |
| Divider | `#DED7CA` | `#453D36` |
| Decorative blue / warm neutral | `#8FB5D6` / `#CBBBA3` | `#7FA8C6` / `#6B5748` |

Use `--color-brand` for decoration, not link text. Use `--color-link` and `--color-link-hover` for links, `--color-accent` with `--color-accent-contrast` for commands, and `--color-nav-selected` with a visible edge for the current nav item. Use `--color-focus` for keyboard outlines. Disabled controls have separate `--color-disabled-text` and `--color-disabled-bg` tokens. Status roles (success, warning, error, info, neutral) each have `-text`, `-bg`, and `-border` colors; always include the state name.

## Layout and type

- Use `--font-ui` (the existing system sans stack); use `--font-mono` for identifiers, hashes, and code. Use tabular numerals for comparable counts and timestamps. Keep metadata readable and allow long identifiers to wrap without losing their link or value.
- Use PageHeader for the page title. Use short section headings and compact secondary text. Use the 4, 8, 12, 16, and 24 px spacing tokens to group related information before adding a border.
- Prefer unboxed page sections separated by a single thin rule. Keep dashboard counts inline, not in KPI tiles. Reserve panels for genuinely framed tools or repeated entities; avoid nested cards, gradients, and elevation. Controls use a 4 px radius; framed surfaces use 6 px.
- Tables and lists should share column alignment across rows. Put identity first, status alongside it, context below, and time in a consistent trailing position. On narrow screens retain source order and let metadata wrap underneath. Keep large tables scrollable locally, not at page level.

## Accessibility and branding

Check at 375 px and at desktop width in both themes. Aim for at least 4.5:1 for normal text and 3:1 for focus and control boundaries. Preserve named regions, keyboard order, visible focus, and current-link semantics. Distinguish loading, empty, stale, and denied states with text, not color alone.

The approved boards are in `docs/design/references/`. Use `frontend/public/coyote-monogram.svg` for the first C of the header wordmark and for the SVG favicon. Pair the 26 px mark directly with `oyote CI`, with no inter-item gap. Keep the existing header padding, pale blue light header and high-contrast theme text. For an icon alone, use the same square SVG at 16, 24 or 32 px; its transparent eye and background work in either theme. Do not recolor the text to match the decorative blue.

Reserve `frontend/public/coyote-emblem.svg` for sign-in: the 24 px emblem sits inside the anonymous Sign in action with normal button spacing. Its blue crown, ecru muzzle and open ears work on both backgrounds. No watermark is used today. Any future decorative watermark belongs in an otherwise empty welcome area at very low opacity, never behind controls, logs or tables.

Keep explicit square image dimensions to reserve space. The home link is named `Coyote CI home`; both images use empty alt text because the controls already have accessible names. Keep the full wordmark and visible focus at mobile widths. Check at 375, 768 and 1366 px in both themes.