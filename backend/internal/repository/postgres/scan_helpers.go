package postgres

import (
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/radiation/coyote-ci/backend/internal/domain"
)

type rowScanner interface {
	Scan(dest ...any) error
}

// buildColumns is the canonical column list for build SELECT/RETURNING clauses (full detail).
const buildColumns = `id, build_number, project_id, job_id, priority, status, created_at, queued_at, started_at, finished_at, current_step_index, attempt_number, rerun_of_build_id, rerun_from_step_index, error_message, application_version, registered_repository_id, scm_connection_id, provider_repository_id, pipeline_config_yaml, pipeline_name, pipeline_source, pipeline_path, repo_url, ref, commit_sha, source_author_name, source_author_email, source_committer_name, source_committer_email, trigger_kind, scm_provider, event_type, trigger_repository_owner, trigger_repository_name, trigger_repository_url, trigger_raw_ref, trigger_ref, trigger_ref_type, trigger_ref_name, trigger_deleted, trigger_commit_sha, trigger_delivery_id, trigger_actor, trigger_producer_project_id, trigger_producer_job_id, trigger_producer_build_id, trigger_artifact_id, trigger_artifact_path, trigger_artifact_name, trigger_artifact_size_bytes, trigger_artifact_checksum_sha256, requested_image_ref, resolved_image_ref, image_source_kind, managed_image_id, managed_image_version_id, pull_request_number, pull_request_action, pull_request_url, pull_request_base_ref, pull_request_base_sha, pull_request_head_ref, pull_request_head_sha, pull_request_source_mode`

// buildListColumns is a minimal column list used for list queries (omits large pipeline YAML).
const buildListColumns = `id, build_number, project_id, job_id, priority, status, created_at, queued_at, started_at, finished_at, current_step_index, attempt_number, rerun_of_build_id, rerun_from_step_index, error_message, application_version, pipeline_name, pipeline_source, pipeline_path, repo_url, ref, commit_sha, source_author_name, source_author_email, source_committer_name, source_committer_email, trigger_kind, scm_provider, event_type, trigger_repository_owner, trigger_repository_name, trigger_repository_url, trigger_raw_ref, trigger_ref, trigger_ref_type, trigger_ref_name, trigger_deleted, trigger_commit_sha, trigger_delivery_id, trigger_actor, trigger_producer_project_id, trigger_producer_job_id, trigger_producer_build_id, trigger_artifact_id, trigger_artifact_path, trigger_artifact_name, trigger_artifact_size_bytes, trigger_artifact_checksum_sha256, requested_image_ref, resolved_image_ref, image_source_kind, managed_image_id, managed_image_version_id, pull_request_number, pull_request_action, pull_request_url, pull_request_base_ref, pull_request_base_sha, pull_request_head_ref, pull_request_head_sha, pull_request_source_mode`

var queueEntryColumns = qualifyColumns("b", buildListColumns) + `, p.name, p.slug, j.name, running_job.claimed_by, running_job.claim_expires_at`

const executionJobColumns = `id, build_id, step_id, node_id, group_name, depends_on_node_ids, name, step_index, attempt_number, retry_of_job_id, lineage_root_job_id, status, queue_name, image, working_dir, command_json, env_json, timeout_seconds, pipeline_file_path, context_dir, source_repo_url, source_commit_sha, source_ref_name, source_archive_uri, source_archive_digest, spec_version, spec_digest, resolved_spec_json, claim_token, claimed_by, claim_expires_at, created_at, started_at, finished_at, error_message, failure_kind, exit_code, output_refs_json`

var executionJobColumnsQualifiedWithJ = qualifyColumns("j", executionJobColumns)

func qualifyColumns(alias string, columns string) string {
	parts := strings.Split(columns, ",")
	qualified := make([]string, 0, len(parts))
	for _, part := range parts {
		name := strings.TrimSpace(part)
		if name == "" {
			continue
		}
		qualified = append(qualified, alias+"."+name)
	}
	return strings.Join(qualified, ", ")
}

