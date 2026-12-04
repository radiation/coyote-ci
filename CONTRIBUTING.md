# Contributing to Coyote CI

## Documentation review checklist

- Start at the [documentation index](docs/README.md). Keep user tasks in guides, deployment and recovery steps in topology runbooks, contributor setup here, and semantics in the linked references. Link rather than maintaining a second interface catalog.
- Update the owner of the changed contract: [pipeline syntax](docs/reference/pipeline.md), [lifecycle and locking](backend/docs/state-machine.md), [user identity](backend/README.md#identity-sessions-and-access), [helper authorization](docs/workspace-helper-capabilities.md), [deployment procedures](deploy/docs/production-architecture.md), or [Coyote release publication](docs/releases.md).
- Check examples against the parser and implementation tests, API shapes against generated REST descriptions, CLI commands against that release's help, MCP capabilities against registered tools, and coordinates against the hashed published manifest.
- Check local links and GitHub fragments, packaged guide links, Markdown tables, fences and images. Render changed diagrams in light and dark themes. Preserve stable anchors when extracting sections.
- Change an installation pin only with clean, checkout-free evidence **for that topology**. Record version, source, manifest and chart digests, platform, schema, readiness and a real build/log/artifact check. State what was not exercised; a render is not an install, and a controller replacement is not a disaster restore.

## Development workflow

Clone your fork or the upstream repository, then create a focused `feature/<topic>` branch. Start with the [local development guide](docs/contributing/local-development.md) to run the application, verify a build, or troubleshoot your environment. The [architecture guardrails](docs/architecture-guardrails.md) describe the package boundaries.

Run `make install-hooks` once per clone. Before requesting review, run the focused tests for your change and `make pre-push-check`. Cover at least 80% of new or materially changed executable application code (patch coverage, not whole-project coverage). Include the commands and results in the PR and identify anything not tested.

Update affected documentation and examples in the same PR when changing user-facing behavior, CLI commands, API contracts, pipeline syntax, configuration, or deployment workflows. For database changes add a new numbered migration; never rewrite applied migrations. See the [migration guide](deploy/docs/database-migrations.md).
