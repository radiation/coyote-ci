# From build output to release

Open the [Proof build](../getting-started.md), find `proof.txt` in **Artifacts**, and choose **Download** for those exact bytes. **Open artifact** shows the concrete output; **Repository view** takes you to its logical package. For another build's output, start at **Artifacts** in the main navigation and check the producing build and source revision before downloading.

## Keep a version; move a channel

Repeated runs of a saved job can publish different instances at the same logical path. For a saved job, the job and logical path identify the package. Use **Assign version** on an instance to give that output an immutable version: the version cannot later identify another file. A package channel, by contrast, can point to today's tested instance and move to a newer one later. Use an immutable version when reproducibility matters and a channel when consumers should follow a moving choice.

Declared artifacts can inherit the build's resolved application version; an artifact-local template overrides it and inheritance can be disabled. Assigning a version does not implicitly move a channel. See the [artifact model](../../backend/docs/artifact-model.md) for identity and compatibility details.

## Start a consumer when an artifact is published

Configure an enabled consumer job in the **same project** to match the producer job and exact logical artifact path, such as `proof.txt`. Run the producer, open its build and inspect the trigger delivery and downstream build. The match is recorded on metadata publication, not on blob upload or channel movement. Delivery waits for a terminal producer, which can include failure or cancellation; inspect the producer result rather than assuming success. Self-triggers, trigger chains and backfill of earlier publications are excluded.

## Coordinate several outputs

For an application with a package and a container image, configure an application version and declare the expected named artifacts and `image_build` steps in `pipeline.release`. Use the [application release example](../../backend/docs/application-releases.md) for declaration placement. Inspect **Application release** on the build: completion means all declared versioned artifacts and image digests are durable, not merely that one step succeeded.

| Which pointer? | What it selects |
| --- | --- |
| Package channel | A concrete artifact instance within one package. |
| Application-release channel | A complete coordinated output set within a job-backed application stream. `latest` can advance on completion when configured; `stable` is a deliberate promotion. |
| Coyote product release manifest | Coyote's own distribution, including component images, CLI and chart. Application completion does not publish this manifest or advance a product channel. See [Coyote software releases](../releases.md). |
