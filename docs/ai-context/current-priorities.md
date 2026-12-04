# Coyote CI Current Priorities

This file captures current product and engineering priorities for AI assistants working in this repository.

It should be updated after meaningful PRs or roadmap changes.

## Current focus

Current work is focused on making Coyote CI easier to inspect, operate, and reason about.

Near-term priorities include:

- CLI-first remote workflow foundations, especially build inspection, logs, artifacts, rerun/retry, and agent-friendly JSON output
- build detail UX polish
- artifact browser and release browsing polish
- source and provenance linking polish
- queue operational visibility
- auth, RBAC, project membership, and API token foundations
- scope-aware API-token authorization for build, log, artifact, and rerun APIs
- notifications
- behavior-preserving refactors that improve maintainability
- frontend polish that improves clarity without broad redesigns

## Recent completed capabilities and current baseline

- The Coyote release pipeline builds all five images for linux/amd64 and linux/arm64, packages the unified Helm chart and six CLI archives, and publishes complete V3 manifests through `coyote release publish-coyote`. Registry index digests, artifact checksums, build provenance and exact-image Goose targets are verified; product channels are opt-in. The predecessor planner/builder, standalone Helm publisher and legacy shell release wrapper/assessor are retired. Use the Go CLI for resolution and channel promotion; V1/V2 readers and release-store compatibility remain supported. `make helm-package-validate` runs consolidated schema assertions and package-integrity self-tests once; Ruby remains only in the structural Helm test script. See the release reference for [publication prerequisites](../releases.md#publication-prerequisites) and [legacy compatibility](../releases.md#legacy-v1v2-publication-and-recovery). Real Cloud Build/registry validation remains an operational prerequisite.
- `deploy/helm/coyote-ci` is the sole chart for the control plane, optional MCP, automatic blocking Goose hooks, and optional workers. The GKE installation has completed its unified-release migration; `deploy/helm/gke-values.yaml` and an immutable release overlay are deployed with standard Helm commands. Historical two-release orchestration, raw GKE deployment manifests, and cutover fixtures are removed; recovery archives remain outside Git. Workers use `worker.enabled` and a preexisting `executionNamespace`; native Secrets and retained filesystem PVCs remain portable defaults. `backend/cmd/migrate` provides shared advisory locking for Helm, Compose and Make. V3 overlays carry the schema target; forward upgrades need no source range. Pending migrations on an existing database require explicit online compatibility or maintenance acknowledgment. See `deploy/helm/README.md` and `deploy/docs/database-migrations.md` for prerequisites, retry and rollback boundaries.
- artifact lineage plus automatic generated artifact version/channel labels V1 is complete
- versioned image publication uses a Build-owned application version as the exact Cloud Build/Artifact Registry tag, requires immutable Artifact Registry tags before versioned submission, and persists the registry-visible tag plus immutable digest reference; unversioned image builds preserve their existing behavior. Recovery is idempotent for the same execution job; content-addressed reuse across distinct Builds sharing a version tag remains deferred.
- artifact-local generated version templates and channels are configured per artifact declaration, not a top-level `release` block; collected artifacts with a matching declaration otherwise inherit a resolved build application version unless opted out, without moving channels
- generic application releases are opt-in through `pipeline.release`; expected artifact and image outputs are snapshotted after a Build-owned application version resolves, server-side reconciliation completes releases only after every immutable output is verified, and generic `latest`/manual `stable` channels remain separate from artifact-local and Coyote product-release channels
- notifications are an active product feature area after the artifact/provenance slice
- local Mailpit-backed email notification plumbing is the first notifications slice; SMTP config lives in `backend/internal/platform/config`, transport plumbing lives in `backend/internal/platform/email`, and local inspection is via `http://localhost:8025`
- the current notification slice is terminal build email for failed and successful builds with durable notification targets and project/job subscriptions, env-recipient fallback when no subscriptions match, durable per-recipient delivery records/dedupe, and small admin-style backend endpoints for managing email targets and project/job subscriptions without direct SQL: config lives in `backend/internal/platform/config`, SMTP transport lives in `backend/internal/platform/email`, admin CRUD orchestration lives in `backend/internal/service/notification_service.go`, target/subscription persistence lives in `backend/internal/repository/notification_subscription_repository.go` plus `backend/db/migrations`, delivery persistence lives in `backend/internal/repository/notification_delivery_repository.go`, worker/server wiring lives in `backend/cmd/server` and `backend/cmd/worker`, terminal build hooks live in `backend/internal/service/build/lifecycle.go` and `backend/internal/service/build/completion.go`, admin API wiring lives in `backend/internal/http/handler/notification_handler.go` and `backend/internal/http/router.go`, and local/manual verification uses the notification target/subscription API plus `POST /api/dev/notifications/sample-build` and Mailpit at `http://localhost:8025`
- the current frontend notification slice is a small admin/settings UI at `frontend/src/pages/NotificationsPage.tsx` mounted under `/settings/notifications`; it manages email targets plus project/job subscriptions using the existing notification API and local Mailpit verification flow
- the current Slack notification slice adds instance-level Slack workspace connection metadata for admins, self-scoped personal Slack identity linking, and commit-author personal Slack DM delivery with independent per-event email/Slack preference controls; linking persists stable Slack member IDs only, delivery uses `chat.postMessage`, and shared Slack webhook targets remain separate
- Slack terminal build notifications now include real copyable CLI follow-up commands based on implemented `coyote build status`, `coyote build logs`, and `coyote build retry` flows; success stays minimal, failed-build log hints prefer a specific failed-step index when known, and notifications must not suggest nonexistent commands
- the current notification delivery refactor replaces recipient-string dedupe with a claimable transport-aware delivery ledger backed by stable internal destination ids; the current slice now includes atomic claim acquisition, bounded retry eligibility and scheduling metadata, stale-claim reclamation, permanent-vs-retryable failure handling, lost-claim-safe sent/failure transitions, and a server-owned recovery drain that actively processes due retries and expired sending claims across memory and Postgres implementations while keeping the ledger claim authoritative
- the current CLI slice adds a thin `coyote` binary under `backend/cmd/coyote` plus `backend/internal/cli` and `backend/internal/apiclient`; it now covers version reporting, named server contexts, token storage, auth status, server info, build inspection, artifact download, and read-only project/job discovery via `project list/show` and `job list/show`, and JSON output remains the stable automation interface for those inspection commands
- API tokens now persist sorted scopes and backend authorization requires both the owning user's permission and the token's required scope for build metadata, log reads, artifact reads, and build-run style actions; valid tokens may still call `/api/me` without a resource scope
- project and job discovery for API-token callers now also requires `build:read`; project selectors accept id or slug, and job name selectors require a project-scoped lookup to resolve ambiguity server-side
- anonymous backend browsing is available only through `/api/public/projects` and project-scoped public build endpoints for projects explicitly marked `is_public`; responses are redacted and the authenticated API/RBAC surface remains unchanged. Anonymous frontend shell, browsing pages, and mutation/log/artifact control handling remain deferred.

## Next likely notification follow-ups

- Additional notification observability and operator inspection around per-transport delivery records is a likely follow-up now that personal DM delivery exists.
- Shared project/job Slack channel routing is a future follow-up, but should remain deferred until owner-or-maintainer authorization for shared destinations is designed.
- A dedicated notification-runner process remains deferred; the current recovery loop runs inside server processes and multiple servers may run it safely because the delivery ledger claim remains authoritative.
- Recovery from terminal builds that were persisted but never reached notification planning is still deferred.

## Current development style

Prefer:

- small PR-sized changes
- behavior-preserving refactors
- explicit state transitions
- focused tests
- clear source/build/artifact relationships
- incremental UX improvements
- backend/frontend changes that preserve existing contracts unless intentionally changing them

Avoid:

- broad rewrites
- speculative abstractions
- unrelated cleanup bundled into feature work
- new distributed systems machinery unless requested
- AI/MCP/product-intelligence work unless specifically in scope
- full dependency graph engines unless explicitly requested

## Current UI direction

The UI should favor operational clarity.

Recent direction includes:

- build detail pages that surface the most important information quickly
- artifact views that behave more like release/lineage browsers than flat file lists
- queue views that show running, queued, failed, and completed work in an operator-friendly way
- provenance/source information that is visible and easy to navigate
- cards/sections that avoid unnecessary density while still fitting important context

Global Builds history uses newest-first offset windows; its status filter applies only to the loaded page. Backend follow-ups, outside the frontend redesign:

- Add server-side status and job filters; evaluate time-window filtering.
- Apply read visibility before pagination to avoid sparse or empty authorized pages, and return reliable pagination metadata or a continuation token.

## Current backend direction

The backend should preserve clear layered boundaries:

- handlers parse requests and map responses
- services own workflow orchestration and business logic
- repositories own persistence and transaction-safe updates
- domain types stay free of HTTP and database-driver concerns
- lifecycle/state-machine behavior should be explicit and tested

## Current AI/token workflow

When using AI coding agents:

- start from this file, `.github/copilot-instructions.md`, and the smallest relevant `docs/ai-context/` files
- for non-trivial PR slices, use the discovery and implementation recipes in `docs/ai-context/prompt-recipes.md`
- query CodeGraph before broad grep/find/read scans when `.codegraph/` exists
- for frontend/backend contract questions, check Swagger/OpenAPI and existing frontend API client/types before opening backend handlers
- identify concrete files with full repo-relative paths
- inspect only the smallest relevant file set
- treat source code, migrations, tests, and recent diffs as authoritative
- do not scan broad directories unless necessary
