package memory

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/radiation/coyote-ci/backend/internal/domain"
	"github.com/radiation/coyote-ci/backend/internal/repository"
)

type buildLookupContextKey string

func TestWorkloadBindingRaceAndReclaim(t *testing.T) {
	store := NewExecutionJobRepository()
	claim, expiry := "initial", time.Now().Add(time.Hour)
	job := domain.ExecutionJob{ID: "attempt", Status: domain.ExecutionJobStatusRunning, ClaimToken: &claim, ClaimExpiresAt: &expiry}
	store.jobsByID[job.ID] = job
	digest := domain.ExecutionJobClaimDigest(claim)
	first := repository.WorkloadBinding{Namespace: "ci", JobUID: "one", PodUID: "pod"}
	second := first
	second.JobUID = "two"
	if _, err := store.BindWorkload(t.Context(), job.ID, first, "obsolete"); !errors.Is(err, repository.ErrWorkloadDenied) {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, binding := range []repository.WorkloadBinding{first, second} {
		go func() { <-start; _, err := store.BindWorkload(t.Context(), job.ID, binding, digest); results <- err }()
	}
	close(start)
	wins := 0
	for range 2 {
		err := <-results
		if err == nil {
			wins++
		} else if !errors.Is(err, repository.ErrWorkloadDenied) {
			t.Fatal(err)
		}
	}
	if wins != 1 {
		t.Fatal(wins)
	}
	bound := store.bindings[job.ID]
	expiry = time.Now().Add(-time.Second)
	if _, err := store.BindWorkload(t.Context(), job.ID, bound, digest); !errors.Is(err, repository.ErrWorkloadLeaseTransition) {
		t.Fatal(err)
	}
	claim = "replacement"
	expiry = time.Now().Add(time.Hour)
	if got, err := store.BindWorkload(t.Context(), job.ID, bound, digest); err != nil || got != domain.ExecutionJobClaimDigest(claim) {
		t.Fatal(got, err)
	}
	for _, mutate := range []func(*repository.WorkloadBinding){func(b *repository.WorkloadBinding) { b.PodUID = "other" }, func(b *repository.WorkloadBinding) { b.JobUID = "recreated" }, func(b *repository.WorkloadBinding) { b.Namespace = "foreign" }} {
		changed := bound
		mutate(&changed)
		if _, err := store.BindWorkload(t.Context(), job.ID, changed, digest); !errors.Is(err, repository.ErrWorkloadDenied) {
			t.Fatal(changed, err)
		}
	}
	job.ID = "retry"
	store.jobsByID[job.ID] = job
	if _, err := store.BindWorkload(t.Context(), job.ID, bound, domain.ExecutionJobClaimDigest(claim)); !errors.Is(err, repository.ErrWorkloadDenied) {
		t.Fatal(err)
	}
}

type countingBuildRepository struct {
	*BuildRepository
	getByIDCalls int
	ctxValues    []string
}

func (r *countingBuildRepository) GetByID(ctx context.Context, id string) (domain.Build, error) {
	r.getByIDCalls++
	if value, ok := ctx.Value(buildLookupContextKey("claim-next")).(string); ok {
		r.ctxValues = append(r.ctxValues, value)
	}
	return r.BuildRepository.GetByID(ctx, id)
}

func TestExecutionJobRepository_ClaimRenewAndComplete(t *testing.T) {
	repo := NewExecutionJobRepository()
	now := time.Now().UTC()
	timeout := 30
	jobs, err := repo.CreateJobsForBuild(context.Background(), []domain.ExecutionJob{{
		ID:             "job-1",
		BuildID:        "build-1",
		StepID:         "step-1",
		Name:           "test",
		StepIndex:      0,
		Status:         domain.ExecutionJobStatusQueued,
		Image:          "golang:1.24",
		WorkingDir:     "backend",
		Command:        []string{"sh", "-c", "go test ./..."},
		Environment:    map[string]string{"GOFLAGS": "-mod=readonly"},
		TimeoutSeconds: &timeout,
		Source: domain.SourceSnapshotRef{
			RepositoryURL: "https://github.com/acme/repo.git",
			CommitSHA:     "abc123",
		},
		SpecVersion:      1,
		ResolvedSpecJSON: "{}",
		CreatedAt:        now,
	}})
	if err != nil {
		t.Fatalf("create jobs failed: %v", err)
	}
	if len(jobs) != 1 {
		t.Fatalf("expected one job, got %d", len(jobs))
	}

	claim := repository.StepClaim{WorkerID: "worker-1", ClaimToken: "claim-1", ClaimedAt: now, LeaseExpiresAt: now.Add(45 * time.Second)}
	claimed, ok, err := repo.ClaimJobByStepID(context.Background(), "step-1", claim)
	if err != nil {
		t.Fatalf("claim by step failed: %v", err)
	}
	if !ok {
		t.Fatal("expected claim to succeed")
	}
	if claimed.Status != domain.ExecutionJobStatusRunning {
		t.Fatalf("expected running status, got %q", claimed.Status)
	}

	renewed, outcome, err := repo.RenewJobLease(context.Background(), "job-1", "claim-1", now.Add(90*time.Second))
	if err != nil {
		t.Fatalf("renew lease failed: %v", err)
	}
	if outcome != repository.StepCompletionCompleted {
		t.Fatalf("expected completed renew outcome, got %q", outcome)
	}
	if renewed.ClaimExpiresAt == nil {
		t.Fatal("expected claim expiry to be set")
	}

	completed, completeOutcome, err := repo.CompleteJobSuccess(context.Background(), "job-1", "claim-1", now.Add(2*time.Minute), 0, []domain.ArtifactRef{{Name: "dist/app", URI: "s3://bucket/build-1/dist/app"}})
	if err != nil {
		t.Fatalf("complete success failed: %v", err)
	}
	if completeOutcome != repository.StepCompletionCompleted {
		t.Fatalf("expected completed outcome, got %q", completeOutcome)
	}
	if completed.Status != domain.ExecutionJobStatusSuccess {
		t.Fatalf("expected success status, got %q", completed.Status)
	}
	if len(completed.OutputRefs) != 1 {
		t.Fatalf("expected one output ref, got %d", len(completed.OutputRefs))
	}
}

func TestExecutionJobRepository_CompleteJobFailureRejectsStaleClaim(t *testing.T) {
	repo := NewExecutionJobRepository()
	now := time.Now().UTC()
	_, createErr := repo.CreateJobsForBuild(context.Background(), []domain.ExecutionJob{{
		ID:               "job-stale",
		BuildID:          "build-stale",
		StepID:           "step-stale",
		Name:             "test",
		StepIndex:        0,
		Status:           domain.ExecutionJobStatusQueued,
		ResolvedSpecJSON: "{}",
		CreatedAt:        now,
	}})
	if createErr != nil {
		t.Fatalf("create job failed: %v", createErr)
	}

	claim := repository.StepClaim{WorkerID: "worker-1", ClaimToken: "claim-active", ClaimedAt: now, LeaseExpiresAt: now.Add(time.Minute)}
	if _, claimed, claimErr := repo.ClaimJobByStepID(context.Background(), "step-stale", claim); claimErr != nil || !claimed {
		t.Fatalf("claim job: claimed=%v err=%v", claimed, claimErr)
	}

	exitCode := -1
	job, outcome, completeErr := repo.CompleteJobFailure(context.Background(), "job-stale", "claim-stale", now.Add(time.Minute), "step timed out", domain.ExecutionFailureKindTimeout, &exitCode, nil)
	if completeErr != nil {
		t.Fatalf("complete stale claim: %v", completeErr)
	}
	if outcome != repository.StepCompletionStaleClaim {
		t.Fatalf("expected stale claim outcome, got %q", outcome)
	}
	if job.Status != domain.ExecutionJobStatusRunning || job.FailureKind != nil {
		t.Fatalf("expected running job without failure kind, got status=%q failure_kind=%v", job.Status, job.FailureKind)
	}

	completed, activeOutcome, activeCompleteErr := repo.CompleteJobFailure(context.Background(), "job-stale", "claim-active", now.Add(time.Minute), "step timed out", domain.ExecutionFailureKindTimeout, &exitCode, nil)
	if activeCompleteErr != nil {
		t.Fatalf("complete active claim: %v", activeCompleteErr)
	}
	if activeOutcome != repository.StepCompletionCompleted {
		t.Fatalf("expected completed outcome, got %q", activeOutcome)
	}
	if completed.FailureKind == nil || *completed.FailureKind != domain.ExecutionFailureKindTimeout {
		t.Fatalf("expected timeout failure kind, got %v", completed.FailureKind)
	}
}

func TestExecutionJobRepository_PersistsTimingForActiveClaim(t *testing.T) {
	repo := NewExecutionJobRepository()
	now := time.Now().UTC()
	claim := repository.StepClaim{WorkerID: "worker-1", ClaimToken: "claim-1", ClaimedAt: now, LeaseExpiresAt: now.Add(time.Minute)}
	if _, createErr := repo.CreateJobsForBuild(context.Background(), []domain.ExecutionJob{{ID: "job-timing", BuildID: "build-1", StepID: "step-1", Status: domain.ExecutionJobStatusQueued, ResolvedSpecJSON: "{}", CreatedAt: now}}); createErr != nil {
		t.Fatalf("create job: %v", createErr)
	}
	if _, claimed, claimErr := repo.ClaimJobByStepID(context.Background(), "step-1", claim); claimErr != nil || !claimed {
		t.Fatalf("claim job: claimed=%t err=%v", claimed, claimErr)
	}
	timing := domain.ExecutionTiming{Phases: []domain.ExecutionPhaseTiming{{Name: "pod_scheduled", StartedAt: &now}}}
	if _, outcome, updateErr := repo.UpdateJobTiming(context.Background(), "job-timing", claim.ClaimToken, timing); updateErr != nil || outcome != repository.StepCompletionCompleted {
		t.Fatalf("update timing: outcome=%q err=%v", outcome, updateErr)
	}
	persisted, getErr := repo.GetJobTiming(context.Background(), "job-timing")
	if getErr != nil || persisted == nil || len(persisted.Phases) != 1 || persisted.Phases[0].Name != "pod_scheduled" {
		t.Fatalf("persisted timing=%+v err=%v", persisted, getErr)
	}
	if _, outcome, staleErr := repo.UpdateJobTiming(context.Background(), "job-timing", "stale", timing); staleErr != nil || outcome != repository.StepCompletionStaleClaim {
		t.Fatalf("stale update: outcome=%q err=%v", outcome, staleErr)
	}
}

func TestExecutionJobRepository_GetJobTimingsReturnsIndependentObservedTimings(t *testing.T) {
	repo := NewExecutionJobRepository()
	now := time.Now().UTC()
	claim := repository.StepClaim{WorkerID: "worker-1", ClaimToken: "claim-1", ClaimedAt: now, LeaseExpiresAt: now.Add(time.Minute)}
	jobs := []domain.ExecutionJob{
		{ID: "job-timed", BuildID: "build-1", StepID: "step-1", Status: domain.ExecutionJobStatusQueued, ResolvedSpecJSON: "{}", CreatedAt: now},
		{ID: "job-untimed", BuildID: "build-1", StepID: "step-2", Status: domain.ExecutionJobStatusQueued, ResolvedSpecJSON: "{}", CreatedAt: now},
	}
	if _, createErr := repo.CreateJobsForBuild(context.Background(), jobs); createErr != nil {
		t.Fatalf("create jobs: %v", createErr)
	}
	if _, claimed, claimErr := repo.ClaimJobByStepID(context.Background(), "step-1", claim); claimErr != nil || !claimed {
		t.Fatalf("claim job: claimed=%t err=%v", claimed, claimErr)
	}
	timing := domain.ExecutionTiming{Phases: []domain.ExecutionPhaseTiming{{Name: "scheduling", StartedAt: &now}}}
	if _, outcome, updateErr := repo.UpdateJobTiming(context.Background(), "job-timed", claim.ClaimToken, timing); updateErr != nil || outcome != repository.StepCompletionCompleted {
		t.Fatalf("update timing: outcome=%q err=%v", outcome, updateErr)
	}
	timings, getErr := repo.GetJobTimings(context.Background(), []string{"job-timed", "job-untimed", "missing"})
	if getErr != nil || len(timings) != 1 || timings["job-timed"] == nil {
		t.Fatalf("timings=%+v err=%v", timings, getErr)
	}
	timings["job-timed"].Phases[0].Name = "mutated"
	persisted, persistedErr := repo.GetJobTiming(context.Background(), "job-timed")
	if persistedErr != nil || persisted.Phases[0].Name != "scheduling" {
		t.Fatalf("persisted=%+v err=%v", persisted, persistedErr)
	}
}

func TestExecutionJobRepository_UpdateJobTimingRejectsUnavailableClaims(t *testing.T) {
	now := time.Now().UTC()
	timing := domain.ExecutionTiming{Phases: []domain.ExecutionPhaseTiming{{Name: "scheduling", StartedAt: &now}}}
	for _, testCase := range []struct {
		name    string
		job     domain.ExecutionJob
		outcome repository.StepCompletionOutcome
	}{
		{name: "missing job", outcome: repository.StepCompletionInvalidTransition},
		{name: "queued job", job: domain.ExecutionJob{ID: "job-queued", BuildID: "build-1", StepID: "step-1", Status: domain.ExecutionJobStatusQueued, ResolvedSpecJSON: "{}", CreatedAt: now}, outcome: repository.StepCompletionInvalidTransition},
		{name: "terminal job", job: domain.ExecutionJob{ID: "job-terminal", BuildID: "build-1", StepID: "step-1", Status: domain.ExecutionJobStatusSuccess, ResolvedSpecJSON: "{}", CreatedAt: now}, outcome: repository.StepCompletionDuplicateTerminal},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			repo := NewExecutionJobRepository()
			jobID := "missing"
			if testCase.job.ID != "" {
				jobID = testCase.job.ID
				if _, createErr := repo.CreateJobsForBuild(context.Background(), []domain.ExecutionJob{testCase.job}); createErr != nil {
					t.Fatalf("create job: %v", createErr)
				}
			}
			_, outcome, updateErr := repo.UpdateJobTiming(context.Background(), jobID, "claim-1", timing)
			if testCase.name == "missing job" {
				if !errors.Is(updateErr, repository.ErrExecutionJobNotFound) {
					t.Fatalf("expected missing job error, got %v", updateErr)
				}
			} else if updateErr != nil {
				t.Fatalf("update timing: %v", updateErr)
			}
			if outcome != testCase.outcome {
				t.Fatalf("outcome=%q want %q", outcome, testCase.outcome)
			}
		})
	}
}

