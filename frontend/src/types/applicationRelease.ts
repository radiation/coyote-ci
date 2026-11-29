export interface ApplicationReleaseOutput {
  id: string;
  kind: "artifact" | "image";
  key: string;
  name: string;
  status: "pending" | "published" | "failed";
  target_image_reference?: string;
  immutable_reference?: string;
  failure_reason?: string;
  artifact_id?: string;
  execution_job_id?: string;
}

export interface ApplicationRelease {
  id: string;
  build_id: string;
  project_id: string;
  job_id?: string;
  application_version: string;
  status: "pending" | "complete" | "failed";
  auto_channel?: string;
  failure_reason?: string;
  outputs: ApplicationReleaseOutput[];
}
