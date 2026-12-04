package repository

import (
	"context"
	"errors"
	"time"

	"github.com/radiation/coyote-ci/backend/internal/domain"
)

var ErrExecutionJobNotFound = errors.New("execution job not found")

var ErrWorkloadDenied = errors.New("execution workload identity rejected")
var ErrWorkloadLeaseTransition = errors.New("execution workload awaiting active claim")

type WorkloadBinding struct {
	Namespace string
	JobUID    string
	PodUID    string
}

func WorkloadClaim(job domain.ExecutionJob, existing, presented WorkloadBinding, launchDigest string, now time.Time) (string, error) {
	if presented.Namespace == "" || presented.JobUID == "" || presented.PodUID == "" || launchDigest == "" || job.Status != domain.ExecutionJobStatusRunning {
		return "", ErrWorkloadDenied
	}
	bound := existing != (WorkloadBinding{})
	if bound && existing != presented {
		return "", ErrWorkloadDenied
	}
	if job.ClaimToken == nil || job.ClaimExpiresAt == nil || !job.ClaimExpiresAt.After(now) {
		if bound {
			return "", ErrWorkloadLeaseTransition
		}
		return "", ErrWorkloadDenied
	}
	digest := domain.ExecutionJobClaimDigest(*job.ClaimToken)
	if !bound && digest != launchDigest {
		return "", ErrWorkloadDenied
	}
	return digest, nil
}

// ExecutionJobTimingRepository is an optional capability implemented by durable
// execution-job stores that retain provider timing observations.
type ExecutionJobTimingRepository interface {
	UpdateJobTiming(ctx context.Context, jobID string, claimToken string, timing domain.ExecutionTiming) (domain.ExecutionJob, StepCompletionOutcome, error)
	GetJobTiming(ctx context.Context, jobID string) (*domain.ExecutionTiming, error)
}

// ExecutionJobTimingListRepository is an optional capability for listing
// execution timing observations without one query per execution job.
type ExecutionJobTimingListRepository interface {
	GetJobTimings(ctx context.Context, jobIDs []string) (map[string]*domain.ExecutionTiming, error)
}

type ExecutionJobRepository interface {
	CreateJobsForBuild(ctx context.Context, jobs []domain.ExecutionJob) ([]domain.ExecutionJob, error)
	GetJobsByBuildID(ctx context.Context, buildID string) ([]domain.ExecutionJob, error)
	GetJobByID(ctx context.Context, id string) (domain.ExecutionJob, error)
	GetJobByStepID(ctx context.Context, stepID string) (domain.ExecutionJob, error)
	ClaimNextRunnableJob(ctx context.Context, claim StepClaim) (domain.ExecutionJob, bool, error)
	ClaimJobByStepID(ctx context.Context, stepID string, claim StepClaim) (domain.ExecutionJob, bool, error)
	RenewJobLease(ctx context.Context, jobID string, claimToken string, leaseExpiresAt time.Time) (domain.ExecutionJob, StepCompletionOutcome, error)
	CompleteJobSuccess(ctx context.Context, jobID string, claimToken string, finishedAt time.Time, exitCode int, outputRefs []domain.ArtifactRef) (domain.ExecutionJob, StepCompletionOutcome, error)
	CompleteJobFailure(ctx context.Context, jobID string, claimToken string, finishedAt time.Time, errorMessage string, failureKind domain.ExecutionFailureKind, exitCode *int, outputRefs []domain.ArtifactRef) (domain.ExecutionJob, StepCompletionOutcome, error)
}

// ExecutionJobCompletionRepository is required when completing job-backed work.
// Both outcomes persist the execution job, step, and build advancement atomically.
type ExecutionJobCompletionRepository interface {
	CompleteSuccessfulStepAndJob(context.Context, CompleteSuccessfulStepAndJobRequest) (CompleteStepResult, domain.ExecutionJob, StepCompletionOutcome, error)
	CompleteFailedStepAndJob(context.Context, CompleteFailedStepAndJobRequest) (CompleteStepResult, domain.ExecutionJob, StepCompletionOutcome, error)
}

// CompleteSuccessfulStepAndJobRequest atomically exposes successful step and
// execution-job state after trusted runtime work has completed.
type CompleteSuccessfulStepAndJobRequest struct {
	JobID       string
	ClaimToken  string
	FinishedAt  time.Time
	ExitCode    int
	StepRequest CompleteStepRequest
}

// CompleteFailedStepAndJobRequest atomically exposes failed step and
// execution-job state after runtime work has completed.
type CompleteFailedStepAndJobRequest struct {
	JobID        string
	ClaimToken   string
	FinishedAt   time.Time
	ErrorMessage string
	FailureKind  domain.ExecutionFailureKind
	ExitCode     *int
	StepRequest  CompleteStepRequest
}
