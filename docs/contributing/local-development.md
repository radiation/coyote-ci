# Local development

This stack runs trusted development workloads on a local Docker daemon. It is not a single-host production installation. The worker has the host Docker socket and passes it into step containers. That grants root-equivalent control of the daemon host; loopback ports do not make untrusted pipelines safe.

## Start the application

Install Git and Docker Engine with Compose v2 (Docker Desktop on macOS). You do not need host Go, Node, a cloud account, or repository credentials for the stack. A cold start needs network access to public container registries, Debian packages, Go modules and npm. From a new checkout:

```bash
git clone https://github.com/radiation/coyote-ci.git
cd coyote-ci
cp .env.example .env
docker compose up -d --build
docker compose ps -a
```

Only copy the template on first setup. Compose uses the root `.env` for interpolation; it does not export every entry to every process. Exported shell variables take precedence. Check [development Compose](../../docker-compose.yml) for forwarded settings and fixed values. Do not source `.env` to configure the host shell.

| Service | Ready when / access |
| --- | --- |
| `db`, `migrate` | PostgreSQL 17 on `localhost:5432` must be healthy; the one-shot Goose migrator must exit **0**. Its stopped container is expected. |
| `mailpit` | Mail UI at <http://localhost:8025>; SMTP on `localhost:1025`. |
| `server`, `worker` | Wait for DB health, successful migrations and Mailpit start. Check <http://localhost:8080/api/health>. Worker has no published port. |
| `frontend` | Starts after server start; allow time for `npm ci` and Air compilation. Open <http://localhost:3000>. Default web auth supplies a synthetic development admin, no login needed. |
| `mcp` (optional) | `docker compose --profile mcp up -d --build mcp`; <http://localhost:8081/readyz>. Uses header auth, not disabled web auth. |

## Edit and verify

Backend sources are mounted into the `server` container. Air rebuilds and restarts `./cmd/server`; inspect `docker compose logs -f server` for compiler errors. Frontend sources are mounted separately from container `node_modules`; Vite updates the open page. The browser uses `/api`; Vite proxies `/api` and `/auth` to `http://server:8080`. Worker sources are **not** mounted: after a change run `docker compose up -d --no-deps --build worker`.

With the stack ready and in default local auth mode, run:

```bash
bash scripts/dev-smoke.sh
```

The build wait defaults to 120 seconds. For a slow image pull or a busy worker, run `COYOTE_SMOKE_BUILD_TIMEOUT_SECONDS=300 bash scripts/dev-smoke.sh`.

This needs Bash, curl, jq, Git, Docker Compose and standard shell utilities. It creates a unique project, saved inline job and local Git origin; the Docker step uses public `alpine:3.20`. It checks persisted logs and compares the downloaded `proof.txt` byte for byte. Open the reported build in the UI to inspect its log and artifacts. No external fixture repository is used. Application records remain for inspection; the temporary Git origins live in the service containers and disappear when they are recreated. Re-run the script for a fresh fixture.

## Host tools and gates

For host tools install Make, Go matching the `go` directive in [backend/go.mod](../../backend/go.mod), and Node.js 26 with npm. From the repository root:

```bash
(cd frontend && npm ci)
make install-hooks check-go-version
make backend-format-check backend-lint backend-test
(cd backend && go build ./...)
make frontend-lint frontend-test frontend-build
make pre-push-check
```

The final gate also verifies generated Swagger docs. Use `npm --prefix frontend run test:coverage` for frontend coverage; CI checks [patch coverage](../../codecov.yml). For a Go upgrade, align the Dockerfile default and Coyote pipeline Go image with the module. No private version override is needed.

Optional: to run Go commands such as `go build ./backend/...` from the repository root, run `go work init ./backend` there once with the module's Go version. Both `go.work` and `go.work.sum` are Git-ignored. Neither CI nor the Make targets require a workspace; when one exists, `make check-go-version` also checks its `go` directive against the module.

