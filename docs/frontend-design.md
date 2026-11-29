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

Keep the text wordmark in the header. The inline-flex `.logo` can accept the final compact C monogram beside the name; avoid a duplicate accessible name. The front-facing emblem is reserved for occasional standalone use. Do not generate substitutes, use an emoji, or add a background watermark before approved assets arrive.