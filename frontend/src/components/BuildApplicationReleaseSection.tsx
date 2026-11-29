import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { APIError, getBuildApplicationRelease } from "../api";
import { useAuth } from "../auth-context";
import type { ApplicationRelease } from "../types/applicationRelease";
import type { Build } from "../types/build";
import { FAST_POLL_INTERVAL } from "../utils/build";

type ReleaseBuild = Pick<Build, "id" | "status">;

export function BuildApplicationReleaseSection({
  build,
}: {
  build: ReleaseBuild;
}) {
  const [open, setOpen] = useState(false);
  return (
    <details
      className="application-release"
      onToggle={(event) => setOpen(event.currentTarget.open)}
    >
      <summary>Application release</summary>
      <AuthorizedRelease build={build} open={open} />
    </details>
  );
}

function AuthorizedRelease({
  build,
  open,
}: {
  build: ReleaseBuild;
  open: boolean;
}) {
  const { currentUser, authMode, authStatus } = useAuth();
  if (authStatus !== "authenticated" || !currentUser || !authMode) {
    if (!open) return null;
    return (
      <p role="status">
        {authStatus === "loading"
          ? "Checking access…"
          : "Sign in to view this release."}
      </p>
    );
  }
  return (
    <ReleaseQuery
      build={build}
      userID={currentUser.id}
      mode={authMode}
      open={open}
    />
  );
}

function ReleaseQuery({
  build,
  userID,
  mode,
  open,
}: {
  build: ReleaseBuild;
  userID: string;
  mode: string;
  open: boolean;
}) {
  const preparing = ["pending", "queued", "preparing"].includes(build.status);
  const query = useQuery({
    queryKey: [
      "buildApplicationRelease",
      mode,
      userID,
      open ? build.id : null,
      preparing,
    ],
    enabled: open,
    staleTime: 0,
    queryFn: async ({ signal }) => {
      try {
        return await getBuildApplicationRelease(build.id, signal);
      } catch (error) {
        if (
          error instanceof APIError &&
          (error.status === 401 || error.status === 403 || error.status === 404)
        )
          return error.status;
        throw error;
      }
    },
    gcTime: 0,
    retry: false,
    refetchOnMount: "always",
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    refetchIntervalInBackground: false,
    refetchInterval: ({ state }) => {
      if (state.error) return false;
      if (state.data === 404)
        return preparing && state.dataUpdateCount < 12
          ? FAST_POLL_INTERVAL
          : false;
      return typeof state.data === "object" && state.data.status === "pending"
        ? FAST_POLL_INTERVAL
        : false;
    },
  });
  if (!open) return null;
  if (query.isError)
    return (
      <div role="alert">
        Could not load application release.{" "}
        <button type="button" onClick={() => void query.refetch()}>
          Retry
        </button>
      </div>
    );
  if (!query.isFetchedAfterMount || !query.data)
    return <p role="status">Loading application release…</p>;
  if (query.data === 401)
    return <p role="alert">Sign in to view this release.</p>;
  if (query.data === 403)
    return <p role="alert">You do not have permission to view this release.</p>;
  if (query.data === 404)
    return <p>No application release available for this build.</p>;
  return <ReleaseContents release={query.data} />;
}

function ReleaseContents({ release }: { release: ApplicationRelease }) {
  const published = release.outputs.filter(
    (output) => output.status === "published",
  ).length;
  return (
    <div className="application-release-body">
      <dl>
        <dt>Application version</dt>
        <dd>{release.application_version}</dd>
        <dt>Release status</dt>
        <dd>
          {release.status}
          {release.status === "complete" && (
            <p>
              All declared outputs are durable. Release completion does not
              indicate deployment status.
            </p>
          )}
        </dd>
        <dt>Release ID</dt>
        <dd>
          <code>{release.id}</code>
        </dd>
      </dl>
      {release.failure_reason && <p>{release.failure_reason}</p>}
      <h4>Declared outputs</h4>
      <p>
        {published} of {release.outputs.length} published
      </p>
      <ul>
        {release.outputs.map((output) => (
          <li key={output.id}>
            <strong>{output.name}</strong> · {output.kind} · {output.status}
            {output.target_image_reference && (
              <div>
                Image target: <code>{output.target_image_reference}</code>
              </div>
            )}
            {output.immutable_reference && (
              <div>
                Immutable reference: <code>{output.immutable_reference}</code>
              </div>
            )}
            {output.status === "pending" &&
              !output.immutable_reference &&
              !output.artifact_id && <div>Publication not yet recorded</div>}
            {output.failure_reason && <div>{output.failure_reason}</div>}
            {output.artifact_id && (
              <Link to={`/artifacts/${encodeURIComponent(output.artifact_id)}`}>
                Open artifact
              </Link>
            )}
          </li>
        ))}
      </ul>
    </div>
  );
}