To run native processes instead of their Compose counterparts, start only `docker compose up -d db migrate mailpit`. Export `DATABASE_URL=postgres://coyote:coyote@localhost:5432/coyote_ci?sslmode=disable` and a shared writable `ARTIFACT_STORAGE_ROOT` for native server and worker, then run `go run ./cmd/server` and `go run ./cmd/worker` from `backend/` in separate terminals with those settings. The Docker worker needs the local Docker CLI, daemon and a daemon-visible workspace. Run `npm --prefix frontend run dev` from the repository root in a third terminal; the native Vite proxy defaults to `http://localhost:8080`. Do not run these alongside Compose processes using the same ports or queue.

## Notification and fixture checks

In the development stack's disabled auth mode, the sample `POST /api/dev/notifications/sample-build` exercises the real SMTP sender. Check the message in Mailpit at `http://localhost:8025` or inspect `/api/v1/messages` there. Set `EMAIL_NOTIFICATIONS_ENABLED`, `EMAIL_NOTIFICATION_RECIPIENTS`, `SMTP_HOST`, `SMTP_PORT` and `SMTP_FROM_ADDRESS`; optional SMTP credentials are not needed for local Mailpit. To check a real terminal event, configure a target and subscription for your fixture project and run a failing job. See [notification settings](../guides/builds-and-notifications.md) and [REST contracts](../../backend/docs/swagger.yaml).

For repeatable build/queue examples use the [fixture runner](../../scripts/run-fixtures.sh) with the public `radiation/coyote-ci-fixtures` repository. Success, intentional failure, long logs and artifact collection use different repository pipeline paths. The optional `real-network` group needs external registries and package hosts. For cache investigation run the same cache job twice; compare lookup, restore and save messages, not just elapsed time. Point all clients at the local fixture instance, not a shared server.

## Optional MCP smoke check

Use the development Compose `mcp` profile with the API and MCP configured for authenticated access. Provision a real user, a project-visible build and a scoped PAT. Check `http://127.0.0.1:8081/readyz`, then connect MCP Inspector to `http://127.0.0.1:8081/mcp` with that bearer token. List tools, call `coyote_get_build` with the build ID, and for a failed build call `coyote_get_build_failures`. `coyote_get_step_logs` also needs `build:logs`; it pages by sequence, with entry and byte limits. Redaction is best effort. Artifact tools return metadata only. Verify missing credentials yield 401 and missing scope or membership does not return build data.

For a private Kubernetes MCP Service, check for a port conflict first and bind a dedicated IPv4 loopback port (for example `kubectl -n coyote-ci port-forward --address 127.0.0.1 svc/coyote-mcp 18081:8081`). Use the address printed by kubectl; don't put credentials in the URL or expose the service publicly.

## Stop and troubleshoot

- **Normal shutdown:** `docker compose down`. Restart with `docker compose up -d`. Named volumes retain PostgreSQL data and filesystem artifacts. Add a new numbered migration for schema changes; see [migration conventions](../../deploy/docs/database-migrations.md).
- **Destructive reset:** only for a disposable project, `docker compose down -v` removes its named volumes, including database and artifact bytes. It does not remove host bind directories. The smoke script never resets application data.
- **Container or port conflict:** don't remove someone else's stack. Fixed names, ports and `/tmp/coyote-builds` collide even under a different project name; use a dedicated machine/daemon for independent acceptance.
- **401 or proxy failure:** check `docker compose logs server frontend` and the effective auth mode (`docker compose exec server printenv AUTH_MODE`). The template expects `disabled`; a shell export can override it. Don't disable auth on a shared installation. A transient 502 before Air finishes is expected.
- **Build won't execute:** inspect `docker compose logs worker migrate` and `docker compose exec worker docker version` (both client and server). Check Docker Desktop file sharing/socket access. Host and worker must see the same absolute `/tmp/coyote-builds` bind: sibling step containers are created by the host daemon.
- **Missing files after recreation:** step workspaces are temporary. Runtime cache binds live under the shared workspace, while worker-local cache snapshots do not survive recreation. Artifacts are collected by the worker into the server's shared named volume. Do not rely on durable workspace-revision restore in this dev stack.