func scanBuildList(scanner rowScanner, extra ...any) (domain.Build, error) {
	var build domain.Build
	var nf buildNullFields

	columns := []any{
		&build.ID,
		&build.BuildNumber,
		&build.ProjectID,
		&nf.jobID,
		&build.Priority,
		&nf.status,
		&build.CreatedAt,
		&nf.queuedAt,
		&nf.startedAt,
		&nf.finishedAt,
		&build.CurrentStepIndex,
		&build.AttemptNumber,
		&nf.rerunOfBuildID,
		&nf.rerunFromStepIdx,
		&nf.errorMessage,
		&nf.applicationVersion,
		&nf.pipelineName,
		&nf.pipelineSource,
		&nf.pipelinePath,
		&nf.repoURL,
		&nf.ref,
		&nf.commitSHA,
		&nf.sourceAuthorName,
		&nf.sourceAuthorEmail,
		&nf.sourceCommitterName,
		&nf.sourceCommitterEmail,
		&nf.triggerKind,
		&nf.scmProvider,
		&nf.eventType,
		&nf.triggerRepositoryOwner,
		&nf.triggerRepositoryName,
		&nf.triggerRepositoryURL,
		&nf.triggerRawRef,
		&nf.triggerRef,
		&nf.triggerRefType,
		&nf.triggerRefName,
		&nf.triggerDeleted,
		&nf.triggerCommitSHA,
		&nf.triggerDeliveryID,
		&nf.triggerActor,
		&nf.triggerProducerProjectID,
		&nf.triggerProducerJobID,
		&nf.triggerProducerBuildID,
		&nf.triggerArtifactID,
		&nf.triggerArtifactPath,
		&nf.triggerArtifactName,
		&nf.triggerArtifactSizeBytes,
		&nf.triggerArtifactChecksumSHA256,
		&nf.requestedImageRef,
		&nf.resolvedImageRef,
		&nf.imageSourceKind,
		&nf.managedImageID,
		&nf.managedImageVersionID,
		&nf.pullRequestNumber,
		&nf.pullRequestAction,
		&nf.pullRequestURL,
		&nf.pullRequestBaseRef,
		&nf.pullRequestBaseSHA,
		&nf.pullRequestHeadRef,
		&nf.pullRequestHeadSHA,
		&nf.pullRequestSourceMode,
	}
	err := scanner.Scan(append(columns, extra...)...)
	if err != nil {
		return domain.Build{}, err
	}

	nf.applyTo(&build)
	return build, nil
}

func scanBuild(scanner rowScanner) (domain.Build, error) {
	var build domain.Build
	var nf buildNullFields

	err := scanner.Scan(
		&build.ID,
		&build.BuildNumber,
		&build.ProjectID,
		&nf.jobID,
		&build.Priority,
		&nf.status,
		&build.CreatedAt,
		&nf.queuedAt,
		&nf.startedAt,
		&nf.finishedAt,
		&build.CurrentStepIndex,
		&build.AttemptNumber,
		&nf.rerunOfBuildID,
		&nf.rerunFromStepIdx,
		&nf.errorMessage,
		&nf.applicationVersion,
		&nf.registeredRepositoryID,
		&nf.scmConnectionID,
		&nf.providerRepositoryID,
		&nf.pipelineConfigYAML,
		&nf.pipelineName,
		&nf.pipelineSource,
		&nf.pipelinePath,
		&nf.repoURL,
		&nf.ref,
		&nf.commitSHA,
		&nf.sourceAuthorName,
		&nf.sourceAuthorEmail,
		&nf.sourceCommitterName,
		&nf.sourceCommitterEmail,
		&nf.triggerKind,
		&nf.scmProvider,
		&nf.eventType,
		&nf.triggerRepositoryOwner,
		&nf.triggerRepositoryName,
		&nf.triggerRepositoryURL,
		&nf.triggerRawRef,
		&nf.triggerRef,
		&nf.triggerRefType,
		&nf.triggerRefName,
		&nf.triggerDeleted,
		&nf.triggerCommitSHA,
		&nf.triggerDeliveryID,
		&nf.triggerActor,
		&nf.triggerProducerProjectID,
		&nf.triggerProducerJobID,
		&nf.triggerProducerBuildID,
		&nf.triggerArtifactID,
		&nf.triggerArtifactPath,
		&nf.triggerArtifactName,
		&nf.triggerArtifactSizeBytes,
		&nf.triggerArtifactChecksumSHA256,
		&nf.requestedImageRef,
		&nf.resolvedImageRef,
		&nf.imageSourceKind,
		&nf.managedImageID,
		&nf.managedImageVersionID,
		&nf.pullRequestNumber,
		&nf.pullRequestAction,
		&nf.pullRequestURL,
		&nf.pullRequestBaseRef,
		&nf.pullRequestBaseSHA,
		&nf.pullRequestHeadRef,
		&nf.pullRequestHeadSHA,
		&nf.pullRequestSourceMode,
	)
	if err != nil {
		return domain.Build{}, err
	}

	nf.applyTo(&build)
	return build, nil
}

