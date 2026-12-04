# Production architecture and recovery

Choose [Kubernetes](../helm/README.md) when execution capacity needs to grow independently of the web application. Choose [single-host Compose](single-host-compose.md) for a smaller installation on a dedicated trusted Docker host. Start with **one API server** in either case. A second worker adds execution capacity; it does not make the database or API highly available.

```mermaid
flowchart TB
  subgraph clients[Clients]
    users[Browser / CLI / automation]
    agent[Scoped MCP client]
  end
  edge[Operator TLS ingress / trusted proxy]
  subgraph app[Coyote private application boundary]
    subgraph control[Control plane]
      web[Frontend] --> api[One API server]
      mcp[Optional private MCP]
    end
    subgraph execution[Execution plane: independently scalable]
      w1[Worker controller A] --> j1[Execution Job A]
      w2[Worker controller B] --> j2[Execution Job B]
      j1 --- h[Trusted Job helpers]
      j2 --- h
    end
  end
  subgraph state[Operator-provisioned storage: private endpoints or persistent volumes]
    db[(PostgreSQL: execution ownership and metadata)]
    blobs[(Essential: artifacts and published revisions)]
    cache[(Reconstructable: cache archives)]
  end
  h <-->|Workspace, artifact and cache transfers| api
  users --> edge --> web
  agent --> mcp --> db
  api --> db
  api --> blobs
  api --> cache
  w1 <-->|claim / renew| db
  w2 <-->|claim / renew| db
  deps[External: IdP, SCM, registry, cluster or host daemon]
  execution -.- deps
```

The frontend serves the UI and proxies API/auth requests; ingress can also route those paths directly to the API. MCP is a separate private, authenticated access path. PostgreSQL persists builds, dependencies, logs, claims, leases and blob references. It owns the execution decision, not the worker or the Kubernetes Job. Kubernetes workers create Jobs; trusted helpers transfer workspace, artifact and cache bytes through the internal API. The untrusted build container gets a disposable workspace, not helper credentials or the server PVC. Docker workers instead use the configured stores and host daemon directly. The diagram groups logical roles, not machines or failure domains.

## Scaling execution

`worker.replicas` sets controller count; `worker.maxInFlightJobs` sets each controller's active-work limit (both default to one with workers enabled). Two slots may hold two **pending** Jobs. They do not guarantee simultaneous execution, change a Job's parallelism, or provision nodes. Docker uses additional worker processes, not the Kubernetes slot setting. Keep filesystem visibility and daemon workspace paths consistent; the supported Compose guide is single-host.

PostgreSQL claims eligible queued work or expired claims using row locks and `SKIP LOCKED`. Dependencies must succeed first. Among eligible jobs, higher build priority wins, then older queue time and stable tie-breakers. Running work is not preempted. Parallel siblings have a barrier before downstream work; additional workers cannot make a blocked dependency runnable. Backlog grows when eligible work exceeds slots or infrastructure capacity.

Helm's worker resources, node selector, affinity and tolerations apply to **controller Pods**. There are no operator-selectable execution resource profiles. Each build container requests and limits **2 CPU and 4 GiB memory**, with 3 GiB requested and 8 GiB limited ephemeral storage. Helpers request additional ephemeral storage. Budget for concurrent Pods *and* other workloads, quotas, image pulls, DB connections per process, cache/blob throughput and API transfers. Cross-worker cache hits require accessible shared snapshots; a warm local worktree is not shared state.

## What survives a failure?

| Scenario | Recovery and evidence boundary |
| --- | --- |
| API/frontend restart | Durable records and bytes survive with their DB and store. Restarts and historical artifact retrieval have been exercised; active requests can fail. Frontend replicas are configurable, not an end-to-end availability guarantee. |
| More API servers | Filesystem mode supports one Helm-managed server, `Recreate`, or zero during maintenance. GCS permits other replica settings; it does not certify multi-server correctness. Cookies need the same signing secret; release, artifact-trigger, notification and SCM recovery work starts per process. Concurrent scheduling/delivery and upgrades need separate validation. |
| Worker stops | Heartbeats stop. The chart sets a 45-second step lease; Kubernetes renews pending/running work during reconciliation; synchronous workers renew around one-third of the lease with jitter. Expired work can be reclaimed. Repository tests cover token-guarded rejection of stale completion and renewal. Docker work may repeat external effects. |
| Kubernetes controller stops | Published `0.0.34` adopted the surviving Job but denied publication after reclaim: the build failed with logs and no artifact. The schema-63 candidate recovered two registered sibling Pods without restarts: both revisions published and both artifact downloads matched the expected bytes. One helper finished during the lease gap and retried after reclaim. This applies only after initial authenticated registration and only to the same Job and Pod UIDs. It does not recover lost worktrees or guarantee exactly-once effects. See [Kubernetes execution](../../backend/docs/kubernetes-execution.md). |
| Local worktree disappears | A Docker recovery exercise removed the prior worktree and recreated the worker; the successor recovered the published predecessor bytes. Unpublished writes are not checkpoints. See [backend-specific restore limits](../../backend/docs/workspace-revisions.md#runtime-restore). |
| Database or blob store unavailable | Claims, renewals and completion depend on PostgreSQL; an external Job may continue during DB loss. Blob failures can block publish, restore or download even when DB readiness is green. Availability and recovery time depend on the operator's infrastructure. |
| MCP or cache unavailable | Loss of MCP removes its client access path, not the execution plane. MCP failover is not certified. Cache loss should cause cold builds; a green build alone does not prove cache writes succeeded. |

For backup, identity, upgrades and outage checks see [production operations](operations.md). Neither topology promises exactly-once side effects, zero data loss, cross-region failover or uninterrupted upgrades.
