-- +goose Up
CREATE TABLE execution_workload_bindings (
    execution_job_id uuid PRIMARY KEY REFERENCES build_jobs(id) ON DELETE CASCADE,
    namespace text NOT NULL CHECK (namespace <> ''),
    job_uid text NOT NULL CHECK (job_uid <> ''),
    pod_uid text NOT NULL CHECK (pod_uid <> ''),
    UNIQUE (namespace, pod_uid)
);

-- +goose Down
DROP TABLE execution_workload_bindings;