func TestExecutionJobRepository_CompleteSuccessfulStepAndJob_ValidAndStaleClaims(t *testing.T) {
	now := time.Now().UTC()
	buildRepo := NewBuildRepository()
	if _, createBuildErr := buildRepo.CreateQueuedBuild(context.Background(), domain.Build{ID: "build-atomic", ProjectID: "project-1", Status: domain.BuildStatusRunning, CreatedAt: now}, []domain.BuildStep{{ID: "step-atomic", BuildID: "build-atomic", StepIndex: 0, Name: "test", Status: domain.BuildStepStatusRunning, ClaimToken: stringPtr("claim-active")}}); createBuildErr != nil {
		t.Fatalf("create build: %v", createBuildErr)
	}
	if _, startBuildErr := buildRepo.UpdateStatus(context.Background(), "build-atomic", domain.BuildStatusRunning, nil); startBuildErr != nil {
		t.Fatalf("start build: %v", startBuildErr)
	}
	repo := NewExecutionJobRepository()
	repo.SetBuildRepository(buildRepo)
	claimToken := "claim-active"
	claimExpiresAt := now.Add(time.Minute)
	if _, createJobErr := repo.CreateJobsForBuild(context.Background(), []domain.ExecutionJob{{ID: "job-atomic", BuildID: "build-atomic", StepID: "step-atomic", NodeID: "test", StepIndex: 0, AttemptNumber: 1, Status: domain.ExecutionJobStatusRunning, ClaimToken: &claimToken, ClaimExpiresAt: &claimExpiresAt, ResolvedSpecJSON: "{}", CreatedAt: now}}); createJobErr != nil {
		t.Fatalf("create job: %v", createJobErr)
	}
	exitCode := 0
	request := repository.CompleteSuccessfulStepAndJobRequest{JobID: "job-atomic", ClaimToken: claimToken, FinishedAt: now.Add(time.Minute), ExitCode: exitCode, StepRequest: repository.CompleteStepRequest{BuildID: "build-atomic", StepIndex: 0, ClaimToken: claimToken, RequireClaim: true, Update: repository.StepUpdate{Status: domain.BuildStepStatusSuccess, ExitCode: &exitCode, StartedAt: &now, FinishedAt: &now}}}

	_, _, staleOutcome, staleErr := repo.CompleteSuccessfulStepAndJob(context.Background(), repository.CompleteSuccessfulStepAndJobRequest{JobID: request.JobID, ClaimToken: "claim-stale", FinishedAt: request.FinishedAt, ExitCode: request.ExitCode, StepRequest: request.StepRequest})
	if staleErr != nil || staleOutcome != repository.StepCompletionStaleClaim {
		t.Fatalf("expected stale-claim rejection, outcome=%q err=%v", staleOutcome, staleErr)
	}
	steps, getStepsErr := buildRepo.GetStepsByBuildID(context.Background(), "build-atomic")
	if getStepsErr != nil || len(steps) != 1 || steps[0].Status != domain.BuildStepStatusRunning {
		t.Fatalf("expected stale completion to leave step running, steps=%#v err=%v", steps, getStepsErr)
	}

	result, job, outcome, completeErr := repo.CompleteSuccessfulStepAndJob(context.Background(), request)
	if completeErr != nil || outcome != repository.StepCompletionCompleted || result.Step.Status != domain.BuildStepStatusSuccess || job.Status != domain.ExecutionJobStatusSuccess {
		t.Fatalf("expected atomic success semantics, result=%#v job=%#v outcome=%q err=%v", result, job, outcome, completeErr)
	}
	if !result.BuildBecameSuccessful {
		t.Fatal("finalizing completion must own the build success transition")
	}
	duplicate, _, duplicateOutcome, duplicateErr := repo.CompleteSuccessfulStepAndJob(context.Background(), request)
	if duplicateErr != nil || duplicateOutcome != repository.StepCompletionDuplicateTerminal || duplicate.BuildBecameSuccessful {
		t.Fatalf("duplicate must not own build success: %+v outcome=%s err=%v", duplicate, duplicateOutcome, duplicateErr)
	}
}