// buildNullFields holds nullable intermediate values used when scanning build
// rows. The applyTo method maps them onto a domain.Build, eliminating duplicate
// null-handling code between scanBuild and scanBuildList.
type buildNullFields struct {
	status                        string
	jobID                         sql.NullString
	queuedAt                      sql.NullTime
	startedAt                     sql.NullTime
	finishedAt                    sql.NullTime
	rerunOfBuildID                sql.NullString
	rerunFromStepIdx              sql.NullInt64
	errorMessage                  sql.NullString
	applicationVersion            sql.NullString
	registeredRepositoryID        sql.NullString
	scmConnectionID               sql.NullString
	providerRepositoryID          sql.NullString
	pipelineConfigYAML            sql.NullString
	pipelineName                  sql.NullString
	pipelineSource                sql.NullString
	pipelinePath                  sql.NullString
	repoURL                       sql.NullString
	ref                           sql.NullString
	commitSHA                     sql.NullString
	sourceAuthorName              sql.NullString
	sourceAuthorEmail             sql.NullString
	sourceCommitterName           sql.NullString
	sourceCommitterEmail          sql.NullString
	triggerKind                   sql.NullString
	scmProvider                   sql.NullString
	eventType                     sql.NullString
	triggerRepositoryOwner        sql.NullString
	triggerRepositoryName         sql.NullString
	triggerRepositoryURL          sql.NullString
	triggerRawRef                 sql.NullString
	triggerRef                    sql.NullString
	triggerRefType                sql.NullString
	triggerRefName                sql.NullString
	triggerDeleted                sql.NullBool
	triggerCommitSHA              sql.NullString
	triggerDeliveryID             sql.NullString
	triggerActor                  sql.NullString
	triggerProducerProjectID      sql.NullString
	triggerProducerJobID          sql.NullString
	triggerProducerBuildID        sql.NullString
	triggerArtifactID             sql.NullString
	triggerArtifactPath           sql.NullString
	triggerArtifactName           sql.NullString
	triggerArtifactSizeBytes      sql.NullInt64
	triggerArtifactChecksumSHA256 sql.NullString
	requestedImageRef             sql.NullString
	resolvedImageRef              sql.NullString
	imageSourceKind               sql.NullString
	managedImageID                sql.NullString
	managedImageVersionID         sql.NullString
	pullRequestNumber             sql.NullInt64
	pullRequestAction             sql.NullString
	pullRequestURL                sql.NullString
	pullRequestBaseRef            sql.NullString
	pullRequestBaseSHA            sql.NullString
	pullRequestHeadRef            sql.NullString
	pullRequestHeadSHA            sql.NullString
	pullRequestSourceMode         sql.NullString
}

