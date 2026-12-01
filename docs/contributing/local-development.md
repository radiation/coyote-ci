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

## Stop and troubleshoot

- **Normal shutdown:** `docker compose down`. Restart with `docker compose up -d`. Named volumes retain PostgreSQL data and filesystem artifacts. Add a new numbered migration for schema changes; see [migration conventions](../../deploy/docs/database-migrations.md).
- **Destructive reset:** only for a disposable project, `docker compose down -v` removes its named volumes, including database and artifact bytes. It does not remove host bind directories. The smoke script never resets application data.
- **Container or port conflict:** don't remove someone else's stack. Fixed names, ports and `/tmp/coyote-builds` collide even under a different project name; use a dedicated machine/daemon for independent acceptance.
- **401 or proxy failure:** check `docker compose logs server frontend` and the effective auth mode (`docker compose exec server printenv AUTH_MODE`). The template expects `disabled`; a shell export can override it. Don't disable auth on a shared installation. A transient 502 before Air finishes is expected.
- **Build won't execute:** inspect `docker compose logs worker migrate` and `docker compose exec worker docker version` (both client and server). Check Docker Desktop file sharing/socket access. Host and worker must see the same absolute `/tmp/coyote-builds` bind: sibling step containers are created by the host daemon.
- **Missing files after recreation:** step workspaces are temporary. Runtime cache binds live under the shared workspace, while worker-local cache snapshots do not survive recreation. Artifacts are collected by the worker into the server's shared named volume. Do not rely on durable workspace-revision restore in this dev stack.