func TestExecutionJobRepository_CompleteFailedStepAndJob(t *testing.T) {
	now := time.Now().UTC()
	claimToken := "claim-active"
	exitCode := 1
	buildRepo := NewBuildRepository()
	if _, createBuildErr := buildRepo.CreateQueuedBuild(context.Background(), domain.Build{ID: "build-atomic-failure", ProjectID: "project-1", Status: domain.BuildStatusRunning, CreatedAt: now}, []domain.BuildStep{{ID: "step-atomic-failure", BuildID: "build-atomic-failure", StepIndex: 0, Name: "test", Status: domain.BuildStepStatusRunning, ClaimToken: &claimToken}}); createBuildErr != nil {
		t.Fatalf("create build: %v", createBuildErr)
	}
	if _, startBuildErr := buildRepo.UpdateStatus(context.Background(), "build-atomic-failure", domain.BuildStatusRunning, nil); startBuildErr != nil {
		t.Fatalf("start build: %v", startBuildErr)
	}
	repo := NewExecutionJobRepository()
	repo.SetBuildRepository(buildRepo)
	claimExpiresAt := now.Add(time.Minute)
	if _, createJobErr := repo.CreateJobsForBuild(context.Background(), []domain.ExecutionJob{{ID: "job-atomic-failure", BuildID: "build-atomic-failure", StepID: "step-atomic-failure", NodeID: "test", StepIndex: 0, AttemptNumber: 1, Status: domain.ExecutionJobStatusRunning, ClaimToken: &claimToken, ClaimExpiresAt: &claimExpiresAt, ResolvedSpecJSON: "{}", CreatedAt: now}}); createJobErr != nil {
		t.Fatalf("create job: %v", createJobErr)
	}

	request := repository.CompleteFailedStepAndJobRequest{JobID: "job-atomic-failure", ClaimToken: claimToken, FinishedAt: now.Add(time.Minute), ErrorMessage: "step timed out", FailureKind: domain.ExecutionFailureKindTimeout, ExitCode: &exitCode, StepRequest: repository.CompleteStepRequest{BuildID: "build-atomic-failure", StepIndex: 0, ClaimToken: claimToken, RequireClaim: true, Update: repository.StepUpdate{Status: domain.BuildStepStatusFailed, ExitCode: &exitCode, StartedAt: &now, FinishedAt: &now}}}
	result, job, outcome, completeErr := repo.CompleteFailedStepAndJob(context.Background(), request)
	if completeErr != nil || outcome != repository.StepCompletionCompleted || result.Step.Status != domain.BuildStepStatusFailed || job.Status != domain.ExecutionJobStatusFailed {
		t.Fatalf("expected atomic failure semantics, result=%#v job=%#v outcome=%q err=%v", result, job, outcome, completeErr)
	}
	if job.FailureKind == nil || *job.FailureKind != domain.ExecutionFailureKindTimeout {
		t.Fatalf("expected timeout failure kind, got %v", job.FailureKind)
	}
}

func TestExecutionJobRepository_SiblingCompletionsPreserveDerivedBuildStateInEitherOrder(t *testing.T) {
	for _, completionOrder := range [][]int{{0, 1}, {1, 0}} {
		t.Run(fmt.Sprintf("completion order %d then %d", completionOrder[0], completionOrder[1]), func(t *testing.T) {
			now := time.Now().UTC()
			claimExpiresAt := now.Add(time.Minute)
			buildRepo := NewBuildRepository()
			steps := []domain.BuildStep{
				{ID: "step-success", BuildID: "build-siblings", StepIndex: 0, Name: "success", Status: domain.BuildStepStatusRunning, ClaimToken: stringPtr("claim-success")},
				{ID: "step-failure", BuildID: "build-siblings", StepIndex: 1, Name: "failure", Status: domain.BuildStepStatusRunning, ClaimToken: stringPtr("claim-failure")},
			}
			if _, createBuildErr := buildRepo.CreateQueuedBuild(context.Background(), domain.Build{ID: "build-siblings", ProjectID: "project-1", Status: domain.BuildStatusRunning, CreatedAt: now}, steps); createBuildErr != nil {
				t.Fatalf("create build: %v", createBuildErr)
			}
			if _, startBuildErr := buildRepo.UpdateStatus(context.Background(), "build-siblings", domain.BuildStatusRunning, nil); startBuildErr != nil {
				t.Fatalf("start build: %v", startBuildErr)
			}
			repo := NewExecutionJobRepository()
			repo.SetBuildRepository(buildRepo)
			if _, createJobsErr := repo.CreateJobsForBuild(context.Background(), []domain.ExecutionJob{
				{ID: "job-success", BuildID: "build-siblings", StepID: "step-success", NodeID: "success", StepIndex: 0, Status: domain.ExecutionJobStatusRunning, ClaimToken: stringPtr("claim-success"), ClaimExpiresAt: &claimExpiresAt, ResolvedSpecJSON: "{}", CreatedAt: now},
				{ID: "job-failure", BuildID: "build-siblings", StepID: "step-failure", NodeID: "failure", StepIndex: 1, Status: domain.ExecutionJobStatusRunning, ClaimToken: stringPtr("claim-failure"), ClaimExpiresAt: &claimExpiresAt, ResolvedSpecJSON: "{}", CreatedAt: now},
			}); createJobsErr != nil {
				t.Fatalf("create jobs: %v", createJobsErr)
			}

			for _, stepIndex := range completionOrder {
				if stepIndex == 0 {
					exitCode := 0
					_, _, outcome, completeErr := repo.CompleteSuccessfulStepAndJob(context.Background(), repository.CompleteSuccessfulStepAndJobRequest{JobID: "job-success", ClaimToken: "claim-success", FinishedAt: now, ExitCode: exitCode, StepRequest: repository.CompleteStepRequest{BuildID: "build-siblings", StepIndex: 0, ClaimToken: "claim-success", RequireClaim: true, Update: repository.StepUpdate{Status: domain.BuildStepStatusSuccess, ExitCode: &exitCode, StartedAt: &now, FinishedAt: &now}}})
					if completeErr != nil || outcome != repository.StepCompletionCompleted {
						t.Fatalf("complete success outcome=%q err=%v", outcome, completeErr)
					}
					continue
				}
				exitCode := 1
				_, _, outcome, completeErr := repo.CompleteFailedStepAndJob(context.Background(), repository.CompleteFailedStepAndJobRequest{JobID: "job-failure", ClaimToken: "claim-failure", FinishedAt: now, ErrorMessage: "failed", FailureKind: domain.ExecutionFailureKindExecution, ExitCode: &exitCode, StepRequest: repository.CompleteStepRequest{BuildID: "build-siblings", StepIndex: 1, ClaimToken: "claim-failure", RequireClaim: true, Update: repository.StepUpdate{Status: domain.BuildStepStatusFailed, ExitCode: &exitCode, StartedAt: &now, FinishedAt: &now}}})
				if completeErr != nil || outcome != repository.StepCompletionCompleted {
					t.Fatalf("complete failure outcome=%q err=%v", outcome, completeErr)
				}
			}

			build, getBuildErr := buildRepo.GetByID(context.Background(), "build-siblings")
			if getBuildErr != nil || build.Status != domain.BuildStatusFailed {
				t.Fatalf("build=%#v err=%v", build, getBuildErr)
			}
		})
	}
}

func TestExecutionJobRepository_CompleteFailedStepAndJob_RejectsInvalidState(t *testing.T) {
	now := time.Now().UTC()
	claimToken := "claim-active"
	exitCode := 1
	leaseExpiresAt := now.Add(time.Minute)
	request := repository.CompleteFailedStepAndJobRequest{JobID: "job-atomic-failure", ClaimToken: claimToken, FinishedAt: now.Add(time.Minute), ErrorMessage: "step failed", FailureKind: domain.ExecutionFailureKindExecution, ExitCode: &exitCode, StepRequest: repository.CompleteStepRequest{BuildID: "build-atomic-failure", StepIndex: 0, ClaimToken: claimToken, RequireClaim: true, Update: repository.StepUpdate{Status: domain.BuildStepStatusFailed, ExitCode: &exitCode, StartedAt: &now, FinishedAt: &now}}}

	t.Run("missing job", func(t *testing.T) {
		_, _, outcome, completeErr := NewExecutionJobRepository().CompleteFailedStepAndJob(context.Background(), request)
		if !errors.Is(completeErr, repository.ErrExecutionJobNotFound) || outcome != repository.StepCompletionInvalidTransition {
			t.Fatalf("expected missing job rejection, outcome=%q err=%v", outcome, completeErr)
		}
	})

	tests := []struct {
		name        string
		job         domain.ExecutionJob
		wantOutcome repository.StepCompletionOutcome
		wantErr     error
	}{
		{name: "terminal job", job: domain.ExecutionJob{Status: domain.ExecutionJobStatusFailed}, wantOutcome: repository.StepCompletionDuplicateTerminal},
		{name: "stale claim", job: domain.ExecutionJob{Status: domain.ExecutionJobStatusRunning, ClaimToken: stringPtr("other-claim"), ClaimExpiresAt: &leaseExpiresAt}, wantOutcome: repository.StepCompletionStaleClaim},
		{name: "missing build repository", job: domain.ExecutionJob{Status: domain.ExecutionJobStatusRunning, ClaimToken: &claimToken, ClaimExpiresAt: &leaseExpiresAt}, wantOutcome: repository.StepCompletionInvalidTransition, wantErr: repository.ErrBuildNotFound},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			repo := NewExecutionJobRepository()
			job := testCase.job
			job.ID = request.JobID
			job.BuildID = request.StepRequest.BuildID
			job.StepID = "step-atomic-failure"
			job.ResolvedSpecJSON = "{}"
			job.CreatedAt = now
			if _, createErr := repo.CreateJobsForBuild(context.Background(), []domain.ExecutionJob{job}); createErr != nil {
				t.Fatalf("seed execution job: %v", createErr)
			}
			_, _, outcome, completeErr := repo.CompleteFailedStepAndJob(context.Background(), request)
			if outcome != testCase.wantOutcome || !errors.Is(completeErr, testCase.wantErr) {
				t.Fatalf("outcome=%q err=%v", outcome, completeErr)
			}
		})
	}
}