func (nf *buildNullFields) applyTo(build *domain.Build) {
	build.Status = domain.BuildStatus(nf.status)
	build.Priority = domain.NormalizePriority(build.Priority)
	if nf.jobID.Valid {
		v := nf.jobID.String
		build.JobID = &v
	}
	if nf.queuedAt.Valid {
		v := nf.queuedAt.Time
		build.QueuedAt = &v
	}
	if nf.startedAt.Valid {
		v := nf.startedAt.Time
		build.StartedAt = &v
	}
	if nf.finishedAt.Valid {
		v := nf.finishedAt.Time
		build.FinishedAt = &v
	}
	if build.AttemptNumber <= 0 {
		build.AttemptNumber = 1
	}
	if nf.rerunOfBuildID.Valid {
		v := nf.rerunOfBuildID.String
		build.RerunOfBuildID = &v
	}
	if nf.rerunFromStepIdx.Valid {
		v := int(nf.rerunFromStepIdx.Int64)
		build.RerunFromStepIdx = &v
	}
	if nf.errorMessage.Valid {
		v := nf.errorMessage.String
		build.ErrorMessage = &v
	}
	if nf.applicationVersion.Valid {
		v := nf.applicationVersion.String
		build.ApplicationVersion = &v
	}
	if nf.registeredRepositoryID.Valid {
		value := nf.registeredRepositoryID.String
		build.RegisteredRepositoryID = &value
	}
	if nf.scmConnectionID.Valid {
		value := nf.scmConnectionID.String
		build.SCMConnectionID = &value
	}
	if nf.providerRepositoryID.Valid {
		value := nf.providerRepositoryID.String
		build.ProviderRepositoryID = &value
	}
	if nf.pipelineConfigYAML.Valid {
		v := nf.pipelineConfigYAML.String
		build.PipelineConfigYAML = &v
	}
	if nf.pipelineName.Valid {
		v := nf.pipelineName.String
		build.PipelineName = &v
	}
	if nf.pipelineSource.Valid {
		v := nf.pipelineSource.String
		build.PipelineSource = &v
	}
	if nf.pipelinePath.Valid {
		v := nf.pipelinePath.String
		build.PipelinePath = &v
	}
	if nf.repoURL.Valid {
		v := nf.repoURL.String
		build.RepoURL = &v
	}
	if nf.ref.Valid {
		v := nf.ref.String
		build.Ref = &v
	}
	if nf.commitSHA.Valid {
		v := nf.commitSHA.String
		build.CommitSHA = &v
	}
	if nf.sourceAuthorName.Valid {
		v := nf.sourceAuthorName.String
		build.SourceAuthorName = &v
	}
	if nf.sourceAuthorEmail.Valid {
		v := nf.sourceAuthorEmail.String
		build.SourceAuthorEmail = &v
	}
	if nf.sourceCommitterName.Valid {
		v := nf.sourceCommitterName.String
		build.SourceCommitterName = &v
	}
	if nf.sourceCommitterEmail.Valid {
		v := nf.sourceCommitterEmail.String
		build.SourceCommitterEmail = &v
	}
	if nf.triggerKind.Valid {
		build.Trigger.Kind = domain.BuildTriggerKind(nf.triggerKind.String)
	}
	if nf.scmProvider.Valid {
		v := nf.scmProvider.String
		build.Trigger.SCMProvider = &v
	}
	if nf.eventType.Valid {
		v := nf.eventType.String
		build.Trigger.EventType = &v
	}
	if nf.triggerRepositoryOwner.Valid {
		v := nf.triggerRepositoryOwner.String
		build.Trigger.RepositoryOwner = &v
	}
	if nf.triggerRepositoryName.Valid {
		v := nf.triggerRepositoryName.String
		build.Trigger.RepositoryName = &v
	}
	if nf.triggerRepositoryURL.Valid {
		v := nf.triggerRepositoryURL.String
		build.Trigger.RepositoryURL = &v
	}
	if nf.triggerRawRef.Valid {
		v := nf.triggerRawRef.String
		build.Trigger.RawRef = &v
	}
	if nf.triggerRef.Valid {
		v := nf.triggerRef.String
		build.Trigger.Ref = &v
	}
	if nf.triggerRefType.Valid {
		v := nf.triggerRefType.String
		build.Trigger.RefType = &v
	}
	if nf.triggerRefName.Valid {
		v := nf.triggerRefName.String
		build.Trigger.RefName = &v
	}
	if nf.triggerDeleted.Valid {
		v := nf.triggerDeleted.Bool
		build.Trigger.Deleted = &v
	}
	if nf.triggerCommitSHA.Valid {
		v := nf.triggerCommitSHA.String
		build.Trigger.CommitSHA = &v
	}
	if nf.triggerDeliveryID.Valid {
		v := nf.triggerDeliveryID.String
		build.Trigger.DeliveryID = &v
	}
	if nf.triggerActor.Valid {
		v := nf.triggerActor.String
		build.Trigger.Actor = &v
	}
	if nf.triggerProducerProjectID.Valid {
		v := nf.triggerProducerProjectID.String
		build.Trigger.ProducerProjectID = &v
	}
	if nf.triggerProducerJobID.Valid {
		v := nf.triggerProducerJobID.String
		build.Trigger.ProducerJobID = &v
	}
	if nf.triggerProducerBuildID.Valid {
		v := nf.triggerProducerBuildID.String
		build.Trigger.ProducerBuildID = &v
	}
	if nf.triggerArtifactID.Valid {
		v := nf.triggerArtifactID.String
		build.Trigger.ArtifactID = &v
	}
	if nf.triggerArtifactPath.Valid {
		v := nf.triggerArtifactPath.String
		build.Trigger.ArtifactPath = &v
	}
	if nf.triggerArtifactName.Valid {
		v := nf.triggerArtifactName.String
		build.Trigger.ArtifactName = &v
	}
	if nf.triggerArtifactSizeBytes.Valid {
		v := nf.triggerArtifactSizeBytes.Int64
		build.Trigger.ArtifactSizeBytes = &v
	}
	if nf.triggerArtifactChecksumSHA256.Valid {
		v := nf.triggerArtifactChecksumSHA256.String
		build.Trigger.ArtifactChecksumSHA256 = &v
	}
	if nf.requestedImageRef.Valid {
		v := nf.requestedImageRef.String
		build.RequestedImageRef = &v
	}
	if nf.resolvedImageRef.Valid {
		v := nf.resolvedImageRef.String
		build.ResolvedImageRef = &v
	}
	if nf.imageSourceKind.Valid {
		build.ImageSourceKind = domain.ImageSourceKind(nf.imageSourceKind.String)
	}
	if build.ImageSourceKind == "" {
		build.ImageSourceKind = domain.ImageSourceKindExternal
	}
	if nf.managedImageID.Valid {
		v := nf.managedImageID.String
		build.ManagedImageID = &v
	}
	if nf.managedImageVersionID.Valid {
		v := nf.managedImageVersionID.String
		build.ManagedImageVersionID = &v
	}
	if nf.pullRequestNumber.Valid {
		build.Trigger.PullRequest = &domain.PullRequestSnapshot{
			Number:     nf.pullRequestNumber.Int64,
			Action:     nf.pullRequestAction.String,
			URL:        nf.pullRequestURL.String,
			BaseRef:    nf.pullRequestBaseRef.String,
			BaseSHA:    nf.pullRequestBaseSHA.String,
			HeadRef:    nf.pullRequestHeadRef.String,
			HeadSHA:    nf.pullRequestHeadSHA.String,
			SourceMode: domain.PullRequestSourceMode(nf.pullRequestSourceMode.String),
		}
	}
	build.Source = domain.NewSourceSpec(readOptionalString(build.RepoURL), readOptionalString(build.Ref), readOptionalString(build.CommitSHA))
	*build = domain.NormalizeBuildMetadata(*build)
}

