# Contributing to Coyote CI

Clone your fork or the upstream repository, then create a focused `feature/<topic>` branch. Start with the [local development guide](docs/contributing/local-development.md) to run the application, verify a build, or troubleshoot your environment. The [architecture guardrails](docs/architecture-guardrails.md) describe the package boundaries.

Run `make install-hooks` once per clone. Before requesting review, run the focused tests for your change and `make pre-push-check`. Cover at least 80% of new or materially changed executable application code (patch coverage, not whole-project coverage). Include the commands and results in the PR and identify anything not tested.

Update affected documentation and examples in the same PR when changing user-facing behavior, CLI commands, API contracts, pipeline syntax, configuration, or deployment workflows. For database changes add a new numbered migration; never rewrite applied migrations. See the [migration guide](deploy/docs/database-migrations.md).