func TestExecutionJobRepository_CompleteSuccessfulStepAndJob_BlocksJobReadsUntilStepAndJobSucceed(t *testing.T) {
	now := time.Now().UTC()
	claimToken := "claim-active"
	exitCode := 0
	buildRepo := NewBuildRepository()
	if _, createBuildErr := buildRepo.CreateQueuedBuild(context.Background(), domain.Build{ID: "build-visibility", ProjectID: "project-1", Status: domain.BuildStatusRunning, CreatedAt: now}, []domain.BuildStep{{ID: "step-visibility", BuildID: "build-visibility", StepIndex: 0, Name: "test", Status: domain.BuildStepStatusRunning, ClaimToken: &claimToken}}); createBuildErr != nil {
		t.Fatalf("create build: %v", createBuildErr)
	}
	if _, startBuildErr := buildRepo.UpdateStatus(context.Background(), "build-visibility", domain.BuildStatusRunning, nil); startBuildErr != nil {
		t.Fatalf("start build: %v", startBuildErr)
	}
	repo := NewExecutionJobRepository()
	repo.SetBuildRepository(buildRepo)
	claimExpiresAt := now.Add(time.Minute)
	if _, createJobErr := repo.CreateJobsForBuild(context.Background(), []domain.ExecutionJob{{ID: "job-visibility", BuildID: "build-visibility", StepID: "step-visibility", Status: domain.ExecutionJobStatusRunning, ClaimToken: &claimToken, ClaimExpiresAt: &claimExpiresAt, ResolvedSpecJSON: "{}", CreatedAt: now}}); createJobErr != nil {
		t.Fatalf("create job: %v", createJobErr)
	}
	request := repository.CompleteSuccessfulStepAndJobRequest{JobID: "job-visibility", ClaimToken: claimToken, FinishedAt: now.Add(time.Minute), ExitCode: exitCode, StepRequest: repository.CompleteStepRequest{BuildID: "build-visibility", StepIndex: 0, ClaimToken: claimToken, RequireClaim: true, Update: repository.StepUpdate{Status: domain.BuildStepStatusSuccess, ExitCode: &exitCode, StartedAt: &now, FinishedAt: &now}}}

	buildRepo.mu.Lock()
	completionDone := make(chan struct{})
	go func() {
		defer close(completionDone)
		_, _, _, _ = repo.CompleteSuccessfulStepAndJob(context.Background(), request)
	}()
	for repo.mu.TryLock() {
		repo.mu.Unlock()
		runtime.Gosched()
	}

	readDone := make(chan domain.ExecutionJob, 1)
	go func() {
		job, _ := repo.GetJobByID(context.Background(), request.JobID)
		readDone <- job
	}()
	runtime.Gosched()
	select {
	case job := <-readDone:
		t.Fatalf("job read escaped atomic completion boundary: status=%q", job.Status)
	default:
	}

	buildRepo.mu.Unlock()
	<-completionDone
	job := <-readDone
	if job.Status != domain.ExecutionJobStatusSuccess {
		t.Fatalf("expected job reader to observe success after completion, got %q", job.Status)
	}
	steps, getStepsErr := buildRepo.GetStepsByBuildID(context.Background(), request.StepRequest.BuildID)
	if getStepsErr != nil || len(steps) != 1 || steps[0].Status != domain.BuildStepStatusSuccess {
		t.Fatalf("expected successful step after completion, steps=%#v err=%v", steps, getStepsErr)
	}
}

func TestExecutionJobRepository_CompleteSuccessfulStepAndJob_RejectsBeforeOrDuringStepCompletion(t *testing.T) {
	now := time.Now().UTC()
	claimToken := "claim-active"
	exitCode := 0
	request := repository.CompleteSuccessfulStepAndJobRequest{JobID: "job-atomic", ClaimToken: claimToken, FinishedAt: now.Add(time.Minute), ExitCode: exitCode, StepRequest: repository.CompleteStepRequest{BuildID: "build-atomic", StepIndex: 0, ClaimToken: claimToken, RequireClaim: true, Update: repository.StepUpdate{Status: domain.BuildStepStatusSuccess, ExitCode: &exitCode, StartedAt: &now, FinishedAt: &now}}}

	t.Run("missing job", func(t *testing.T) {
		_, _, outcome, completeErr := NewExecutionJobRepository().CompleteSuccessfulStepAndJob(context.Background(), request)
		if !errors.Is(completeErr, repository.ErrExecutionJobNotFound) || outcome != repository.StepCompletionInvalidTransition {
			t.Fatalf("expected missing job rejection, outcome=%q err=%v", outcome, completeErr)
		}
	})

	t.Run("duplicate terminal job", func(t *testing.T) {
		repo := NewExecutionJobRepository()
		if _, createErr := repo.CreateJobsForBuild(context.Background(), []domain.ExecutionJob{{ID: request.JobID, BuildID: request.StepRequest.BuildID, StepID: "step-atomic", Status: domain.ExecutionJobStatusSuccess, ResolvedSpecJSON: "{}", CreatedAt: now}}); createErr != nil {
			t.Fatalf("create job: %v", createErr)
		}
		_, job, outcome, completeErr := repo.CompleteSuccessfulStepAndJob(context.Background(), request)
		if completeErr != nil || outcome != repository.StepCompletionDuplicateTerminal || job.Status != domain.ExecutionJobStatusSuccess {
			t.Fatalf("expected duplicate terminal job, job=%#v outcome=%q err=%v", job, outcome, completeErr)
		}
	})

	t.Run("missing build repository", func(t *testing.T) {
		repo := NewExecutionJobRepository()
		claimExpiresAt := now.Add(time.Minute)
		if _, createErr := repo.CreateJobsForBuild(context.Background(), []domain.ExecutionJob{{ID: request.JobID, BuildID: request.StepRequest.BuildID, StepID: "step-atomic", Status: domain.ExecutionJobStatusRunning, ClaimToken: &claimToken, ClaimExpiresAt: &claimExpiresAt, ResolvedSpecJSON: "{}", CreatedAt: now}}); createErr != nil {
			t.Fatalf("create job: %v", createErr)
		}
		_, _, outcome, completeErr := repo.CompleteSuccessfulStepAndJob(context.Background(), request)
		if !errors.Is(completeErr, repository.ErrBuildNotFound) || outcome != repository.StepCompletionInvalidTransition {
			t.Fatalf("expected missing build repository rejection, outcome=%q err=%v", outcome, completeErr)
		}
	})

	t.Run("stale step claim leaves job running", func(t *testing.T) {
		buildRepo := NewBuildRepository()
		stepClaimToken := "other-claim"
		if _, createBuildErr := buildRepo.CreateQueuedBuild(context.Background(), domain.Build{ID: request.StepRequest.BuildID, ProjectID: "project-1", CreatedAt: now}, []domain.BuildStep{{ID: "step-atomic", StepIndex: 0, Name: "test", Status: domain.BuildStepStatusRunning, ClaimToken: &stepClaimToken}}); createBuildErr != nil {
			t.Fatalf("create build: %v", createBuildErr)
		}
		if _, startBuildErr := buildRepo.UpdateStatus(context.Background(), request.StepRequest.BuildID, domain.BuildStatusRunning, nil); startBuildErr != nil {
			t.Fatalf("start build: %v", startBuildErr)
		}
		repo := NewExecutionJobRepository()
		repo.SetBuildRepository(buildRepo)
		claimExpiresAt := now.Add(time.Minute)
		if _, createErr := repo.CreateJobsForBuild(context.Background(), []domain.ExecutionJob{{ID: request.JobID, BuildID: request.StepRequest.BuildID, StepID: "step-atomic", Status: domain.ExecutionJobStatusRunning, ClaimToken: &claimToken, ClaimExpiresAt: &claimExpiresAt, ResolvedSpecJSON: "{}", CreatedAt: now}}); createErr != nil {
			t.Fatalf("create job: %v", createErr)
		}
		_, _, outcome, completeErr := repo.CompleteSuccessfulStepAndJob(context.Background(), request)
		if completeErr != nil || outcome != repository.StepCompletionStaleClaim {
			t.Fatalf("expected stale step claim, outcome=%q err=%v", outcome, completeErr)
		}
		job, getJobErr := repo.GetJobByID(context.Background(), request.JobID)
		if getJobErr != nil || job.Status != domain.ExecutionJobStatusRunning {
			t.Fatalf("expected running job after rejected step completion, job=%#v err=%v", job, getJobErr)
		}
	})
}