func scanQueueEntry(scanner rowScanner) (domain.QueueEntry, error) {
	var entry domain.QueueEntry
	var nf buildNullFields
	var projectName sql.NullString
	var projectSlug sql.NullString
	var jobName sql.NullString
	var workerID sql.NullString
	var leaseExpiresAt sql.NullTime

	err := scanner.Scan(
		&entry.Build.ID,
		&entry.Build.BuildNumber,
		&entry.Build.ProjectID,
		&nf.jobID,
		&entry.Build.Priority,
		&nf.status,
		&entry.Build.CreatedAt,
		&nf.queuedAt,
		&nf.startedAt,
		&nf.finishedAt,
		&entry.Build.CurrentStepIndex,
		&entry.Build.AttemptNumber,
		&nf.rerunOfBuildID,
		&nf.rerunFromStepIdx,
		&nf.errorMessage,
		&nf.applicationVersion,
		&nf.pipelineName,
		&nf.pipelineSource,
		&nf.pipelinePath,
		&nf.repoURL,
		&nf.ref,
		&nf.commitSHA,
		&nf.sourceAuthorName,
		&nf.sourceAuthorEmail,
		&nf.sourceCommitterName,
		&nf.sourceCommitterEmail,
		&nf.triggerKind,
		&nf.scmProvider,
		&nf.eventType,
		&nf.triggerRepositoryOwner,
		&nf.triggerRepositoryName,
		&nf.triggerRepositoryURL,
		&nf.triggerRawRef,
		&nf.triggerRef,
		&nf.triggerRefType,
		&nf.triggerRefName,
		&nf.triggerDeleted,
		&nf.triggerCommitSHA,
		&nf.triggerDeliveryID,
		&nf.triggerActor,
		&nf.triggerProducerProjectID,
		&nf.triggerProducerJobID,
		&nf.triggerProducerBuildID,
		&nf.triggerArtifactID,
		&nf.triggerArtifactPath,
		&nf.triggerArtifactName,
		&nf.triggerArtifactSizeBytes,
		&nf.triggerArtifactChecksumSHA256,
		&nf.requestedImageRef,
		&nf.resolvedImageRef,
		&nf.imageSourceKind,
		&nf.managedImageID,
		&nf.managedImageVersionID,
		&nf.pullRequestNumber,
		&nf.pullRequestAction,
		&nf.pullRequestURL,
		&nf.pullRequestBaseRef,
		&nf.pullRequestBaseSHA,
		&nf.pullRequestHeadRef,
		&nf.pullRequestHeadSHA,
		&nf.pullRequestSourceMode,
		&projectName,
		&projectSlug,
		&jobName,
		&workerID,
		&leaseExpiresAt,
	)
	if err != nil {
		return domain.QueueEntry{}, err
	}

	nf.applyTo(&entry.Build)
	if projectName.Valid {
		v := projectName.String
		entry.ProjectName = &v
	}
	if projectSlug.Valid {
		v := projectSlug.String
		entry.ProjectSlug = &v
	}
	if jobName.Valid {
		v := jobName.String
		entry.JobName = &v
	}
	if workerID.Valid {
		v := workerID.String
		entry.WorkerID = &v
	}
	if leaseExpiresAt.Valid {
		v := leaseExpiresAt.Time
		entry.LeaseExpiresAt = &v
	}

	return entry, nil
}

