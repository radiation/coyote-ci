# Builds and notifications

Open **Activity > Builds** and select a build by job, number and source ref. **Queue** shows work waiting for capacity; **Workers** shows worker availability. A queue entry is not evidence that a command has started. On the build page check the execution status, attempt and revision before interpreting the log.

## Investigate a failure

1. In **Execution**, select the failed step and open **Logs**. Find the command, its output and exit code; the last system message is often the summary rather than the cause. For a queued build with no output, inspect Queue and Workers first.
2. Check **Details**, **Outputs**, the build's artifacts and **Provenance**. Compare the source commit and execution image with a successful build. Treat logs as potentially sensitive even when redaction is enabled.
3. Use **Rerun** for another attempt when appropriate. For a code fix, push the change and run the saved job on the corrected ref. Keep the failed build ID when sharing an investigation; a later success is a different result.

For example, the [first build](../getting-started.md) logs `coyote-compose-ok` and lists one collected artifact. An exit code of zero alone doesn't prove the expected file was collected: check its name, size and download. For scripts, [inspect the same results with the CLI](agent-workflows.md).

## Choose who gets notified

On an authenticated instance, use personal notification settings (`/settings/my-notifications`) to opt into commit-author success or failure events. Choose a delivery method your administrator has configured. For personal Slack DMs, first link your Slack identity in the connected workspace, then enable Slack for the desired events. Linking alone does not subscribe you.

Administrators manage shared delivery configuration under `/settings/notifications`. Email delivery needs a working SMTP sender. Connecting a Slack workspace does not create project or job channel routing. See the [Slack setup and identity guide](../slack-workspace-integration.md) and the [local Mailpit check](../contributing/local-development.md#notification-and-fixture-checks).