func TestExecutionJobRepository_ClaimNextRunnableJob_PrioritizesBuildPriorityThenQueuedTime(t *testing.T) {
	buildRepo := NewBuildRepository()
	repo := NewExecutionJobRepository()
	repo.SetBuildRepository(buildRepo)
	now := time.Now().UTC()

	queuedLow := now.Add(-3 * time.Minute)
	queuedHighEarlier := now.Add(-2 * time.Minute)
	queuedHighLater := now.Add(-1 * time.Minute)

	builds := []domain.Build{
		{ID: "build-low", ProjectID: "project-1", Priority: 2, Status: domain.BuildStatusQueued, CreatedAt: now.Add(-10 * time.Minute), QueuedAt: &queuedLow},
		{ID: "build-high-earlier", ProjectID: "project-1", Priority: 9, Status: domain.BuildStatusQueued, CreatedAt: now.Add(-9 * time.Minute), QueuedAt: &queuedHighEarlier},
		{ID: "build-high-later", ProjectID: "project-1", Priority: 9, Status: domain.BuildStatusQueued, CreatedAt: now.Add(-8 * time.Minute), QueuedAt: &queuedHighLater},
	}
	for _, build := range builds {
		if _, err := buildRepo.Create(context.Background(), build); err != nil {
			t.Fatalf("create build %s failed: %v", build.ID, err)
		}
	}

	jobs := []domain.ExecutionJob{
		{ID: "job-low", BuildID: "build-low", StepID: "step-low", NodeID: "node-low", Name: "low", StepIndex: 0, AttemptNumber: 1, Status: domain.ExecutionJobStatusQueued, ResolvedSpecJSON: "{}", CreatedAt: now.Add(-10 * time.Minute)},
		{ID: "job-high-earlier", BuildID: "build-high-earlier", StepID: "step-high-earlier", NodeID: "node-high-earlier", Name: "high-earlier", StepIndex: 0, AttemptNumber: 1, Status: domain.ExecutionJobStatusQueued, ResolvedSpecJSON: "{}", CreatedAt: now.Add(-9 * time.Minute)},
		{ID: "job-high-later", BuildID: "build-high-later", StepID: "step-high-later", NodeID: "node-high-later", Name: "high-later", StepIndex: 0, AttemptNumber: 1, Status: domain.ExecutionJobStatusQueued, ResolvedSpecJSON: "{}", CreatedAt: now.Add(-8 * time.Minute)},
	}
	if _, err := repo.CreateJobsForBuild(context.Background(), jobs); err != nil {
		t.Fatalf("create jobs failed: %v", err)
	}

	claim := repository.StepClaim{WorkerID: "worker-1", ClaimToken: "claim-1", ClaimedAt: now, LeaseExpiresAt: now.Add(time.Minute)}
	first, ok, err := repo.ClaimNextRunnableJob(context.Background(), claim)
	if err != nil {
		t.Fatalf("first claim failed: %v", err)
	}
	if !ok {
		t.Fatal("expected first claim to succeed")
	}
	if first.BuildID != "build-high-earlier" {
		t.Fatalf("expected first claim from highest-priority earliest queued build, got %q", first.BuildID)
	}

	claim.ClaimToken = "claim-2"
	second, ok, err := repo.ClaimNextRunnableJob(context.Background(), claim)
	if err != nil {
		t.Fatalf("second claim failed: %v", err)
	}
	if !ok {
		t.Fatal("expected second claim to succeed")
	}
	if second.BuildID != "build-high-later" {
		t.Fatalf("expected second claim from same-priority later queued build, got %q", second.BuildID)
	}

	claim.ClaimToken = "claim-3"
	third, ok, err := repo.ClaimNextRunnableJob(context.Background(), claim)
	if err != nil {
		t.Fatalf("third claim failed: %v", err)
	}
	if !ok {
		t.Fatal("expected third claim to succeed")
	}
	if third.BuildID != "build-low" {
		t.Fatalf("expected lower-priority build last, got %q", third.BuildID)
	}
}

func TestExecutionJobRepository_ClaimNextRunnableJob_UsesCallerContextAndCachesBuildLookups(t *testing.T) {
	buildRepo := &countingBuildRepository{BuildRepository: NewBuildRepository()}
	repo := NewExecutionJobRepository()
	repo.SetBuildRepository(buildRepo)
	now := time.Now().UTC()

	queuedA := now.Add(-2 * time.Minute)
	queuedB := now.Add(-1 * time.Minute)
	for _, build := range []domain.Build{
		{ID: "build-a", ProjectID: "project-1", Priority: 7, Status: domain.BuildStatusQueued, CreatedAt: now.Add(-10 * time.Minute), QueuedAt: &queuedA},
		{ID: "build-b", ProjectID: "project-1", Priority: 3, Status: domain.BuildStatusQueued, CreatedAt: now.Add(-9 * time.Minute), QueuedAt: &queuedB},
	} {
		if _, err := buildRepo.Create(context.Background(), build); err != nil {
			t.Fatalf("create build %s failed: %v", build.ID, err)
		}
	}

	if _, err := repo.CreateJobsForBuild(context.Background(), []domain.ExecutionJob{
		{ID: "job-a1", BuildID: "build-a", StepID: "step-a1", NodeID: "node-a1", Name: "a1", StepIndex: 0, AttemptNumber: 1, Status: domain.ExecutionJobStatusQueued, ResolvedSpecJSON: "{}", CreatedAt: now.Add(-8 * time.Minute)},
		{ID: "job-a2", BuildID: "build-a", StepID: "step-a2", NodeID: "node-a2", Name: "a2", StepIndex: 1, AttemptNumber: 1, Status: domain.ExecutionJobStatusQueued, ResolvedSpecJSON: "{}", CreatedAt: now.Add(-7 * time.Minute)},
		{ID: "job-b1", BuildID: "build-b", StepID: "step-b1", NodeID: "node-b1", Name: "b1", StepIndex: 0, AttemptNumber: 1, Status: domain.ExecutionJobStatusQueued, ResolvedSpecJSON: "{}", CreatedAt: now.Add(-6 * time.Minute)},
	}); err != nil {
		t.Fatalf("create jobs failed: %v", err)
	}

	ctx := context.WithValue(context.Background(), buildLookupContextKey("claim-next"), "claim-context")
	job, ok, err := repo.ClaimNextRunnableJob(ctx, repository.StepClaim{WorkerID: "worker-1", ClaimToken: "claim-1", ClaimedAt: now, LeaseExpiresAt: now.Add(time.Minute)})
	if err != nil {
		t.Fatalf("claim failed: %v", err)
	}
	if !ok {
		t.Fatal("expected a job to be claimed")
	}
	if job.BuildID != "build-a" {
		t.Fatalf("expected higher-priority build to win, got %q", job.BuildID)
	}
	if buildRepo.getByIDCalls != 2 {
		t.Fatalf("expected one build lookup per unique build, got %d", buildRepo.getByIDCalls)
	}
	if len(buildRepo.ctxValues) != 2 {
		t.Fatalf("expected two context observations, got %d", len(buildRepo.ctxValues))
	}
	for _, value := range buildRepo.ctxValues {
		if value != "claim-context" {
			t.Fatalf("expected caller context value to be forwarded, got %q", value)
		}
	}
}

func TestExecutionJobRepository_ClaimNextRunnableJob_SkipsCanceledBuild(t *testing.T) {
	buildRepo := NewBuildRepository()
	repo := NewExecutionJobRepository()
	repo.SetBuildRepository(buildRepo)
	now := time.Now().UTC()

	if _, err := buildRepo.Create(context.Background(), domain.Build{ID: "build-canceled", ProjectID: "project-1", Status: domain.BuildStatusCanceled, CreatedAt: now}); err != nil {
		t.Fatalf("create build failed: %v", err)
	}
	if _, err := repo.CreateJobsForBuild(context.Background(), []domain.ExecutionJob{{ID: "job-canceled", BuildID: "build-canceled", StepID: "step-canceled", NodeID: "node-canceled", Name: "canceled", StepIndex: 0, AttemptNumber: 1, Status: domain.ExecutionJobStatusQueued, ResolvedSpecJSON: "{}", CreatedAt: now}}); err != nil {
		t.Fatalf("create jobs failed: %v", err)
	}

	_, ok, err := repo.ClaimNextRunnableJob(context.Background(), repository.StepClaim{WorkerID: "worker-1", ClaimToken: "claim-1", ClaimedAt: now, LeaseExpiresAt: now.Add(time.Minute)})
	if err != nil {
		t.Fatalf("claim failed: %v", err)
	}
	if ok {
		t.Fatal("expected canceled build job to be skipped")
	}
}