func readOptionalString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func scanStep(scanner rowScanner) (domain.BuildStep, error) {
	var step domain.BuildStep
	var nodeID sql.NullString
	var groupName sql.NullString
	var dependsOnRaw []byte
	var executionKind string
	var remoteImageBuildRaw []byte
	var status string
	var command string
	var argsRaw []byte
	var envRaw []byte
	var workingDir string
	var timeoutSeconds int
	var workerID sql.NullString
	var claimToken sql.NullString
	var claimedAt sql.NullTime
	var leaseExpiresAt sql.NullTime
	var startedAt sql.NullTime
	var finishedAt sql.NullTime
	var exitCode sql.NullInt64
	var stdout sql.NullString
	var stderr sql.NullString
	var errorMessage sql.NullString
	var artifactPathsRaw []byte
	var cacheConfigRaw []byte
	var requestedImageRef sql.NullString
	var resolvedImageRef sql.NullString
	var imageSourceKind sql.NullString
	var managedImageID sql.NullString
	var managedImageVersionID sql.NullString

	err := scanner.Scan(
		&step.ID,
		&step.BuildID,
		&step.StepIndex,
		&nodeID,
		&groupName,
		&dependsOnRaw,
		&step.Name,
		&executionKind,
		&remoteImageBuildRaw,
		&step.Image,
		&command,
		&argsRaw,
		&envRaw,
		&workingDir,
		&timeoutSeconds,
		&status,
		&workerID,
		&claimToken,
		&claimedAt,
		&leaseExpiresAt,
		&startedAt,
		&finishedAt,
		&exitCode,
		&stdout,
		&stderr,
		&errorMessage,
		&artifactPathsRaw,
		&cacheConfigRaw,
		&requestedImageRef,
		&resolvedImageRef,
		&imageSourceKind,
		&managedImageID,
		&managedImageVersionID,
	)
	if err != nil {
		return domain.BuildStep{}, err
	}
	if nodeID.Valid {
		step.NodeID = nodeID.String
	}
	if groupName.Valid {
		v := groupName.String
		step.GroupName = &v
	}
	if len(dependsOnRaw) > 0 {
		if err := json.Unmarshal(dependsOnRaw, &step.DependsOnNodes); err != nil {
			return domain.BuildStep{}, err
		}
	} else {
		step.DependsOnNodes = []string{}
	}

	step.Command = command
	step.ExecutionKind = defaultExecutionKind(domain.ExecutionKind(executionKind))
	if len(remoteImageBuildRaw) > 0 && strings.TrimSpace(string(remoteImageBuildRaw)) != "null" {
		var remoteImageBuild domain.RemoteImageBuildSpec
		if err := json.Unmarshal(remoteImageBuildRaw, &remoteImageBuild); err != nil {
			return domain.BuildStep{}, err
		}
		step.RemoteImageBuild = &remoteImageBuild
	}
	if len(argsRaw) > 0 {
		if err := json.Unmarshal(argsRaw, &step.Args); err != nil {
			return domain.BuildStep{}, err
		}
	} else {
		step.Args = []string{}
	}
	if len(envRaw) > 0 {
		if err := json.Unmarshal(envRaw, &step.Env); err != nil {
			return domain.BuildStep{}, err
		}
	} else {
		step.Env = map[string]string{}
	}
	if len(artifactPathsRaw) > 0 {
		if err := json.Unmarshal(artifactPathsRaw, &step.ArtifactPaths); err != nil {
			return domain.BuildStep{}, err
		}
		if step.ArtifactPaths == nil {
			step.ArtifactPaths = []string{}
		}
	} else {
		step.ArtifactPaths = []string{}
	}
	if len(cacheConfigRaw) > 0 && strings.TrimSpace(string(cacheConfigRaw)) != "null" {
		var cacheConfig domain.StepCacheConfig
		if err := json.Unmarshal(cacheConfigRaw, &cacheConfig); err != nil {
			return domain.BuildStep{}, err
		}
		step.Cache = &cacheConfig
	}
	step.WorkingDir = workingDir
	step.TimeoutSeconds = timeoutSeconds
	step.Status = domain.BuildStepStatus(status)
	if workerID.Valid {
		worker := workerID.String
		step.WorkerID = &worker
	}
	if claimToken.Valid {
		token := claimToken.String
		step.ClaimToken = &token
	}
	if claimedAt.Valid {
		claimed := claimedAt.Time
		step.ClaimedAt = &claimed
	}
	if leaseExpiresAt.Valid {
		lease := leaseExpiresAt.Time
		step.LeaseExpiresAt = &lease
	}
	if startedAt.Valid {
		started := startedAt.Time
		step.StartedAt = &started
	}
	if finishedAt.Valid {
		finished := finishedAt.Time
		step.FinishedAt = &finished
	}
	if exitCode.Valid {
		exit := int(exitCode.Int64)
		step.ExitCode = &exit
	}
	if stdout.Valid {
		stdoutValue := stdout.String
		step.Stdout = &stdoutValue
	}
	if stderr.Valid {
		stderrValue := stderr.String
		step.Stderr = &stderrValue
	}
	if errorMessage.Valid {
		errMsg := errorMessage.String
		step.ErrorMessage = &errMsg
	}
	if requestedImageRef.Valid {
		v := requestedImageRef.String
		step.RequestedImageRef = &v
	}
	if resolvedImageRef.Valid {
		v := resolvedImageRef.String
		step.ResolvedImageRef = &v
	}
	if imageSourceKind.Valid {
		step.ImageSourceKind = domain.ImageSourceKind(imageSourceKind.String)
	}
	if step.ImageSourceKind == "" {
		step.ImageSourceKind = domain.ImageSourceKindExternal
	}
	if managedImageID.Valid {
		v := managedImageID.String
		step.ManagedImageID = &v
	}
	if managedImageVersionID.Valid {
		v := managedImageVersionID.String
		step.ManagedImageVersionID = &v
	}

	return step, nil
}

