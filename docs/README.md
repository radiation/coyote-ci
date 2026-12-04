# Coyote documentation

**New here?** [Run your first build](getting-started.md): create a project, save a job, follow its log and download the file it produced.

| To do this | Start here |
| --- | --- |
| Choose a topology or scale execution | [Production architecture and recovery](../deploy/docs/production-architecture.md) |
| Install Coyote | [Kubernetes with Helm](../deploy/helm/README.md) or [single-host Docker Compose](../deploy/docs/single-host-compose.md) |
| Secure, monitor, upgrade or restore a site | [Production operations](../deploy/docs/operations.md) |
| Save a job, author a pipeline, reuse dependencies | [Jobs and pipelines](guides/jobs-and-pipelines.md) |
| Investigate a failure or receive notifications | [Builds and notifications](guides/builds-and-notifications.md) |
| Find, version and release build outputs | [Artifacts and releases](guides/artifacts-and-releases.md) |
| Automate a run or give an agent diagnostic access | [Agent workflows](guides/agent-workflows.md) |

## References

| Topic | Canonical references |
| --- | --- |
| Pipeline and execution | [Pipeline language](reference/pipeline.md), [execution states and locking](../backend/docs/state-machine.md), [Kubernetes execution](../backend/docs/kubernetes-execution.md), [server and worker settings](../backend/README.md#configuration) |
| Identity and programmatic access | [Identity and roles](../backend/README.md#identity-sessions-and-access), [API tokens](../backend/docs/api-tokens.md), [REST API](../backend/docs/swagger.yaml), [CLI and read-only MCP](guides/agent-workflows.md), [trusted helper identity](workspace-helper-capabilities.md), [Slack identity and scopes](slack-workspace-integration.md) |
| Artifacts and workspaces | [Artifact model](../backend/docs/artifact-model.md), [workspace revision format and restore](../backend/docs/workspace-revisions.md), [generic application releases](../backend/docs/application-releases.md) |
| Software distribution | [Coyote product publication and compatibility](releases.md), [Helm OCI packaging](helm-oci-distribution.md), [database migrations and rollout](../deploy/docs/database-migrations.md) |

Working on Coyote itself? See [contributing](../CONTRIBUTING.md) and [local development](contributing/local-development.md).
