# Coyote documentation

**New here?** [Run your first build](getting-started.md): create a project, save a job, follow its log and download the file it produced.

| To do this | Start here |
| --- | --- |
| Install Coyote on a dedicated host or Kubernetes | [Docker Compose](../deploy/docs/single-host-compose.md) or [Helm](../deploy/helm/README.md) |
| Save a job, author a pipeline, reuse dependencies | [Jobs and pipelines](guides/jobs-and-pipelines.md) |
| Investigate a failure or receive notifications | [Builds and notifications](guides/builds-and-notifications.md) |
| Find, version and release build outputs | [Artifacts and releases](guides/artifacts-and-releases.md) |
| Automate a run or give an agent diagnostic access | [Agent workflows](guides/agent-workflows.md) |

## References

[Pipeline and server configuration](../backend/README.md) · [REST API](../backend/docs/swagger.yaml) · [API tokens](../backend/docs/api-tokens.md) · [Execution states](../backend/docs/state-machine.md) · [Artifact model](../backend/docs/artifact-model.md) · [Application releases](../backend/docs/application-releases.md) · [Coyote software releases](releases.md)

Working on Coyote itself? See [contributing](../CONTRIBUTING.md) and [local development](contributing/local-development.md).