func scanExecutionJob(scanner rowScanner) (domain.ExecutionJob, error) {
	var job domain.ExecutionJob
	var nodeID sql.NullString
	var groupName sql.NullString
	var dependsOnRaw []byte
	var status string
	var retryOfJobID sql.NullString
	var lineageRootJobID sql.NullString
	var queueName sql.NullString
	var commandRaw []byte
	var envRaw []byte
	var timeoutSeconds sql.NullInt64
	var pipelineFilePath sql.NullString
	var contextDir sql.NullString
	var sourceRepoURL sql.NullString
	var sourceRefName sql.NullString
	var sourceArchiveURI sql.NullString
	var sourceArchiveDigest sql.NullString
	var specDigest sql.NullString
	var claimToken sql.NullString
	var claimedBy sql.NullString
	var claimExpiresAt sql.NullTime
	var startedAt sql.NullTime
	var finishedAt sql.NullTime
	var errorMessage sql.NullString
	var failureKind sql.NullString
	var exitCode sql.NullInt64
	var outputRefsRaw []byte

	err := scanner.Scan(
		&job.ID,
		&job.BuildID,
		&job.StepID,
		&nodeID,
		&groupName,
		&dependsOnRaw,
		&job.Name,
		&job.StepIndex,
		&job.AttemptNumber,
		&retryOfJobID,
		&lineageRootJobID,
		&status,
		&queueName,
		&job.Image,
		&job.WorkingDir,
		&commandRaw,
		&envRaw,
		&timeoutSeconds,
		&pipelineFilePath,
		&contextDir,
		&sourceRepoURL,
		&job.Source.CommitSHA,
		&sourceRefName,
		&sourceArchiveURI,
		&sourceArchiveDigest,
		&job.SpecVersion,
		&specDigest,
		&job.ResolvedSpecJSON,
		&claimToken,
		&claimedBy,
		&claimExpiresAt,
		&job.CreatedAt,
		&startedAt,
		&finishedAt,
		&errorMessage,
		&failureKind,
		&exitCode,
		&outputRefsRaw,
	)
	if err != nil {
		return domain.ExecutionJob{}, err
	}
	if nodeID.Valid {
		job.NodeID = nodeID.String
	}
	if groupName.Valid {
		v := groupName.String
		job.GroupName = &v
	}
	if len(dependsOnRaw) > 0 {
		if err := json.Unmarshal(dependsOnRaw, &job.DependsOnNodeIDs); err != nil {
			return domain.ExecutionJob{}, err
		}
	} else {
		job.DependsOnNodeIDs = []string{}
	}

	job.Status = domain.ExecutionJobStatus(status)
	if retryOfJobID.Valid {
		v := retryOfJobID.String
		job.RetryOfJobID = &v
	}
	if lineageRootJobID.Valid {
		v := lineageRootJobID.String
		job.LineageRootJobID = &v
	}
	if queueName.Valid {
		v := queueName.String
		job.QueueName = &v
	}
	if err := json.Unmarshal(commandRaw, &job.Command); err != nil {
		return domain.ExecutionJob{}, err
	}
	if len(envRaw) > 0 {
		if err := json.Unmarshal(envRaw, &job.Environment); err != nil {
			return domain.ExecutionJob{}, err
		}
	} else {
		job.Environment = map[string]string{}
	}
	if timeoutSeconds.Valid {
		v := int(timeoutSeconds.Int64)
		job.TimeoutSeconds = &v
	}
	if pipelineFilePath.Valid {
		v := pipelineFilePath.String
		job.PipelineFilePath = &v
	}
	if contextDir.Valid {
		v := contextDir.String
		job.ContextDir = &v
	}
	if sourceRepoURL.Valid {
		job.Source.RepositoryURL = sourceRepoURL.String
	}
	if sourceRefName.Valid {
		v := sourceRefName.String
		job.Source.RefName = &v
	}
	if sourceArchiveURI.Valid {
		v := sourceArchiveURI.String
		job.Source.ArchiveURI = &v
	}
	if sourceArchiveDigest.Valid {
		v := sourceArchiveDigest.String
		job.Source.ArchiveDigest = &v
	}
	if specDigest.Valid {
		v := specDigest.String
		job.SpecDigest = &v
	}
	if claimToken.Valid {
		v := claimToken.String
		job.ClaimToken = &v
	}
	if claimedBy.Valid {
		v := claimedBy.String
		job.ClaimedBy = &v
	}
	if claimExpiresAt.Valid {
		v := claimExpiresAt.Time
		job.ClaimExpiresAt = &v
	}
	if startedAt.Valid {
		v := startedAt.Time
		job.StartedAt = &v
	}
	if finishedAt.Valid {
		v := finishedAt.Time
		job.FinishedAt = &v
	}
	if errorMessage.Valid {
		v := errorMessage.String
		job.ErrorMessage = &v
	}
	if failureKind.Valid {
		v := domain.ExecutionFailureKind(failureKind.String)
		job.FailureKind = &v
	}
	if exitCode.Valid {
		v := int(exitCode.Int64)
		job.ExitCode = &v
	}
	if len(outputRefsRaw) > 0 {
		if err := json.Unmarshal(outputRefsRaw, &job.OutputRefs); err != nil {
			return domain.ExecutionJob{}, err
		}
	} else {
		job.OutputRefs = []domain.ArtifactRef{}
	}

	return job, nil
}

func normalizeNodeID(nodeID string, stepIndex int) string {
	trimmed := strings.TrimSpace(nodeID)
	if trimmed == "" {
		return domain.FallbackNodeID(stepIndex)
	}
	return trimmed
}

func normalizeNodeIDSlice(values []string) []string {
	if len(values) == 0 {
		return []string{}
	}
	out := make([]string, 0, len(values))
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		out = append(out, trimmed)
	}
	if out == nil {
		return []string{}
	}
	return out
}
