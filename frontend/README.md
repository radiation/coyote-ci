# Coyote CI Frontend

React + TypeScript + Vite UI for listing builds, viewing build details, browsing artifacts, and queueing new builds with a template.

## Artifact Repository UI V1

- The top-level Artifacts page provides search, type filtering, expandable logical artifact items, version history, and in-place immutable version tagging.
- V1 is intentionally read-focused: it does not add mutable alias tags, package-manager-specific publish flows, or a dedicated artifact detail route.

## Local development

See the [local development guide](../docs/contributing/local-development.md) for prerequisites, startup, Vite hot reload, and frontend quality gates. No frontend environment template is required.

## API configuration

- Vite dev proxy target: `VITE_API_BASE` (used by `vite.config.ts`)
  - Default: `http://localhost:8080`
- Browser API base path: `VITE_API_BASE_PATH` (used by `src/api/client.ts`)
  - Default: `/api`

Recommended local setup keeps `VITE_API_BASE_PATH=/api` and uses the Vite proxy.

## Commands

```bash
npm run dev
npm test -- --run
npm run build
npm run lint
```