func TestExecutionJobRepository_ClaimJobByStepID_SkipsNonRunningBuild(t *testing.T) {
	buildRepo := NewBuildRepository()
	repo := NewExecutionJobRepository()
	repo.SetBuildRepository(buildRepo)
	now := time.Now().UTC()

	if _, err := buildRepo.Create(context.Background(), domain.Build{ID: "build-canceled", ProjectID: "project-1", Status: domain.BuildStatusCanceled, CreatedAt: now}); err != nil {
		t.Fatalf("create build failed: %v", err)
	}
	if _, err := repo.CreateJobsForBuild(context.Background(), []domain.ExecutionJob{{ID: "job-canceled", BuildID: "build-canceled", StepID: "step-canceled", NodeID: "node-canceled", Name: "canceled", StepIndex: 0, AttemptNumber: 1, Status: domain.ExecutionJobStatusQueued, ResolvedSpecJSON: "{}", CreatedAt: now}}); err != nil {
		t.Fatalf("create jobs failed: %v", err)
	}

	job, claimed, err := repo.ClaimJobByStepID(context.Background(), "step-canceled", repository.StepClaim{WorkerID: "worker-1", ClaimToken: "claim-1", ClaimedAt: now, LeaseExpiresAt: now.Add(time.Minute)})
	if err != nil {
		t.Fatalf("claim by step failed: %v", err)
	}
	if claimed {
		t.Fatal("expected direct step job claim to skip canceled build")
	}
	if job.Status != domain.ExecutionJobStatusQueued {
		t.Fatalf("expected job to remain queued, got %q", job.Status)
	}
}

func TestExecutionJobRepository_CancelJobsForBuild_CancelsQueuedAndRunningJobs(t *testing.T) {
	repo := NewExecutionJobRepository()
	now := time.Now().UTC()
	claimToken := "claim-1"
	workerID := "worker-1"
	expiresAt := now.Add(time.Minute)
	finishedAt := now.Add(2 * time.Minute)

	if _, err := repo.CreateJobsForBuild(context.Background(), []domain.ExecutionJob{
		{ID: "job-queued", BuildID: "build-1", StepID: "step-queued", Name: "queued", StepIndex: 0, Status: domain.ExecutionJobStatusQueued, ResolvedSpecJSON: "{}", CreatedAt: now},
		{ID: "job-running", BuildID: "build-1", StepID: "step-running", Name: "running", StepIndex: 1, Status: domain.ExecutionJobStatusRunning, ClaimToken: &claimToken, ClaimedBy: &workerID, ClaimExpiresAt: &expiresAt, ResolvedSpecJSON: "{}", CreatedAt: now},
		{ID: "job-success", BuildID: "build-1", StepID: "step-success", Name: "success", StepIndex: 2, Status: domain.ExecutionJobStatusSuccess, FinishedAt: &finishedAt, ResolvedSpecJSON: "{}", CreatedAt: now},
	}); err != nil {
		t.Fatalf("create jobs failed: %v", err)
	}

	updated, err := repo.CancelJobsForBuild(context.Background(), "build-1", "operator canceled", finishedAt)
	if err != nil {
		t.Fatalf("cancel jobs failed: %v", err)
	}
	if updated != 2 {
		t.Fatalf("expected 2 updated jobs, got %d", updated)
	}

	queued, _ := repo.GetJobByID(context.Background(), "job-queued")
	running, _ := repo.GetJobByID(context.Background(), "job-running")
	success, _ := repo.GetJobByID(context.Background(), "job-success")
	if queued.Status != domain.ExecutionJobStatusCanceled || running.Status != domain.ExecutionJobStatusCanceled {
		t.Fatalf("expected queued/running jobs canceled, got %q/%q", queued.Status, running.Status)
	}
	if running.ClaimToken != nil || running.ClaimedBy != nil || running.ClaimExpiresAt != nil {
		t.Fatalf("expected running claim fields cleared, got %#v", running)
	}
	if success.Status != domain.ExecutionJobStatusSuccess {
		t.Fatalf("expected success job unchanged, got %q", success.Status)
	}
}

func TestExecutionJobRepository_CompleteJobAfterCancelDoesNotResurrectState(t *testing.T) {
	repo := NewExecutionJobRepository()
	now := time.Now().UTC()
	claimToken := "claim-1"
	workerID := "worker-1"
	expiresAt := now.Add(time.Minute)
	canceledAt := now.Add(2 * time.Minute)

	if _, err := repo.CreateJobsForBuild(context.Background(), []domain.ExecutionJob{{
		ID:               "job-race",
		BuildID:          "build-race",
		StepID:           "step-race",
		Name:             "race",
		StepIndex:        0,
		Status:           domain.ExecutionJobStatusRunning,
		ClaimToken:       &claimToken,
		ClaimedBy:        &workerID,
		ClaimExpiresAt:   &expiresAt,
		ResolvedSpecJSON: "{}",
		CreatedAt:        now,
	}}); err != nil {
		t.Fatalf("create jobs failed: %v", err)
	}

	updated, err := repo.CancelJobsForBuild(context.Background(), "build-race", "operator canceled", canceledAt)
	if err != nil {
		t.Fatalf("cancel jobs failed: %v", err)
	}
	if updated != 1 {
		t.Fatalf("expected 1 canceled job, got %d", updated)
	}

	job, outcome, err := repo.CompleteJobSuccess(context.Background(), "job-race", claimToken, now.Add(3*time.Minute), 0, []domain.ArtifactRef{{Name: "dist/app", URI: "s3://bucket/dist/app"}})
	if err != nil {
		t.Fatalf("late complete job failed: %v", err)
	}
	if outcome != repository.StepCompletionDuplicateTerminal {
		t.Fatalf("expected duplicate terminal outcome, got %q", outcome)
	}
	if job.Status != domain.ExecutionJobStatusCanceled {
		t.Fatalf("expected returned job to remain canceled, got %q", job.Status)
	}
	if job.ExitCode != nil {
		t.Fatalf("expected late exit code to be ignored, got %#v", job.ExitCode)
	}
	if len(job.OutputRefs) != 0 {
		t.Fatalf("expected late output refs to be ignored, got %#v", job.OutputRefs)
	}
}

func TestExecutionJobRepository_ImmutabilityForSpecFields(t *testing.T) {
	repo := NewExecutionJobRepository()
	now := time.Now().UTC()
	timeout := 10
	_, err := repo.CreateJobsForBuild(context.Background(), []domain.ExecutionJob{{
		ID:               "job-immut",
		BuildID:          "build-immut",
		StepID:           "step-immut",
		Name:             "immut",
		StepIndex:        0,
		Status:           domain.ExecutionJobStatusQueued,
		Image:            "alpine:3.20",
		WorkingDir:       ".",
		Command:          []string{"sh", "-c", "echo hi"},
		Environment:      map[string]string{"A": "1"},
		TimeoutSeconds:   &timeout,
		SpecVersion:      1,
		ResolvedSpecJSON: `{"command":["sh","-c","echo hi"]}`,
		CreatedAt:        now,
		Source: domain.SourceSnapshotRef{
			RepositoryURL: "https://github.com/acme/repo.git",
			CommitSHA:     "abc123",
		},
	}})
	if err != nil {
		t.Fatalf("create jobs failed: %v", err)
	}

	claim := repository.StepClaim{WorkerID: "w", ClaimToken: "c", ClaimedAt: now, LeaseExpiresAt: now.Add(time.Minute)}
	if _, _, claimErr := repo.ClaimJobByStepID(context.Background(), "step-immut", claim); claimErr != nil {
		t.Fatalf("claim failed: %v", claimErr)
	}
	if _, _, completeErr := repo.CompleteJobFailure(context.Background(), "job-immut", "c", now.Add(time.Minute), "boom", domain.ExecutionFailureKindExecution, nil, nil); completeErr != nil {
		t.Fatalf("complete failure failed: %v", completeErr)
	}

	job, err := repo.GetJobByID(context.Background(), "job-immut")
	if err != nil {
		t.Fatalf("get by id failed: %v", err)
	}
	if job.FailureKind == nil || *job.FailureKind != domain.ExecutionFailureKindExecution {
		t.Fatalf("expected execution failure kind, got %#v", job.FailureKind)
	}
	if job.Image != "alpine:3.20" {
		t.Fatalf("expected immutable image, got %q", job.Image)
	}
	if len(job.Command) != 3 || job.Command[2] != "echo hi" {
		t.Fatalf("expected immutable command, got %#v", job.Command)
	}
	if job.Source.CommitSHA != "abc123" {
		t.Fatalf("expected immutable source commit, got %q", job.Source.CommitSHA)
	}
}

