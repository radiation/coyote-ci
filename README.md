<img src="frontend/public/coyote-monogram.svg" alt="" width="64">

# Coyote CI

**Resilient CI. Agent-native workflows. First-class artifacts.**

[![CI](https://github.com/radiation/coyote-ci/actions/workflows/ci.yml/badge.svg)](https://github.com/radiation/coyote-ci/actions/workflows/ci.yml) [![License: Apache 2.0](https://img.shields.io/badge/license-Apache_2.0-blue.svg)](LICENSE)

Coyote CI is an open-source, self-hosted continuous integration server and artifact repository for engineering teams and autonomous coding agents. Run a saved job from the web or CLI, inspect the steps and logs, and trace a published artifact back to the build and source revision that produced it.

### Built to scale. Designed to recover.

Add workers when you need more execution capacity. PostgreSQL keeps build state independently of the workers running your steps. Leases let workers reclaim abandoned work and reject stale results. Use Docker on a dedicated host or run jobs on Kubernetes. These are [foundations for recovery](backend/docs/state-machine.md), not a promise that a single-host installation is highly available.

### Agent-native from the ground up.

A person and a coding agent can run the same saved job and inspect the same evidence. The native CLI and REST API offer scoped access to builds, logs and artifacts; read-only MCP tools let an agent investigate a failure or trace an output. No particular model or agent is required.

**Planned: validate before committing.** Submit uncommitted workspace changes, run the full CI cycle remotely, inspect failures, fix and retry before committing to Git. Today Coyote runs jobs against Git refs; it does not accept an agent's uncommitted working tree.

### Artifacts are first-class citizens.

Download the exact file a build produced. Give it an immutable package version, move a package channel to a tested result, or trigger a downstream job when a matching output is published. Coordinate several outputs in an [application release](backend/docs/application-releases.md). Jobs can also use [managed execution images](docs/guides/jobs-and-pipelines.md) to pin the environment that produced them.

![Demo project with saved jobs and recent builds](docs/images/project-activity.png)

![Successful Proof build showing the verify step and its recorded output](docs/images/build-proof.png)

## Deployment options

**[Kubernetes](deploy/helm/README.md)** is recommended for organizations that need independently scalable execution capacity and resilient production infrastructure. **[Docker Compose](deploy/docs/single-host-compose.md)** is the fastest way to get started and a supported production option for smaller installations on a dedicated host. Both share the same build, artifact and programmatic access model; neither is automatically highly available. See [production architecture and recovery](deploy/docs/production-architecture.md) for backend-specific limits.

<a id="try-coyote-on-one-host"></a>

## Quickstart: Docker Compose on one host

Install the published [0.0.35 release](https://storage.googleapis.com/bryanchoate-coyote-ci-releases/releases/0.0.35.json) without cloning Coyote, building images or signing in to a registry. The installer comes from the exact source commit recorded in the release manifest.

Use a dedicated trusted Linux amd64 or arm64 Docker host with Compose 2.24.4+, Buildx, a POSIX shell, curl, jq and OpenSSL. Allow HTTPS to the public release store, GitHub and image registries. Start in a private path without spaces; port 3000 must be free. This evaluation bundles PostgreSQL and disables identity on loopback. Do not share, proxy or tunnel the port.

**Use a fresh host:** the quickstart uses the fixed Compose project name `coyote` and assumes there is no existing Coyote Compose installation on the host.

```sh
(
  set -eu
  VERSION=0.0.35
  INSTALLER_COMMIT=a188bb5d0896d4771114f3985c330c660f43b8e1
  umask 077
  mkdir coyote-install && cd coyote-install
  curl -fSLo install-assets.sh "https://raw.githubusercontent.com/radiation/coyote-ci/$INSTALLER_COMMIT/deploy/compose/install-assets.sh"
  sha256() { openssl dgst -sha256 -r "$1" | awk '{print $1}'; }
  test "$(sha256 install-assets.sh)" = 2b50ab639da957a177c858853d5f368b5cd836c4d05c0a53b92d5fb58083b52d
  sh install-assets.sh "$VERSION"
  R="$PWD/releases/$VERSION"
  test "$(sha256 "$R/manifest.json")" = 8ff8219974a663679298c380e872a35d5cf313aceb810bfc5803f68dbc3bd590
  sh "$R/install-assets.sh" init
  SITE="$PWD/site"
  unset COYOTE_SERVER_IMAGE COYOTE_WORKER_IMAGE COYOTE_FRONTEND_IMAGE COYOTE_MIGRATE_IMAGE COYOTE_MCP_IMAGE MIGRATION_SCHEMA_TARGET
  dc() {
    docker compose -p coyote --env-file "$SITE/site.env" --env-file "$R/release.env" \
      -f "$R/docker-compose.prod.yml" -f "$R/postgres.yml" -f "$R/evaluation.yml" "$@"
  }
  dc config --quiet && dc pull && dc up -d --wait
  curl -fsS http://127.0.0.1:3000/api/readyz
)
```

Open `http://127.0.0.1:3000`. For authenticated deployments, external PostgreSQL, upgrades or backups, use the [single-host installation guide](deploy/docs/single-host-compose.md).

## Run your first pipeline

In **Projects > Project directory**, create `Demo` with slug `demo`. Under **Projects > All jobs**, create an enabled job named `Proof` in Demo. Set its repository to `https://github.com/radiation/coyote-ci-fixtures.git` and default ref to `main`. Choose **Inline YAML**:

```yaml
version: 1
pipeline: {name: proof, image: "alpine:3.20"}
steps:
  - name: verify
    run: echo coyote-compose-ok | tee proof.txt
    artifacts: [{name: proof, path: proof.txt}]
```

Save the job and choose **Run Now**. In **Activity > Builds**, open the build and read the `verify` log. Download `proof.txt` from its artifacts: the file and the log should both contain `coyote-compose-ok`. The server and worker need access to the public Git repository, even for inline YAML.

## Run it from an agent

An agent can run that same check at a Git ref and use the build ID to follow it without scraping the UI. With the [CLI configured](docs/guides/agent-workflows.md) and jq installed:

```sh
build=$(coyote job run Proof --project demo --ref main --yes --json | jq -er '.run.build_id') &&
  coyote build watch "$build"
```

The [agent workflow guide](docs/guides/agent-workflows.md) covers failure logs, artifact downloads, REST and read-only MCP access.

## Where next?

<a id="identity-sessions-and-rbac-v1"></a>

For identity, sessions and role-based access, see [the backend identity guide](backend/README.md#identity-sessions-and-access).

- [Getting started](docs/getting-started.md) and [user guides](docs/README.md)
- [Dedicated-host Compose installation](deploy/docs/single-host-compose.md) or [Kubernetes deployment with Helm](deploy/helm/README.md)
- [Contributing](CONTRIBUTING.md) and [local development](docs/contributing/local-development.md)

Coyote CI is licensed under the [Apache License 2.0](LICENSE).
