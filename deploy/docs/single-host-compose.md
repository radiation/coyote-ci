# Single-host Docker Compose installation

Use a dedicated trusted Docker host (Linux amd64 or arm64), Compose 2.24.4+ with Buildx, POSIX shell, curl, jq and OpenSSL. Allow registry, source and release HTTPS access. No source checkout, compiler or Coyote CLI is needed. This is not the [contributor stack](../../docs/contributing/local-development.md).

## First installation

Start in a new private installation directory. Select an exact published [product release](../../docs/releases.md) containing Compose support. Obtain its installer from the release's documented **immutable source commit**; do not download an installer from a branch, guess a Git tag, or pipe it into a shell. The public release notice must supply `VERSION` and `INSTALLER_COMMIT`.

```sh
umask 077
mkdir coyote-install && cd coyote-install
curl -fSLo install-assets.sh "https://raw.githubusercontent.com/radiation/coyote-ci/$INSTALLER_COMMIT/deploy/compose/install-assets.sh"
sh install-assets.sh "$VERSION"
R="$PWD/releases/$VERSION"
sh "$R/install-assets.sh" init
```

This verifies the five registry indexes include both architectures and stores the original manifest, coordinated `release.env`, and commit-matched assets under `releases/VERSION`. `init` creates `site/site.env`, separate random database and session secrets, and a private workspace. Neither operation replaces existing files. Keep paths simple (absolute paths without whitespace or shell metacharacters); on Docker Desktop use a file-shared host path. Keep the site and secrets directories mode 0700. The database URL file must be readable by the non-root MCP container; its parent directory protects it on the host. Do not source env files or export component image overrides.

For **local evaluation only**, use the bundled PostgreSQL 17 overlay and the explicit disabled-identity overlay. Do not proxy or tunnel its loopback port to other users. Use a unique `-p` and port if other Coyote instances exist. Keep that project name across updates.

```sh
SITE="$PWD/site"
dc() (
  unset COYOTE_SERVER_IMAGE COYOTE_WORKER_IMAGE COYOTE_FRONTEND_IMAGE COYOTE_MIGRATE_IMAGE COYOTE_MCP_IMAGE MIGRATION_SCHEMA_TARGET
  docker compose -p coyote --env-file "$SITE/site.env" --env-file "$R/release.env" -f "$R/docker-compose.prod.yml" -f "$R/postgres.yml" -f "$R/evaluation.yml" "$@"
)
dc config --quiet && dc pull && dc up -d --wait
dc ps -a
dc logs migrate
curl -fsS http://127.0.0.1:3000/api/readyz
```

Visit `http://127.0.0.1:3000`. To create a unique project, save an inline job, run a real Docker step and compare its log and downloaded `proof.txt`, use a small Git repository reachable by **server and worker** (default ref `main`):

```sh
WEB=http://127.0.0.1:3000 SMOKE_REPOSITORY=https://github.com/YOUR-ORG/YOUR-FIXTURE.git bash "$R/prod-smoke.sh"
```

The proof leaves its records for inspection. Use `/api/readyz` for database/schema readiness, `dc exec worker docker version` for daemon connectivity, and the Workers view for a fresh persisted heartbeat. Worker health alone tests only the process.

## Authenticated deployment

