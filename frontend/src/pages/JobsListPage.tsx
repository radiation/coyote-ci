import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { listJobs, listProjects } from "../api";
import { RunJobAction } from "../components/RunJobAction";
import { StatusBadge } from "../components/StatusBadge";
import { formatTime } from "../utils/time";

export function JobsListPage() {
  const {
    data: jobs,
    isLoading,
    error,
    dataUpdatedAt,
  } = useQuery({
    queryKey: ["jobs"],
    queryFn: listJobs,
  });

  const { data: projects = [] } = useQuery({
    queryKey: ["projects"],
    queryFn: listProjects,
  });

  const projectNames = new Map(
    projects.map((project) => [project.id, project.name]),
  );

  return (
    <div className="ci-workspace">
      <div className="page-header-row">
        <div>
          <h2>Jobs</h2>
          <p className="subtle-text">
            Last updated:{" "}
            {dataUpdatedAt > 0
              ? formatTime(new Date(dataUpdatedAt).toISOString())
              : "—"}
          </p>
        </div>
        <Link className="action-link" to="/jobs/new">
          Create Job
        </Link>
      </div>

      {isLoading && <p>Loading jobs…</p>}
      {error && (
        <p className="error-text">Failed to load jobs: {String(error)}</p>
      )}

      {!isLoading && !error && jobs && jobs.length === 0 && (
        <div className="empty-state">
          <p className="empty">No jobs yet.</p>
          <p className="subtle-text">
            Create a job to store reusable pipeline configuration and run it on
            demand.
          </p>
        </div>
      )}

      {jobs && jobs.length > 0 && (
        <ul className="activity-list" aria-label="Jobs">
          {jobs.map((job) => (
            <li className="activity-list-item project-job-row" key={job.id}>
              <div className="job-identity">
                <Link to={`/jobs/${job.id}`}>{job.name}</Link>
                <Link to={`/projects/${job.project_id}`}>
                  {projectNames.get(job.project_id) ?? job.project_id}
                </Link>
                <details>
                  <summary aria-label={`Details for ${job.name}`}>
                    Details
                  </summary>
                  <dl className="job-metadata">
                    <dt>Priority</dt>
                    <dd>{job.priority}</dd>
                    <dt>Repository</dt>
                    <dd>{job.repository_url}</dd>
                    <dt>Default Ref</dt>
                    <dd>{job.default_ref}</dd>
                    <dt>State</dt>
                    <dd>{job.enabled ? "Enabled" : "Disabled"}</dd>
                    <dt>Push Trigger</dt>
                    <dd>
                      {job.push_enabled
                        ? job.push_branch
                          ? `On ${job.push_branch}`
                          : "Any branch"
                        : "Off"}
                    </dd>
                    <dt>Updated</dt>
                    <dd>{formatTime(job.updated_at)}</dd>
                  </dl>
                </details>
              </div>
              <div>
                {job.latest_build ? (
                  <div>
                    <Link to={`/builds/${job.latest_build.id}`}>
                      <StatusBadge status={job.latest_build.status} />
                    </Link>
                    <div className="subtle-text">
                      #{job.latest_build.build_number} ·{" "}
                      {formatTime(job.latest_build.created_at)}
                    </div>
                  </div>
                ) : (
                  <span className="subtle-text">No builds yet</span>
                )}
              </div>
              <div className="table-actions">
                <Link to={`/jobs/${job.id}`}>Open</Link>
                <RunJobAction jobID={job.id} jobName={job.name} />
              </div>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