// TestIsJobRunnable covers graph readiness evaluation including the root-node case.
func TestIsJobRunnable(t *testing.T) {
	successJob := domain.ExecutionJob{NodeID: "node-000", Status: domain.ExecutionJobStatusSuccess}
	runningJob := domain.ExecutionJob{NodeID: "node-001", Status: domain.ExecutionJobStatusRunning}

	latestByNode := map[string]domain.ExecutionJob{
		"node-000": successJob,
		"node-001": runningJob,
	}

	tests := []struct {
		name         string
		job          domain.ExecutionJob
		latestByNode map[string]domain.ExecutionJob
		wantRunnable bool
	}{
		{
			name:         "root node with no dependencies is immediately runnable",
			job:          domain.ExecutionJob{NodeID: "node-002", DependsOnNodeIDs: []string{}},
			latestByNode: latestByNode,
			wantRunnable: true,
		},
		{
			name:         "nil dependencies treated as root node",
			job:          domain.ExecutionJob{NodeID: "node-002", DependsOnNodeIDs: nil},
			latestByNode: latestByNode,
			wantRunnable: true,
		},
		{
			name:         "single successful dependency is runnable",
			job:          domain.ExecutionJob{NodeID: "node-003", DependsOnNodeIDs: []string{"node-000"}},
			latestByNode: latestByNode,
			wantRunnable: true,
		},
		{
			name:         "dependency still running blocks job",
			job:          domain.ExecutionJob{NodeID: "node-003", DependsOnNodeIDs: []string{"node-001"}},
			latestByNode: latestByNode,
			wantRunnable: false,
		},
		{
			name:         "unknown dependency blocks job",
			job:          domain.ExecutionJob{NodeID: "node-003", DependsOnNodeIDs: []string{"node-999"}},
			latestByNode: latestByNode,
			wantRunnable: false,
		},
		{
			name:         "multiple deps: all success is runnable",
			job:          domain.ExecutionJob{NodeID: "node-004", DependsOnNodeIDs: []string{"node-000"}},
			latestByNode: latestByNode,
			wantRunnable: true,
		},
		{
			name:         "multiple deps: one still running blocks",
			job:          domain.ExecutionJob{NodeID: "node-004", DependsOnNodeIDs: []string{"node-000", "node-001"}},
			latestByNode: latestByNode,
			wantRunnable: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := isJobRunnable(tc.job, tc.latestByNode)
			if got != tc.wantRunnable {
				t.Fatalf("isJobRunnable = %v, want %v", got, tc.wantRunnable)
			}
		})
	}
}

// TestClaimNextRunnableJob_RootNodeIsRunnable verifies that a job with no
// dependencies can be claimed from a running build without any prior completions.
func TestClaimNextRunnableJob_RootNodeIsRunnable(t *testing.T) {
	repo := NewExecutionJobRepository()
	now := time.Now().UTC()

	_, err := repo.CreateJobsForBuild(context.Background(), []domain.ExecutionJob{{
		ID:               "job-root",
		BuildID:          "build-1",
		StepID:           "step-1",
		Name:             "root",
		NodeID:           "node-000",
		DependsOnNodeIDs: []string{},
		StepIndex:        0,
		Status:           domain.ExecutionJobStatusQueued,
		ResolvedSpecJSON: "{}",
		CreatedAt:        now,
	}})
	if err != nil {
		t.Fatalf("create jobs: %v", err)
	}

	claim := repository.StepClaim{WorkerID: "w1", ClaimToken: "tok1", ClaimedAt: now, LeaseExpiresAt: now.Add(30 * time.Second)}
	job, ok, err := repo.ClaimNextRunnableJob(context.Background(), claim)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if !ok {
		t.Fatal("expected root job to be claimable")
	}
	if job.NodeID != "node-000" {
		t.Fatalf("expected node-000, got %q", job.NodeID)
	}
}

// TestClaimNextRunnableJob_ParallelFanOut verifies that after a shared upstream
// dependency completes, all parallel fan-out jobs become claimable independently.
func TestClaimNextRunnableJob_ParallelFanOut(t *testing.T) {
	repo := NewExecutionJobRepository()
	now := time.Now().UTC()

	// node-000 is the gate step; node-001 and node-002 are parallel and both depend on it.
	_, err := repo.CreateJobsForBuild(context.Background(), []domain.ExecutionJob{
		{
			ID:               "job-gate",
			BuildID:          "build-2",
			StepID:           "step-gate",
			Name:             "gate",
			NodeID:           "node-000",
			DependsOnNodeIDs: []string{},
			StepIndex:        0,
			Status:           domain.ExecutionJobStatusQueued,
			ResolvedSpecJSON: "{}",
			CreatedAt:        now,
		},
		{
			ID:               "job-parallel-a",
			BuildID:          "build-2",
			StepID:           "step-a",
			Name:             "parallel-a",
			NodeID:           "node-001",
			DependsOnNodeIDs: []string{"node-000"},
			StepIndex:        1,
			Status:           domain.ExecutionJobStatusQueued,
			ResolvedSpecJSON: "{}",
			CreatedAt:        now,
		},
		{
			ID:               "job-parallel-b",
			BuildID:          "build-2",
			StepID:           "step-b",
			Name:             "parallel-b",
			NodeID:           "node-002",
			DependsOnNodeIDs: []string{"node-000"},
			StepIndex:        2,
			Status:           domain.ExecutionJobStatusQueued,
			ResolvedSpecJSON: "{}",
			CreatedAt:        now,
		},
	})
	if err != nil {
		t.Fatalf("create jobs: %v", err)
	}

	// Only the gate step is claimable initially.
	claim1 := repository.StepClaim{WorkerID: "w1", ClaimToken: "tok-gate", ClaimedAt: now, LeaseExpiresAt: now.Add(30 * time.Second)}
	gateJob, ok, err := repo.ClaimNextRunnableJob(context.Background(), claim1)
	if err != nil {
		t.Fatalf("claim gate: %v", err)
	}
	if !ok {
		t.Fatal("expected gate job to be claimable")
	}
	if gateJob.NodeID != "node-000" {
		t.Fatalf("expected node-000, got %q", gateJob.NodeID)
	}

	// Neither parallel job is claimable while gate is still running.
	claim2 := repository.StepClaim{WorkerID: "w2", ClaimToken: "tok-a", ClaimedAt: now, LeaseExpiresAt: now.Add(30 * time.Second)}
	_, blockedOK, err := repo.ClaimNextRunnableJob(context.Background(), claim2)
	if err != nil {
		t.Fatalf("claim while blocked: %v", err)
	}
	if blockedOK {
		t.Fatal("expected parallel jobs to be blocked while gate is running")
	}

	// Complete the gate job.
	_, outcome, err := repo.CompleteJobSuccess(context.Background(), "job-gate", "tok-gate", now.Add(time.Minute), 0, nil)
	if err != nil {
		t.Fatalf("complete gate: %v", err)
	}
	if outcome != repository.StepCompletionCompleted {
		t.Fatalf("expected completed outcome, got %q", outcome)
	}

	// After gate success, both parallel jobs should be independently claimable.
	claimA := repository.StepClaim{WorkerID: "w2", ClaimToken: "tok-a2", ClaimedAt: now, LeaseExpiresAt: now.Add(30 * time.Second)}
	jobA, okA, err := repo.ClaimNextRunnableJob(context.Background(), claimA)
	if err != nil {
		t.Fatalf("claim parallel-a: %v", err)
	}
	if !okA {
		t.Fatal("expected parallel-a to be claimable after gate success")
	}

	claimB := repository.StepClaim{WorkerID: "w3", ClaimToken: "tok-b2", ClaimedAt: now, LeaseExpiresAt: now.Add(30 * time.Second)}
	jobB, okB, err := repo.ClaimNextRunnableJob(context.Background(), claimB)
	if err != nil {
		t.Fatalf("claim parallel-b: %v", err)
	}
	if !okB {
		t.Fatal("expected parallel-b to be claimable after gate success")
	}

	// Both fan-out jobs were claimed concurrently and their NodeIDs are distinct.
	if jobA.NodeID == jobB.NodeID {
		t.Fatalf("expected distinct node IDs for parallel jobs, both got %q", jobA.NodeID)
	}
	parallelIDs := map[string]bool{jobA.NodeID: true, jobB.NodeID: true}
	if !parallelIDs["node-001"] || !parallelIDs["node-002"] {
		t.Fatalf("expected node-001 and node-002 claimed, got %q and %q", jobA.NodeID, jobB.NodeID)
	}
}