- **OIDC:** omit `-f "$R/evaluation.yml"` from `dc`. Set the public HTTPS URL (no trailing slash), issuer, client ID and bootstrap admin email in `site/site.env` using `site.env.example`. Store the provider secret in `site/secrets/oidc_client`; preserve `site/secrets/session`. Terminate TLS at a trusted host proxy to the loopback frontend; replace incoming forwarded headers with the real Host and HTTPS scheme. Register `PUBLIC_URL/auth/callback`. Verify unauthenticated `/api/me` is denied, use `/auth/login`, verify the administrator, then log out (POST `/auth/logout` clears the local cookie, not the IdP session). See [identity, sessions and access](../../backend/README.md#identity-sessions-and-access). For interactive acceptance the smoke script accepts a protected test cookie jar (`SMOKE_COOKIE_JAR`) for the authenticated ingress.
- **Push events:** In every Compose mode, send the site-owned `site/secrets/push_event` value in `X-Coyote-Secret` over a trusted connection. `init` generates this credential independently of the session secret. For an existing site, create the missing file before upgrading with `(umask 077; set -C; openssl rand -hex 32 > site/secrets/push_event)`. To rotate, replace the secret, recreate the server, and update trusted senders. Do not put the value in `site.env`.
- **External PostgreSQL:** omit `-f "$R/postgres.yml"`. Supply a complete `postgres://...` URL in `site/secrets/database_url` instead. Use a reachable hostname, URL-escaped credentials, `sslmode=verify-full` and a trusted CA. For a private CA mount its PEM read-only at the same `sslrootcert` path in migrate/server/worker/MCP via a site overlay. Use an owned application database/schema and sufficient DDL rights for Goose and DML/sequence rights for runtime; cluster superuser is not required. Never point a candidate install at production. See [database configuration](gcp-cloud-sql-postgres.md).
- **Trusted header:** replace evaluation overlay with `header.yml`. Set `BOOTSTRAP_ADMIN_EMAILS` and `TRUSTED_PROXY_NETWORK` to a dedicated external Docker network. Attach only the authenticating proxy and frontend there; do not attach users/workloads to either service network. No frontend or API host ports are published. Proxy to `frontend:3000`, deny anonymous access on all routes, **discard** incoming `X-Coyote-User-Email` and `X-Coyote-User-Name`, set them exclusively from verified identity, overwrite forwarded scheme/host, and implement login/logout at the proxy. This overlay does not authenticate a user by itself. Verify anonymous denial even when identity headers are supplied and verify the actual authenticated identity is unchanged by those headers. Host/network administrators are trusted.
- **MCP:** use `dc --profile mcp up -d --wait`. No host port; never route it through a generic unauthenticated gateway. Configure allowed origins and use [scoped bearer tokens](../../backend/docs/api-tokens.md). `/readyz` is not an auth test. Test the MCP endpoint with missing, invalid and valid tokens.

## Storage and trust

PostgreSQL owns metadata, leases and logs. Named volumes hold authoritative artifact bytes and workspace revisions shared by server and worker. Worker cache snapshots persist but are regenerable. Execution worktrees and runtime cache binds are disposable: the worker and the host daemon **must see the same absolute workspace directory**. Do not reuse another installation's workspace. GCS remains opt-in: configure matching provider/bucket/prefix settings and scoped application-default credentials on each consumer via a site overlay; retain old provider access while rows reference it. See [GCS artifacts](gcp-gcs-artifacts.md) and [workspace revisions](../../backend/docs/workspace-revisions.md).

Only the worker gets the host Docker socket. This gives it root-equivalent host authority; a shared daemon is not strong multi-tenant isolation. `WORKER_MOUNT_DOCKER_SOCKET=true` passes the socket into **every step on this worker**, not just one trusted job. Leave it false for normal work. Heartbeat and lease reclaim can repeat side effects. Immutable managed-image references work without a server-side Docker client; refreshing a tag through the local managed-image publisher requires one and is not supported here. Do not grant the API server the socket. Provider-backed Kubernetes workflows are unchanged.

## Maintenance and recovery

For authenticated smoke validation, `SMOKE_NETRC` may name a mode-0600 netrc for a test proxy. Never use a caller-supplied identity header as proof of authentication. Track registry-native managed-image tag resolution and fail-closed handling for unknown global auth modes separately; the supplied overlays use literal supported modes only.

`dc logs -f server worker frontend` inspects services. `dc --profile mcp down` stops the project without deleting data. Restart using the same project, site, workspace and volumes. **`down -v` deletes named volumes**, not external DBs, GCS objects or host binds; never use it for an upgrade.

Record `jq -r .release "$R/manifest.json"`. Download the new release into a separate directory with `sh install-assets.sh "$NEW_VERSION"`; do **not** run `init` again. Drain work and quiesce ingress, then stop all old writers including MCP. Keep DB running for a consistent dump; back up database, both authoritative blob stores, secrets and site config together. Verify the backup can be restored. For bundled DB use `dc exec -T db pg_dump -U coyote -Fc coyote_ci > database.dump` into protected backup storage. Review the [migration runbook](database-migrations.md).

```sh
dc --profile mcp stop frontend worker mcp server
R="$PWD/releases/$NEW_VERSION"
dc config --quiet && dc --profile mcp pull &&
  MIGRATION_MAINTENANCE_ACKNOWLEDGED=true dc up --force-recreate --no-deps --exit-code-from migrate migrate &&
  dc up -d --wait
```

Run the last command with `--profile mcp` if previously enabled. A failed migration must leave writers stopped; diagnose before retrying. Do not use `start` or `--no-deps` on application services to bypass the gate. Recheck `/api/readyz`, an old artifact by ID, worker heartbeat and a new proof job. No zero-downtime guarantee: an old image may not understand a migrated schema. Recover incompatible upgrades by restoring the coordinated backup to a stopped installation with its previous release, not by repointing a tag or automatically running `down` migrations.
