# Workspace Helper Capabilities

Kubernetes workspace helpers exchange a projected ServiceAccount token for a short-lived capability bound to the execution attempt, Pod UID and operation. TokenReview verifies the role-specific audience; the server checks the namespace, helper ServiceAccount, bound Pod, execution label and controlling Job. Initial registration requires the live launch claim. A name or label alone never establishes trust.

The capability is HMAC-signed, not an execution claim token or controller credential. Prepare and publish use different roles and audiences. Only trusted helpers receive their projected identities; the build container receives neither the token nor the capability. After lease expiry and controller adoption, only the registered workload can exchange again. HTTP `425` means ownership is changing: retry with a fresh exchange. A `401` is not that signal.

The server enables this exchange only when `COYOTE_WORKSPACE_HELPER_ENABLED=true`, and then requires `COYOTE_WORKSPACE_HELPER_CAPABILITY_SECRET` (at least 32 bytes). `COYOTE_WORKSPACE_HELPER_KUBECONFIG` is the optional server-side Kubernetes identity-verification configuration; in-cluster configuration remains supported. This is independent of `WORKER_EXECUTION_BACKEND` because server and worker processes may be deployed separately.

Configure the server's authoritative revision store for predecessor reads and publication. Filesystem storage needs `COYOTE_WORKSPACE_REVISION_STORAGE_ROOT`; GCS uses its provider configuration. Neither gives the workload direct access to stored archives.

Current Kubernetes workload identity verification assumes the Coyote server can verify identities against the relevant Kubernetes cluster. Multi-cluster identity routing is a future concern and is not part of this slice.

For a server outside the execution cluster, see the [external verifier guide](gke-autopilot-smoke.md). Verifier credentials belong to the server, not the build container.

## Prepare Transport

`coyote-worker workspace prepare` exchanges its projected identity for the `prepare` capability, then calls the internal prepare endpoint with only its execution-job ID and Pod UID. The server resolves the workspace input from the durable execution-job plan: it prepares an exact pinned source checkout with server-owned SCM credentials, or opens the authoritative predecessor revision archive. The helper never receives repository URLs, SCM credentials, storage keys, database configuration, or Kubernetes client configuration.

The endpoint returns a gzip archive with its SHA-256 `Content-Digest` and byte length. The helper verifies both values and safely extracts into a staging directory before atomically promoting the requested local workspace destination. Unsafe archive entries, corrupt streams, integrity failures, and existing destinations fail without promoting a workspace.

The controller wires the prepare helper before the build and the publish helper after it. Workspace preparation is not a merge of mutable fan-in worktrees. See [Kubernetes execution](../backend/docs/kubernetes-execution.md) for supported inputs and the separate cache and artifact gates.

## Publish Transport

`coyote-worker workspace publish` exchanges its projected identity for a separate `publish` capability, creates the same canonical archive used by workspace revisions, and uploads only archive bytes with its execution-job ID and Pod UID. The server derives the revision ID, build, node, and attempt from the authoritative execution job. It validates the upload by safely restoring it into server staging, writes the canonical archive through the immutable revision store, then calls `MarkPublishedIfClaimed`.

`COYOTE_WORKSPACE_HELPER_MAX_UPLOAD_SIZE_MB` bounds a workspace publication archive to 1024 MiB by default. The upload uses this dedicated limit rather than the ordinary JSON request-body limit.

The helper does not receive database, revision-store, or SCM credentials and does not finalize the execution. A stale upload can leave unreferenced immutable bytes; a successful upload is not authoritative publication or proof of cleanup. Workspace finalization checks execution ownership. Cache saves have a separate cache-publish claim; do not infer identical fencing or exactly-once effects from workspace recovery.