func TestClaimNextRunnableJob_GroupBarrierRequiresAllGroupSuccess(t *testing.T) {
	repo := NewExecutionJobRepository()
	now := time.Now().UTC()

	_, err := repo.CreateJobsForBuild(context.Background(), []domain.ExecutionJob{
		{
			ID:               "job-root",
			BuildID:          "build-3",
			StepID:           "step-root",
			Name:             "root",
			NodeID:           "node-000",
			DependsOnNodeIDs: []string{},
			StepIndex:        0,
			Status:           domain.ExecutionJobStatusQueued,
			ResolvedSpecJSON: "{}",
			CreatedAt:        now,
		},
		{
			ID:               "job-group-a",
			BuildID:          "build-3",
			StepID:           "step-a",
			Name:             "group-a",
			NodeID:           "node-100",
			DependsOnNodeIDs: []string{"node-000"},
			StepIndex:        1,
			Status:           domain.ExecutionJobStatusQueued,
			ResolvedSpecJSON: "{}",
			CreatedAt:        now,
		},
		{
			ID:               "job-group-b",
			BuildID:          "build-3",
			StepID:           "step-b",
			Name:             "group-b",
			NodeID:           "node-101",
			DependsOnNodeIDs: []string{"node-000"},
			StepIndex:        2,
			Status:           domain.ExecutionJobStatusQueued,
			ResolvedSpecJSON: "{}",
			CreatedAt:        now,
		},
		{
			ID:               "job-downstream",
			BuildID:          "build-3",
			StepID:           "step-down",
			Name:             "downstream",
			NodeID:           "node-200",
			DependsOnNodeIDs: []string{"node-100", "node-101"},
			StepIndex:        3,
			Status:           domain.ExecutionJobStatusQueued,
			ResolvedSpecJSON: "{}",
			CreatedAt:        now,
		},
	})
	if err != nil {
		t.Fatalf("create jobs: %v", err)
	}

	claimRoot := repository.StepClaim{WorkerID: "w-root", ClaimToken: "tok-root", ClaimedAt: now, LeaseExpiresAt: now.Add(30 * time.Second)}
	root, ok, err := repo.ClaimNextRunnableJob(context.Background(), claimRoot)
	if err != nil {
		t.Fatalf("claim root: %v", err)
	}
	if !ok || root.NodeID != "node-000" {
		t.Fatalf("expected root node claim, got ok=%v node=%q", ok, root.NodeID)
	}
	if _, outcome, completeErr := repo.CompleteJobSuccess(context.Background(), root.ID, "tok-root", now.Add(time.Minute), 0, nil); completeErr != nil {
		t.Fatalf("complete root: %v", completeErr)
	} else if outcome != repository.StepCompletionCompleted {
		t.Fatalf("expected completed root outcome, got %q", outcome)
	}

	claimA := repository.StepClaim{WorkerID: "w-a", ClaimToken: "tok-a", ClaimedAt: now, LeaseExpiresAt: now.Add(30 * time.Second)}
	jobA, okA, err := repo.ClaimNextRunnableJob(context.Background(), claimA)
	if err != nil {
		t.Fatalf("claim group a: %v", err)
	}
	if !okA {
		t.Fatal("expected first grouped step to be claimable")
	}

	claimB := repository.StepClaim{WorkerID: "w-b", ClaimToken: "tok-b", ClaimedAt: now, LeaseExpiresAt: now.Add(30 * time.Second)}
	jobB, okB, err := repo.ClaimNextRunnableJob(context.Background(), claimB)
	if err != nil {
		t.Fatalf("claim group b: %v", err)
	}
	if !okB {
		t.Fatal("expected second grouped step to be claimable")
	}

	if jobA.NodeID == "node-200" || jobB.NodeID == "node-200" {
		t.Fatalf("expected only group steps to be claimable, got nodes %q and %q", jobA.NodeID, jobB.NodeID)
	}

	if _, blocked, blockedErr := repo.ClaimNextRunnableJob(context.Background(), repository.StepClaim{WorkerID: "w-x", ClaimToken: "tok-x", ClaimedAt: now, LeaseExpiresAt: now.Add(30 * time.Second)}); blockedErr != nil {
		t.Fatalf("claim while group running: %v", blockedErr)
	} else if blocked {
		t.Fatal("expected downstream barrier to block while group is still running")
	}

	if _, outcome, completeErr := repo.CompleteJobSuccess(context.Background(), jobA.ID, "tok-a", now.Add(2*time.Minute), 0, nil); completeErr != nil {
		t.Fatalf("complete group a: %v", completeErr)
	} else if outcome != repository.StepCompletionCompleted {
		t.Fatalf("expected completed group a outcome, got %q", outcome)
	}

	if _, blocked, blockedErr := repo.ClaimNextRunnableJob(context.Background(), repository.StepClaim{WorkerID: "w-y", ClaimToken: "tok-y", ClaimedAt: now, LeaseExpiresAt: now.Add(30 * time.Second)}); blockedErr != nil {
		t.Fatalf("claim while one group member pending completion: %v", blockedErr)
	} else if blocked {
		t.Fatal("expected downstream barrier to wait for all group steps")
	}

	if _, outcome, completeErr := repo.CompleteJobSuccess(context.Background(), jobB.ID, "tok-b", now.Add(2*time.Minute), 0, nil); completeErr != nil {
		t.Fatalf("complete group b: %v", completeErr)
	} else if outcome != repository.StepCompletionCompleted {
		t.Fatalf("expected completed group b outcome, got %q", outcome)
	}

	downstream, downstreamOK, downstreamErr := repo.ClaimNextRunnableJob(context.Background(), repository.StepClaim{WorkerID: "w-d", ClaimToken: "tok-d", ClaimedAt: now, LeaseExpiresAt: now.Add(30 * time.Second)})
	if downstreamErr != nil {
		t.Fatalf("claim downstream: %v", downstreamErr)
	}
	if !downstreamOK {
		t.Fatal("expected downstream step to become runnable once group fully succeeds")
	}
	if downstream.NodeID != "node-200" {
		t.Fatalf("expected downstream node-200, got %q", downstream.NodeID)
	}
}

func TestClaimNextRunnableJob_GroupFailureBlocksDownstream(t *testing.T) {
	repo := NewExecutionJobRepository()
	now := time.Now().UTC()

	_, err := repo.CreateJobsForBuild(context.Background(), []domain.ExecutionJob{
		{ID: "job-root", BuildID: "build-4", StepID: "step-root", Name: "root", NodeID: "node-000", DependsOnNodeIDs: []string{}, StepIndex: 0, Status: domain.ExecutionJobStatusQueued, ResolvedSpecJSON: "{}", CreatedAt: now},
		{ID: "job-group-a", BuildID: "build-4", StepID: "step-a", Name: "group-a", NodeID: "node-100", DependsOnNodeIDs: []string{"node-000"}, StepIndex: 1, Status: domain.ExecutionJobStatusQueued, ResolvedSpecJSON: "{}", CreatedAt: now},
		{ID: "job-group-b", BuildID: "build-4", StepID: "step-b", Name: "group-b", NodeID: "node-101", DependsOnNodeIDs: []string{"node-000"}, StepIndex: 2, Status: domain.ExecutionJobStatusQueued, ResolvedSpecJSON: "{}", CreatedAt: now},
		{ID: "job-downstream", BuildID: "build-4", StepID: "step-down", Name: "downstream", NodeID: "node-200", DependsOnNodeIDs: []string{"node-100", "node-101"}, StepIndex: 3, Status: domain.ExecutionJobStatusQueued, ResolvedSpecJSON: "{}", CreatedAt: now},
	})
	if err != nil {
		t.Fatalf("create jobs: %v", err)
	}

	root, ok, claimErr := repo.ClaimNextRunnableJob(context.Background(), repository.StepClaim{WorkerID: "w-root", ClaimToken: "tok-root", ClaimedAt: now, LeaseExpiresAt: now.Add(30 * time.Second)})
	if claimErr != nil {
		t.Fatalf("claim root: %v", claimErr)
	}
	if !ok {
		t.Fatal("expected root claim")
	}
	if _, outcome, completeErr := repo.CompleteJobSuccess(context.Background(), root.ID, "tok-root", now.Add(time.Minute), 0, nil); completeErr != nil {
		t.Fatalf("complete root: %v", completeErr)
	} else if outcome != repository.StepCompletionCompleted {
		t.Fatalf("expected completed root outcome, got %q", outcome)
	}

	jobA, okA, errA := repo.ClaimNextRunnableJob(context.Background(), repository.StepClaim{WorkerID: "w-a", ClaimToken: "tok-a", ClaimedAt: now, LeaseExpiresAt: now.Add(30 * time.Second)})
	if errA != nil || !okA {
		t.Fatalf("expected group a claim, ok=%v err=%v", okA, errA)
	}
	jobB, okB, errB := repo.ClaimNextRunnableJob(context.Background(), repository.StepClaim{WorkerID: "w-b", ClaimToken: "tok-b", ClaimedAt: now, LeaseExpiresAt: now.Add(30 * time.Second)})
	if errB != nil || !okB {
		t.Fatalf("expected group b claim, ok=%v err=%v", okB, errB)
	}

	if _, outcome, completeErr := repo.CompleteJobSuccess(context.Background(), jobA.ID, "tok-a", now.Add(2*time.Minute), 0, nil); completeErr != nil {
		t.Fatalf("complete group a: %v", completeErr)
	} else if outcome != repository.StepCompletionCompleted {
		t.Fatalf("expected completed group a outcome, got %q", outcome)
	}

	if _, outcome, completeErr := repo.CompleteJobFailure(context.Background(), jobB.ID, "tok-b", now.Add(2*time.Minute), "intentional group failure", domain.ExecutionFailureKindExecution, nil, nil); completeErr != nil {
		t.Fatalf("complete group b failure: %v", completeErr)
	} else if outcome != repository.StepCompletionCompleted {
		t.Fatalf("expected completed group b failure outcome, got %q", outcome)
	}

	if _, blocked, blockedErr := repo.ClaimNextRunnableJob(context.Background(), repository.StepClaim{WorkerID: "w-d", ClaimToken: "tok-d", ClaimedAt: now, LeaseExpiresAt: now.Add(30 * time.Second)}); blockedErr != nil {
		t.Fatalf("claim downstream after group failure: %v", blockedErr)
	} else if blocked {
		t.Fatal("expected downstream step to remain blocked after group failure")
	}
}
