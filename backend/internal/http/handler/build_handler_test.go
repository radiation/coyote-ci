package handler

// Core BuildHandler tests.

// Endpoint-focused pipeline/repo/artifact tests live in build_handler_endpoints_test.go.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/radiation/coyote-ci/backend/internal/api"
	"github.com/radiation/coyote-ci/backend/internal/auth"
	"github.com/radiation/coyote-ci/backend/internal/domain"
	"github.com/radiation/coyote-ci/backend/internal/logs"
	"github.com/radiation/coyote-ci/backend/internal/repository"
	repositorymemory "github.com/radiation/coyote-ci/backend/internal/repository/memory"
	"github.com/radiation/coyote-ci/backend/internal/service"
	buildsvc "github.com/radiation/coyote-ci/backend/internal/service/build"
)

type noopSCMBuildReporter struct{}

func (noopSCMBuildReporter) NotifyBuildStatus(context.Context, domain.Build) error { return nil }

type failingSCMStatusDeliveryRepo struct {
	err error
}

func (r *failingSCMStatusDeliveryRepo) AcquireForDelivery(context.Context, repository.SCMStatusDeliveryClaimInput) (repository.SCMStatusDeliveryClaimResult, error) {
	return repository.SCMStatusDeliveryClaimResult{}, nil
}

func (r *failingSCMStatusDeliveryRepo) ListRecoverable(context.Context, repository.SCMStatusDeliveryRecoverableScanInput) ([]domain.SCMStatusDelivery, error) {
	return nil, nil
}

func (r *failingSCMStatusDeliveryRepo) MarkSent(context.Context, repository.SCMStatusDeliveryMarkSentInput) (repository.SCMStatusDeliveryUpdateResult, error) {
	return repository.SCMStatusDeliveryUpdateResult{}, nil
}

func (r *failingSCMStatusDeliveryRepo) RecordRetryableFailure(context.Context, repository.SCMStatusDeliveryRecordFailureInput) (repository.SCMStatusDeliveryUpdateResult, error) {
	return repository.SCMStatusDeliveryUpdateResult{}, nil
}

func (r *failingSCMStatusDeliveryRepo) RecordPermanentFailure(context.Context, repository.SCMStatusDeliveryRecordFailureInput) (repository.SCMStatusDeliveryUpdateResult, error) {
	return repository.SCMStatusDeliveryUpdateResult{}, nil
}

func (r *failingSCMStatusDeliveryRepo) RecordExhaustedFailure(context.Context, repository.SCMStatusDeliveryRecordFailureInput) (repository.SCMStatusDeliveryUpdateResult, error) {
	return repository.SCMStatusDeliveryUpdateResult{}, nil
}

func (r *failingSCMStatusDeliveryRepo) MarkSuperseded(context.Context, repository.SCMStatusDeliveryMarkSupersededInput) (repository.SCMStatusDeliveryUpdateResult, error) {
	return repository.SCMStatusDeliveryUpdateResult{}, nil
}

func (r *failingSCMStatusDeliveryRepo) GetBuildContext(context.Context, string, string, string, string) (string, error) {
	return "", r.err
}

func (r *failingSCMStatusDeliveryRepo) GetByKey(context.Context, string, string, string, string, string) (domain.SCMStatusDelivery, error) {
	return domain.SCMStatusDelivery{}, r.err
}

func (r *failingSCMStatusDeliveryRepo) GetByRepositoryIdentity(context.Context, string, string, string, string) (domain.SCMStatusDelivery, error) {
	return domain.SCMStatusDelivery{}, r.err
}

const createBuildTestProjectID = "11111111-1111-1111-1111-111111111111"

type trackingProjectRepo struct {
	repositorymemory.ProjectRepository
	listCalls     int
	getByIDsCalls int
	lastIDs       []string
}

func newTrackingProjectRepo(jobRepo repository.JobRepository) *trackingProjectRepo {
	return &trackingProjectRepo{ProjectRepository: *repositorymemory.NewProjectRepository(jobRepo)}
}

func (r *trackingProjectRepo) List(ctx context.Context) ([]domain.Project, error) {
	r.listCalls++
	return r.ProjectRepository.List(ctx)
}

func (r *trackingProjectRepo) GetByIDs(ctx context.Context, ids []string) ([]domain.Project, error) {
	r.getByIDsCalls++
	r.lastIDs = append([]string(nil), ids...)
	return r.ProjectRepository.GetByIDs(ctx, ids)
}

type fakeRepo struct {
	build        domain.Build
	builds       map[string]domain.Build
	steps        map[string][]domain.BuildStep
	listParams   []repository.ListParams
	queueEntries []domain.QueueEntry
	queueParams  []repository.QueueListParams
	createErr    error
	getErr       error
	updateErr    error
}

type failingProjectRepo struct {
	getBySlugErr error
}

func (r *failingProjectRepo) Create(_ context.Context, project domain.Project) (domain.Project, error) {
	return project, nil
}

func (r *failingProjectRepo) GetByID(_ context.Context, id string) (domain.Project, error) {
	return domain.Project{ID: id}, nil
}

func (r *failingProjectRepo) GetByIDs(_ context.Context, _ []string) ([]domain.Project, error) {
	return nil, nil
}

func (r *failingProjectRepo) GetBySlug(_ context.Context, _ string) (domain.Project, error) {
	return domain.Project{}, r.getBySlugErr
}

func (r *failingProjectRepo) List(_ context.Context) ([]domain.Project, error) {
	return nil, nil
}

func (r *failingProjectRepo) Update(_ context.Context, project domain.Project) (domain.Project, error) {
	return project, nil
}

func (r *failingProjectRepo) Delete(_ context.Context, _ string) error {
	return nil
}

type fakeArtifactRepo struct {
	artifactsByBuild map[string][]domain.BuildArtifact
	listByBuildErr   error
	listByBuildErrs  []error
}

func (r *fakeArtifactRepo) Create(_ context.Context, artifact domain.BuildArtifact) (domain.BuildArtifact, error) {
	if r.artifactsByBuild == nil {
		r.artifactsByBuild = map[string][]domain.BuildArtifact{}
	}
	r.artifactsByBuild[artifact.BuildID] = append(r.artifactsByBuild[artifact.BuildID], artifact)
	return artifact, nil
}

func (r *fakeArtifactRepo) ListByBuildID(_ context.Context, buildID string) ([]domain.BuildArtifact, error) {
	if len(r.listByBuildErrs) > 0 {
		err := r.listByBuildErrs[0]
		r.listByBuildErrs = r.listByBuildErrs[1:]
		if err != nil {
			return nil, err
		}
	}
	if r.listByBuildErr != nil {
		return nil, r.listByBuildErr
	}
	items := r.artifactsByBuild[buildID]
	sort.Slice(items, func(i, j int) bool {
		if items[i].CreatedAt.Equal(items[j].CreatedAt) {
			return items[i].ID < items[j].ID
		}
		return items[i].CreatedAt.Before(items[j].CreatedAt)
	})
	out := make([]domain.BuildArtifact, len(items))
	copy(out, items)
	return out, nil
}

type erroringArtifactTriggerJobRepo struct {
	*repositorymemory.JobRepository
	getByIDsErr error
}

func (r *erroringArtifactTriggerJobRepo) GetByIDs(_ context.Context, _ []string) ([]domain.Job, error) {
	return nil, r.getByIDsErr
}

func (r *fakeArtifactRepo) Browse(_ context.Context, _ repository.BrowseArtifactsParams) ([]domain.ArtifactBrowseRecord, error) {
	return nil, nil
}

func (r *fakeArtifactRepo) ListCatalog(_ context.Context, _ repository.ArtifactCatalogParams) ([]domain.ArtifactRecord, error) {
	return nil, nil
}

func (r *fakeArtifactRepo) GetCatalogByID(_ context.Context, artifactID string) (domain.ArtifactRecord, error) {
	for buildID, items := range r.artifactsByBuild {
		for _, item := range items {
			if item.ID == artifactID {
				return domain.ArtifactRecord{
					Artifact: item,
					Build:    domain.Build{ID: buildID},
				}, nil
			}
		}
	}
	return domain.ArtifactRecord{}, repository.ErrArtifactNotFound
}

func (r *fakeArtifactRepo) GetByID(_ context.Context, buildID string, artifactID string) (domain.BuildArtifact, error) {
	for _, item := range r.artifactsByBuild[buildID] {
		if item.ID == artifactID {
			return item, nil
		}
	}
	return domain.BuildArtifact{}, repository.ErrArtifactNotFound
}

func (r *fakeArtifactRepo) ListByStepID(_ context.Context, stepID string) ([]domain.BuildArtifact, error) {
	var out []domain.BuildArtifact
	for _, items := range r.artifactsByBuild {
		for _, item := range items {
			if item.StepID != nil && *item.StepID == stepID {
				out = append(out, item)
			}
		}
	}
	return out, nil
}

func (r *fakeRepo) Create(_ context.Context, build domain.Build) (domain.Build, error) {
	if r.createErr != nil {
		return domain.Build{}, r.createErr
	}
	if r.builds == nil {
		r.builds = map[string]domain.Build{}
	}
	r.builds[build.ID] = build
	r.build = build
	return build, nil
}

func (r *fakeRepo) CreateQueuedBuild(_ context.Context, build domain.Build, steps []domain.BuildStep) (domain.Build, error) {
	if r.createErr != nil {
		return domain.Build{}, r.createErr
	}
	if r.builds == nil {
		r.builds = map[string]domain.Build{}
	}
	if r.steps == nil {
		r.steps = map[string][]domain.BuildStep{}
	}

	build.Status = domain.BuildStatusQueued
	r.builds[build.ID] = build
	r.steps[build.ID] = append([]domain.BuildStep(nil), steps...)
	r.build = build

	return build, nil
}

func (r *fakeRepo) List(_ context.Context) ([]domain.Build, error) {
	builds := make([]domain.Build, 0, len(r.builds))
	for _, build := range r.builds {
		builds = append(builds, build)
	}
	if len(builds) == 0 && r.build.ID != "" {
		builds = append(builds, r.build)
	}
	return builds, nil
}

func (r *fakeRepo) ListActive(ctx context.Context) ([]domain.Build, error) {
	builds, err := r.List(ctx)
	if err != nil {
		return nil, err
	}
	active := make([]domain.Build, 0, len(builds))
	for _, build := range builds {
		if build.Status != domain.BuildStatusPreparing && build.Status != domain.BuildStatusQueued && build.Status != domain.BuildStatusRunning {
			continue
		}
		active = append(active, build)
	}
	return active, nil
}

func (r *fakeRepo) ListPaged(ctx context.Context, params repository.ListParams) ([]domain.Build, error) {
	r.listParams = append(r.listParams, params)
	return r.List(ctx)
}

func (r *fakeRepo) ListQueue(ctx context.Context, params repository.QueueListParams) ([]domain.QueueEntry, error) {
	r.queueParams = append(r.queueParams, params)
	if r.queueEntries != nil {
		entries := make([]domain.QueueEntry, 0, len(r.queueEntries))
		for _, entry := range r.queueEntries {
			if params.ProjectID != "" && entry.Build.ProjectID != params.ProjectID {
				continue
			}
			if params.Status != "" && string(entry.Build.Status) != params.Status {
				continue
			}
			entries = append(entries, entry)
		}
		return entries, nil
	}
	builds, err := r.ListPaged(ctx, repository.ListParams{ProjectID: params.ProjectID})
	if err != nil {
		return nil, err
	}
	entries := make([]domain.QueueEntry, 0, len(builds))
	for _, build := range builds {
		if params.Status != "" && string(build.Status) != params.Status {
			continue
		}
		entries = append(entries, domain.QueueEntry{Build: build})
	}
	return entries, nil
}

func (r *fakeRepo) ListByJobID(_ context.Context, jobID string) ([]domain.Build, error) {
	builds := make([]domain.Build, 0)
	for _, build := range r.builds {
		if build.JobID != nil && *build.JobID == jobID {
			builds = append(builds, build)
		}
	}
	return builds, nil
}

func (r *fakeRepo) ListLatestByJobIDs(_ context.Context, jobIDs []string) (map[string]domain.Build, error) {
	latest := make(map[string]domain.Build)
	if len(jobIDs) == 0 {
		return latest, nil
	}
	wanted := make(map[string]struct{}, len(jobIDs))
	for _, jobID := range jobIDs {
		if strings.TrimSpace(jobID) == "" {
			continue
		}
		wanted[jobID] = struct{}{}
	}
	for _, build := range r.builds {
		if build.JobID == nil {
			continue
		}
		jobID := *build.JobID
		if _, ok := wanted[jobID]; !ok {
			continue
		}
		existing, exists := latest[jobID]
		if !exists || build.CreatedAt.After(existing.CreatedAt) || (build.CreatedAt.Equal(existing.CreatedAt) && build.ID < existing.ID) {
			latest[jobID] = build
		}
	}
	if len(latest) == 0 && r.build.ID != "" && r.build.JobID != nil {
		jobID := *r.build.JobID
		if _, ok := wanted[jobID]; ok {
			latest[jobID] = r.build
		}
	}
	return latest, nil
}

func (r *fakeRepo) GetByID(_ context.Context, id string) (domain.Build, error) {
	if r.getErr != nil {
		return domain.Build{}, r.getErr
	}
	if r.builds != nil {
		b, ok := r.builds[id]
		if !ok {
			return domain.Build{}, repository.ErrBuildNotFound
		}
		return b, nil
	}
	if r.build.ID == "" || r.build.ID != id {
		return domain.Build{}, repository.ErrBuildNotFound
	}
	return r.build, nil
}

func (r *fakeRepo) SetApplicationVersionIfUnset(_ context.Context, id string, version string) (domain.Build, error) {
	build, err := r.GetByID(context.Background(), id)
	if err != nil {
		return domain.Build{}, err
	}
	trimmed := strings.TrimSpace(version)
	if build.ApplicationVersion != nil && *build.ApplicationVersion != trimmed {
		return domain.Build{}, repository.ErrApplicationVersionConflict
	}
	build.ApplicationVersion = &trimmed
	if r.builds == nil {
		r.build = build
	} else {
		r.builds[id] = build
	}
	return build, nil
}

func (r *fakeRepo) UpdateStatus(_ context.Context, id string, status domain.BuildStatus, errorMessage *string) (domain.Build, error) {
	if r.updateErr != nil {
		return domain.Build{}, r.updateErr
	}
	b, err := r.GetByID(context.Background(), id)
	if err != nil {
		return domain.Build{}, err
	}
	b.Status = status
	b.ErrorMessage = errorMessage
	if r.builds == nil {
		r.build = b
	} else {
		r.builds[id] = b
	}
	return b, nil
}

func (r *fakeRepo) QueueBuild(ctx context.Context, id string, steps []domain.BuildStep) (domain.Build, error) {
	if r.steps == nil {
		r.steps = map[string][]domain.BuildStep{}
	}
	r.steps[id] = append([]domain.BuildStep(nil), steps...)
	return r.UpdateStatus(ctx, id, domain.BuildStatusQueued, nil)
}

func (r *fakeRepo) UpdateSourceCommitSHA(_ context.Context, id string, commitSHA string) (domain.Build, error) {
	return r.UpdateSourceProvenance(context.Background(), id, repository.SourceProvenanceUpdate{CommitSHA: commitSHA})
}

func (r *fakeRepo) UpdateSourceProvenance(_ context.Context, id string, update repository.SourceProvenanceUpdate) (domain.Build, error) {
	b, err := r.GetByID(context.Background(), id)
	if err != nil {
		return domain.Build{}, err
	}

	trimmed := strings.TrimSpace(update.CommitSHA)
	if trimmed == "" {
		b.CommitSHA = nil
	} else {
		b.CommitSHA = &trimmed
	}
	b.SourceAuthorName = readOptionalStringPtr(update.AuthorName)
	b.SourceAuthorEmail = readOptionalStringPtr(update.AuthorEmail)
	b.SourceCommitterName = readOptionalStringPtr(update.CommitterName)
	b.SourceCommitterEmail = readOptionalStringPtr(update.CommitterEmail)
	b.Source = domain.NewSourceSpec(readOptionalString(b.RepoURL), readOptionalString(b.Ref), readOptionalString(b.CommitSHA))

	if r.builds == nil {
		r.build = b
	} else {
		r.builds[id] = b
	}
	return b, nil
}

func (r *fakeRepo) UpdateImageExecution(_ context.Context, id string, requestedRef *string, resolvedRef *string, sourceKind domain.ImageSourceKind, managedImageID *string, managedImageVersionID *string) (domain.Build, error) {
	b, err := r.GetByID(context.Background(), id)
	if err != nil {
		return domain.Build{}, err
	}

	b.RequestedImageRef = requestedRef
	b.ResolvedImageRef = resolvedRef
	b.ImageSourceKind = sourceKind
	b.ManagedImageID = managedImageID
	b.ManagedImageVersionID = managedImageVersionID

	if r.builds == nil {
		r.build = b
	} else {
		r.builds[id] = b
	}
	return b, nil
}

func (r *fakeRepo) GetStepsByBuildID(_ context.Context, buildID string) ([]domain.BuildStep, error) {
	if _, err := r.GetByID(context.Background(), buildID); err != nil {
		return nil, err
	}

	steps := r.steps[buildID]
	out := make([]domain.BuildStep, len(steps))
	copy(out, steps)
	return out, nil
}

func readOptionalString(value *string) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(*value)
}

func readOptionalStringPtr(value string) *string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

func (r *fakeRepo) ClaimStepIfPending(_ context.Context, buildID string, stepIndex int, _ *string, startedAt time.Time) (domain.BuildStep, bool, error) {
	steps := r.steps[buildID]
	for idx := range steps {
		if steps[idx].StepIndex != stepIndex {
			continue
		}
		if steps[idx].Status != domain.BuildStepStatusPending {
			return domain.BuildStep{}, false, nil
		}
		steps[idx].Status = domain.BuildStepStatusRunning
		steps[idx].StartedAt = &startedAt
		r.steps[buildID] = steps
		return steps[idx], true, nil
	}

	return domain.BuildStep{}, false, repository.ErrBuildNotFound
}

func (r *fakeRepo) ClaimPendingStep(_ context.Context, buildID string, stepIndex int, claim repository.StepClaim) (domain.BuildStep, bool, error) {
	steps := r.steps[buildID]
	for idx := range steps {
		if steps[idx].StepIndex != stepIndex {
			continue
		}
		if steps[idx].Status != domain.BuildStepStatusPending {
			return domain.BuildStep{}, false, nil
		}
		steps[idx].Status = domain.BuildStepStatusRunning
		steps[idx].WorkerID = &claim.WorkerID
		steps[idx].ClaimToken = &claim.ClaimToken
		steps[idx].ClaimedAt = &claim.ClaimedAt
		steps[idx].LeaseExpiresAt = &claim.LeaseExpiresAt
		steps[idx].StartedAt = &claim.ClaimedAt
		r.steps[buildID] = steps
		return steps[idx], true, nil
	}

	return domain.BuildStep{}, false, repository.ErrBuildNotFound
}

func (r *fakeRepo) ReclaimExpiredStep(_ context.Context, buildID string, stepIndex int, reclaimBefore time.Time, claim repository.StepClaim) (domain.BuildStep, bool, error) {
	steps := r.steps[buildID]
	for idx := range steps {
		if steps[idx].StepIndex != stepIndex {
			continue
		}
		if steps[idx].Status != domain.BuildStepStatusRunning {
			return domain.BuildStep{}, false, nil
		}
		if steps[idx].LeaseExpiresAt == nil || steps[idx].LeaseExpiresAt.After(reclaimBefore) {
			return domain.BuildStep{}, false, nil
		}
		steps[idx].WorkerID = &claim.WorkerID
		steps[idx].ClaimToken = &claim.ClaimToken
		steps[idx].ClaimedAt = &claim.ClaimedAt
		steps[idx].LeaseExpiresAt = &claim.LeaseExpiresAt
		r.steps[buildID] = steps
		return steps[idx], true, nil
	}

	return domain.BuildStep{}, false, repository.ErrBuildNotFound
}

func (r *fakeRepo) RenewStepLease(_ context.Context, buildID string, stepIndex int, claimToken string, leaseExpiresAt time.Time) (domain.BuildStep, repository.StepCompletionOutcome, error) {
	steps := r.steps[buildID]
	for idx := range steps {
		if steps[idx].StepIndex != stepIndex {
			continue
		}
		if domain.IsTerminalStepStatus(steps[idx].Status) {
			return steps[idx], repository.StepCompletionDuplicateTerminal, nil
		}
		if steps[idx].Status != domain.BuildStepStatusRunning {
			return domain.BuildStep{}, repository.StepCompletionInvalidTransition, nil
		}
		if steps[idx].ClaimToken == nil || *steps[idx].ClaimToken != claimToken {
			return steps[idx], repository.StepCompletionStaleClaim, nil
		}
		steps[idx].LeaseExpiresAt = &leaseExpiresAt
		r.steps[buildID] = steps
		return steps[idx], repository.StepCompletionCompleted, nil
	}

	return domain.BuildStep{}, repository.StepCompletionInvalidTransition, repository.ErrBuildNotFound
}

func (r *fakeRepo) UpdateStepByIndex(_ context.Context, buildID string, stepIndex int, update repository.StepUpdate) (domain.BuildStep, error) {
	if r.steps == nil {
		return domain.BuildStep{}, repository.ErrBuildNotFound
	}

	steps := r.steps[buildID]
	for i := range steps {
		if steps[i].StepIndex != stepIndex {
			continue
		}
		steps[i].Status = update.Status
		if update.StartedAt != nil {
			steps[i].StartedAt = update.StartedAt
		}
		if update.FinishedAt != nil {
			steps[i].FinishedAt = update.FinishedAt
		}
		r.steps[buildID] = steps
		return steps[i], nil
	}

	return domain.BuildStep{}, repository.ErrBuildNotFound
}

func (r *fakeRepo) CompleteStepIfRunning(_ context.Context, buildID string, stepIndex int, update repository.StepUpdate) (domain.BuildStep, bool, error) {
	if r.steps == nil {
		return domain.BuildStep{}, false, repository.ErrBuildNotFound
	}

	steps := r.steps[buildID]
	for i := range steps {
		if steps[i].StepIndex != stepIndex {
			continue
		}
		if steps[i].Status != domain.BuildStepStatusRunning {
			return steps[i], false, nil
		}
		steps[i].Status = update.Status
		if update.StartedAt != nil {
			steps[i].StartedAt = update.StartedAt
		}
		if update.FinishedAt != nil {
			steps[i].FinishedAt = update.FinishedAt
		}
		if update.ExitCode != nil {
			steps[i].ExitCode = update.ExitCode
		}
		if update.Stdout != nil {
			steps[i].Stdout = update.Stdout
		}
		if update.Stderr != nil {
			steps[i].Stderr = update.Stderr
		}
		if update.ErrorMessage != nil {
			steps[i].ErrorMessage = update.ErrorMessage
		}
		r.steps[buildID] = steps
		return steps[i], true, nil
	}

	return domain.BuildStep{}, false, repository.ErrBuildNotFound
}

func TestBuildHandler_GetBuildSteps_IncludesLinkedJobMetadata(t *testing.T) {
	repo := &fakeRepo{
		builds: map[string]domain.Build{
			"build-1": {
				ID:        "build-1",
				ProjectID: "project-1",
				Status:    domain.BuildStatusRunning,
				CreatedAt: time.Now().UTC(),
			},
		},
		steps: map[string][]domain.BuildStep{
			"build-1": {
				{ID: "step-1", BuildID: "build-1", StepIndex: 0, Name: "test", Command: "sh", Args: []string{"-c", "go test ./..."}, Status: domain.BuildStepStatusRunning},
			},
		},
	}

	serviceUnderTest := buildsvc.NewBuildService(repo, nil, logs.NewNoopSink())
	execRepo := repositorymemory.NewExecutionJobRepository()
	outputRepo := repositorymemory.NewExecutionJobOutputRepository()
	serviceUnderTest.SetExecutionJobRepository(execRepo)
	serviceUnderTest.SetExecutionJobOutputRepository(outputRepo)

	timeout := 120
	now := time.Now().UTC()
	_, _ = execRepo.CreateJobsForBuild(context.Background(), []domain.ExecutionJob{{
		ID:               "job-1",
		BuildID:          "build-1",
		StepID:           "step-1",
		Name:             "test",
		StepIndex:        0,
		Status:           domain.ExecutionJobStatusRunning,
		Image:            "golang:1.24",
		WorkingDir:       "backend",
		Command:          []string{"sh", "-c", "go test ./..."},
		Environment:      map[string]string{},
		TimeoutSeconds:   &timeout,
		ResolvedSpecJSON: `{"version":1}`,
		SpecVersion:      1,
		CreatedAt:        now,
		Source:           domain.SourceSnapshotRef{RepositoryURL: "https://github.com/acme/repo.git", CommitSHA: "abc123"},
	}})
	_, _ = outputRepo.CreateMany(context.Background(), []domain.ExecutionJobOutput{{
		ID:           "output-1",
		JobID:        "job-1",
		BuildID:      "build-1",
		Name:         "dist",
		Kind:         "artifact",
		DeclaredPath: "dist/**",
		Status:       domain.ExecutionJobOutputStatusDeclared,
		CreatedAt:    now,
	}})

	h := NewBuildHandler(serviceUnderTest)
	req := httptest.NewRequest(http.MethodGet, "/builds/build-1/steps", nil)
	ctx := chi.NewRouteContext()
	ctx.URLParams.Add("buildID", "build-1")
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, ctx))

	rr := httptest.NewRecorder()
	h.GetBuildSteps(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rr.Code, rr.Body.String())
	}

	body := rr.Body.String()
	if !strings.Contains(body, `"job"`) {
		t.Fatalf("expected linked job metadata in response, got %s", body)
	}
	if !strings.Contains(body, `"outputs"`) {
		t.Fatalf("expected output metadata in response, got %s", body)
	}
	if !strings.Contains(body, url.QueryEscape("dist/**")) && !strings.Contains(body, "dist/**") {
		t.Fatalf("expected declared output path in response, got %s", body)
	}
}

func (r *fakeRepo) CompleteStep(_ context.Context, request repository.CompleteStepRequest) (repository.CompleteStepResult, error) {
	buildID := request.BuildID
	stepIndex := request.StepIndex
	update := request.Update

	if request.RequireClaim {
		steps := r.steps[buildID]
		for idx := range steps {
			if steps[idx].StepIndex != stepIndex {
				continue
			}
			if domain.IsTerminalStepStatus(steps[idx].Status) {
				return repository.CompleteStepResult{Step: steps[idx], Outcome: repository.StepCompletionDuplicateTerminal}, nil
			}
			if steps[idx].Status != domain.BuildStepStatusRunning {
				return repository.CompleteStepResult{Outcome: repository.StepCompletionInvalidTransition}, nil
			}
			if steps[idx].ClaimToken == nil || *steps[idx].ClaimToken != request.ClaimToken {
				return repository.CompleteStepResult{Step: steps[idx], Outcome: repository.StepCompletionStaleClaim}, nil
			}
			break
		}
	}

	step, completed, err := r.CompleteStepIfRunning(context.Background(), buildID, stepIndex, update)
	if err != nil {
		return repository.CompleteStepResult{Outcome: repository.StepCompletionInvalidTransition}, err
	}
	if !completed {
		if domain.IsTerminalStepStatus(step.Status) {
			return repository.CompleteStepResult{Step: step, Outcome: repository.StepCompletionDuplicateTerminal}, nil
		}
		if step.ID == "" && step.Name == "" {
			return repository.CompleteStepResult{Outcome: repository.StepCompletionInvalidTransition}, repository.ErrBuildNotFound
		}
		return repository.CompleteStepResult{Outcome: repository.StepCompletionInvalidTransition}, nil
	}

	b, getErr := r.GetByID(context.Background(), buildID)
	if getErr != nil {
		return repository.CompleteStepResult{Outcome: repository.StepCompletionInvalidTransition}, getErr
	}

	if update.Status == domain.BuildStepStatusFailed {
		b.Status = domain.BuildStatusFailed
		b.ErrorMessage = step.ErrorMessage
	} else {
		nextIndex := stepIndex + 1
		if nextIndex > b.CurrentStepIndex {
			b.CurrentStepIndex = nextIndex
		}

		hasNext := false
		for idx := range r.steps[buildID] {
			if r.steps[buildID][idx].StepIndex > stepIndex {
				hasNext = true
				break
			}
		}

		if !hasNext {
			b.Status = domain.BuildStatusSuccess
			b.ErrorMessage = nil
		}
	}

	if r.builds == nil {
		r.build = b
	} else {
		r.builds[buildID] = b
	}

	return repository.CompleteStepResult{Step: step, Outcome: repository.StepCompletionCompleted}, nil
}

func (r *fakeRepo) UpdateCurrentStepIndex(_ context.Context, id string, currentStepIndex int) (domain.Build, error) {
	b, err := r.GetByID(context.Background(), id)
	if err != nil {
		return domain.Build{}, err
	}
	b.CurrentStepIndex = currentStepIndex
	if r.builds == nil {
		r.build = b
	} else {
		r.builds[id] = b
	}
	return b, nil
}

func addBuildIDParam(req *http.Request, buildID string) *http.Request {
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("buildID", buildID)
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	return req.WithContext(ctx)
}

func addStepIndexParam(req *http.Request, stepIndex string) *http.Request {
	rctx := chi.RouteContext(req.Context())
	if rctx == nil {
		rctx = chi.NewRouteContext()
	}
	rctx.URLParams.Add("stepIndex", stepIndex)
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	return req.WithContext(ctx)
}

func decodeBody(t *testing.T, rr *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("failed to decode response body: %v", err)
	}
	return body
}

func decodeDataMap(t *testing.T, rr *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	body := decodeBody(t, rr)
	data, ok := body["data"].(map[string]any)
	if !ok {
		t.Fatalf("expected data envelope, got %v", body)
	}
	return data
}

func decodeErrorMessage(t *testing.T, rr *httptest.ResponseRecorder) string {
	t.Helper()
	body := decodeBody(t, rr)
	errObj, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("expected error envelope, got %v", body)
	}
	message, ok := errObj["message"].(string)
	if !ok {
		t.Fatalf("expected error.message string, got %v", errObj)
	}
	return message
}

func TestBuildHandler_CreateBuild(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		repo       *fakeRepo
		statusCode int
		errMsg     string
	}{
		{name: "invalid json", body: "{", repo: &fakeRepo{}, statusCode: http.StatusBadRequest, errMsg: "invalid request body"},
		{name: "missing project id", body: `{"project_id":""}`, repo: &fakeRepo{}, statusCode: http.StatusBadRequest, errMsg: buildsvc.ErrProjectIDRequired.Error()},
		{name: "repository error", body: `{"project_id":"11111111-1111-1111-1111-111111111111"}`, repo: &fakeRepo{createErr: errors.New("create failed")}, statusCode: http.StatusInternalServerError, errMsg: "internal server error"},
		{name: "success", body: `{"project_id":"11111111-1111-1111-1111-111111111111"}`, repo: &fakeRepo{}, statusCode: http.StatusCreated},
		{name: "success with steps auto queues", body: `{"project_id":"11111111-1111-1111-1111-111111111111","steps":[{"name":"checkout"}]}`, repo: &fakeRepo{}, statusCode: http.StatusCreated},
		{name: "success with source", body: `{"project_id":"11111111-1111-1111-1111-111111111111","source":{"repository_url":"https://github.com/org/repo.git","ref":"main"}}`, repo: &fakeRepo{}, statusCode: http.StatusCreated},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := NewBuildHandler(buildsvc.NewBuildService(tc.repo, nil, nil))
			req := httptest.NewRequest(http.MethodPost, "/builds", bytes.NewBufferString(tc.body))
			rr := httptest.NewRecorder()
			h.CreateBuild(rr, req)
			if rr.Code != tc.statusCode {
				t.Fatalf("expected status %d, got %d", tc.statusCode, rr.Code)
			}

			if tc.errMsg != "" {
				if got := decodeErrorMessage(t, rr); got != tc.errMsg {
					t.Fatalf("expected error %q, got %q", tc.errMsg, got)
				}
				return
			}

			data := decodeDataMap(t, rr)
			if data["id"] == "" {
				t.Fatal("expected id in response")
			}
			if data["project_id"] != createBuildTestProjectID {
				t.Fatalf("expected project_id %s, got %v", createBuildTestProjectID, data["project_id"])
			}
			expectedStatus := string(domain.BuildStatusPending)
			if tc.name == "success with steps auto queues" {
				expectedStatus = string(domain.BuildStatusQueued)
			}
			if data["status"] != expectedStatus {
				t.Fatalf("expected status %s, got %v", expectedStatus, data["status"])
			}
			if tc.name == "success with source" {
				sourceData, ok := data["source"].(map[string]any)
				if !ok {
					t.Fatalf("expected source object, got %T", data["source"])
				}
				if sourceData["repository_url"] != "https://github.com/org/repo.git" {
					t.Fatalf("expected source repository_url, got %v", sourceData["repository_url"])
				}
				if sourceData["ref"] != "main" {
					t.Fatalf("expected source ref main, got %v", sourceData["ref"])
				}
			}
			createdAt, ok := data["created_at"].(string)
			if !ok {
				t.Fatalf("expected created_at string, got %T", data["created_at"])
			}
			if _, err := time.Parse(time.RFC3339, createdAt); err != nil {
				t.Fatalf("expected RFC3339 timestamp, got %v", data["created_at"])
			}
		})
	}
}

func TestBuildHandler_CreateBuild_ResolvesSlugLikeProjectID(t *testing.T) {
	jobRepo := repositorymemory.NewJobRepository()
	projectRepo := repositorymemory.NewProjectRepository(jobRepo)
	projectService := service.NewProjectService(projectRepo)
	now := time.Now().UTC()
	project, err := projectRepo.Create(context.Background(), domain.Project{
		ID:        "11111111-1111-1111-1111-111111111111",
		Name:      "Fixtures",
		Slug:      "fixtures",
		CreatedAt: now,
		UpdatedAt: now,
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}

	repo := &fakeRepo{}
	h := NewBuildHandler(buildsvc.NewBuildService(repo, nil, nil))
	h.SetProjectService(projectService)
	req := httptest.NewRequest(http.MethodPost, "/builds", bytes.NewBufferString(`{"project_id":"fixtures"}`))
	rr := httptest.NewRecorder()

	h.CreateBuild(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("expected status %d, got %d: %s", http.StatusCreated, rr.Code, rr.Body.String())
	}
	data := decodeDataMap(t, rr)
	if data["project_id"] != project.ID {
		t.Fatalf("expected project_id %q, got %v", project.ID, data["project_id"])
	}
	if repo.build.ProjectID != project.ID {
		t.Fatalf("expected persisted project_id %q, got %q", project.ID, repo.build.ProjectID)
	}
}

func TestBuildHandler_ResolveRequestedProjectID_HelperBranches(t *testing.T) {
	h := NewBuildHandler(buildsvc.NewBuildService(&fakeRepo{}, nil, nil))
	req := httptest.NewRequest(http.MethodPost, "/builds", nil)

	resolved, ok := h.resolveRequestedProjectID(httptest.NewRecorder(), req, "   ")
	if !ok || resolved != "" {
		t.Fatalf("expected blank project id to pass through, got %q ok=%v", resolved, ok)
	}

	resolved, ok = h.resolveRequestedProjectID(httptest.NewRecorder(), req, "11111111-1111-1111-1111-111111111111")
	if !ok || resolved != "11111111-1111-1111-1111-111111111111" {
		t.Fatalf("expected UUID project id to pass through, got %q ok=%v", resolved, ok)
	}

	w := httptest.NewRecorder()
	resolved, ok = h.resolveRequestedProjectID(w, req, " fixtures ")
	if ok || resolved != "" {
		t.Fatalf("expected slug-like project id without service to fail, got %q ok=%v", resolved, ok)
	}
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected status %d, got %d", http.StatusInternalServerError, w.Code)
	}
}

func TestBuildHandler_ResolveRequestedProjectID_ProjectLookupFailures(t *testing.T) {
	t.Run("project not found", func(t *testing.T) {
		h := NewBuildHandler(buildsvc.NewBuildService(&fakeRepo{}, nil, nil))
		h.SetProjectService(service.NewProjectService(&failingProjectRepo{getBySlugErr: repository.ErrProjectNotFound}))
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/builds", nil)

		resolved, ok := h.resolveRequestedProjectID(w, req, "fixtures")
		if ok || resolved != "" {
			t.Fatalf("expected lookup to fail, got %q ok=%v", resolved, ok)
		}
		if w.Code != http.StatusNotFound {
			t.Fatalf("expected status %d, got %d", http.StatusNotFound, w.Code)
		}
	})

	t.Run("generic lookup error", func(t *testing.T) {
		h := NewBuildHandler(buildsvc.NewBuildService(&fakeRepo{}, nil, nil))
		h.SetProjectService(service.NewProjectService(&failingProjectRepo{getBySlugErr: errors.New("boom")}))
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/builds", nil)

		resolved, ok := h.resolveRequestedProjectID(w, req, "fixtures")
		if ok || resolved != "" {
			t.Fatalf("expected lookup to fail, got %q ok=%v", resolved, ok)
		}
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("expected status %d, got %d", http.StatusInternalServerError, w.Code)
		}
	})
}

func TestToCreateBuildSourceInput(t *testing.T) {
	if result := toCreateBuildSourceInput(nil); result != nil {
		t.Fatalf("expected nil source input, got %#v", result)
	}

	ref := "main"
	commitSHA := "abc123"
	result := toCreateBuildSourceInput(&api.BuildSourceInput{
		RepositoryURL: "https://github.com/org/repo.git",
		Ref:           &ref,
		CommitSHA:     &commitSHA,
	})
	if result == nil {
		t.Fatal("expected source input")
		return
	}
	if result.RepositoryURL != "https://github.com/org/repo.git" {
		t.Fatalf("expected repository URL to round trip, got %q", result.RepositoryURL)
	}
	if result.Ref != ref {
		t.Fatalf("expected ref %q, got %q", ref, result.Ref)
	}
	if result.CommitSHA != commitSHA {
		t.Fatalf("expected commit SHA %q, got %q", commitSHA, result.CommitSHA)
	}
}

func TestBuildHandler_ListBuilds(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	queuedAt := now.Add(10 * time.Second)
	startedAt := now.Add(20 * time.Second)
	finishedAt := now.Add(30 * time.Second)
	errMsg := "build failed"
	repo := &fakeRepo{builds: map[string]domain.Build{
		"build-1": {
			ID:               "build-1",
			ProjectID:        "project-1",
			Status:           domain.BuildStatusPending,
			CreatedAt:        now,
			CurrentStepIndex: 1,
		},
		"build-2": {
			ID:               "build-2",
			ProjectID:        "project-2",
			Status:           domain.BuildStatusFailed,
			CreatedAt:        now,
			QueuedAt:         &queuedAt,
			StartedAt:        &startedAt,
			FinishedAt:       &finishedAt,
			CurrentStepIndex: 3,
			ErrorMessage:     &errMsg,
		},
	}}

	h := NewBuildHandler(buildsvc.NewBuildService(repo, nil, nil))
	req := httptest.NewRequest(http.MethodGet, "/builds", nil)
	rr := httptest.NewRecorder()

	h.ListBuilds(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rr.Code)
	}

	data := decodeDataMap(t, rr)
	listPayload, ok := data["builds"].([]any)
	if !ok {
		t.Fatalf("expected builds array, got %v", data)
	}
	if len(listPayload) != 2 {
		t.Fatalf("expected two builds, got %d", len(listPayload))
	}

	for _, buildAny := range listPayload {
		buildMap, ok := buildAny.(map[string]any)
		if !ok {
			t.Fatalf("expected build object, got %T", buildAny)
		}
		for _, field := range []string{"id", "status", "created_at", "queued_at", "started_at", "finished_at", "current_step_index", "error_message"} {
			if _, ok := buildMap[field]; !ok {
				t.Fatalf("expected build field %q, got %v", field, buildMap)
			}
		}
	}
}

func TestBuildHandler_ListBuilds_ProjectFilterAndContext(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	repo := &fakeRepo{builds: map[string]domain.Build{
		"build-1": {
			ID:               "build-1",
			ProjectID:        "project-1",
			Status:           domain.BuildStatusSuccess,
			CreatedAt:        now,
			CurrentStepIndex: 1,
		},
	}}
	jobRepo := repositorymemory.NewJobRepository()
	projectRepo := repositorymemory.NewProjectRepository(jobRepo)
	projectService := service.NewProjectService(projectRepo)
	project, err := projectService.CreateProject(context.Background(), service.CreateProjectInput{Name: "Platform", Slug: "platform"})
	if err != nil {
		t.Fatalf("create project failed: %v", err)
	}
	jobName := "Backend CI"
	repo.builds["build-1"] = domain.Build{
		ID:               "build-1",
		ProjectID:        project.ID,
		JobName:          &jobName,
		Status:           domain.BuildStatusSuccess,
		CreatedAt:        now,
		CurrentStepIndex: 1,
	}

	h := NewBuildHandler(buildsvc.NewBuildService(repo, nil, nil))
	h.SetProjectService(projectService)
	req := httptest.NewRequest(http.MethodGet, "/builds?project_slug=platform", nil)
	rr := httptest.NewRecorder()

	h.ListBuilds(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rr.Code)
	}
	if len(repo.listParams) != 1 {
		t.Fatalf("expected one list params entry, got %d", len(repo.listParams))
	}
	if repo.listParams[0].ProjectID == "" {
		t.Fatal("expected project filter to resolve to a project id")
	}
	data := decodeDataMap(t, rr)
	listPayload, ok := data["builds"].([]any)
	if !ok || len(listPayload) != 1 {
		t.Fatalf("expected one build result, got %v", data["builds"])
	}
	buildMap, ok := listPayload[0].(map[string]any)
	if !ok {
		t.Fatalf("expected build object, got %T", listPayload[0])
	}
	if buildMap["job_name"] != "Backend CI" {
		t.Fatalf("expected job_name Backend CI, got %v", buildMap["job_name"])
	}
	if buildMap["project_name"] != "Platform" {
		t.Fatalf("expected project_name Platform, got %v", buildMap["project_name"])
	}
	if buildMap["project_slug"] != "platform" {
		t.Fatalf("expected project_slug platform, got %v", buildMap["project_slug"])
	}
}

func TestBuildHandler_ListQueue(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	queuedAt := now.Add(10 * time.Second)
	startedAt := now.Add(20 * time.Second)
	leaseExpiresAt := now.Add(30 * time.Second)
	jobID := "job-1"
	workerID := "worker-1"
	projectName := "Platform"
	projectSlug := "platform"
	jobName := "Backend CI"
	repoURL := "https://github.com/acme/platform.git"
	triggerRef := "refs/heads/main"
	sourceCommit := "abc1234567890"
	triggerCommit := "def9876543210"

	repo := &fakeRepo{queueEntries: []domain.QueueEntry{
		{
			Build: domain.Build{
				ID:          "build-queued",
				BuildNumber: 101,
				ProjectID:   "project-1",
				JobID:       &jobID,
				Priority:    9,
				Status:      domain.BuildStatusQueued,
				CreatedAt:   now,
				QueuedAt:    &queuedAt,
				Trigger: domain.BuildTrigger{
					RepositoryURL: &repoURL,
					Ref:           &triggerRef,
					CommitSHA:     &triggerCommit,
				},
				Source: domain.NewSourceSpec(repoURL, "main", sourceCommit),
			},
			ProjectName: &projectName,
			ProjectSlug: &projectSlug,
			JobName:     &jobName,
		},
		{
			Build: domain.Build{
				ID:          "build-running",
				BuildNumber: 102,
				ProjectID:   "project-2",
				Priority:    4,
				Status:      domain.BuildStatusRunning,
				CreatedAt:   now.Add(time.Minute),
				QueuedAt:    &queuedAt,
				StartedAt:   &startedAt,
			},
			WorkerID:       &workerID,
			LeaseExpiresAt: &leaseExpiresAt,
		},
	}}

	h := NewBuildHandler(buildsvc.NewBuildService(repo, nil, nil))
	req := httptest.NewRequest(http.MethodGet, "/api/queue", nil)
	rr := httptest.NewRecorder()

	h.ListQueue(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rr.Code)
	}
	if len(repo.queueParams) != 1 {
		t.Fatalf("expected one queue call, got %d", len(repo.queueParams))
	}
	data := decodeDataMap(t, rr)
	entries, ok := data["entries"].([]any)
	if !ok {
		t.Fatalf("expected entries array, got %T", data["entries"])
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 queue entries, got %d", len(entries))
	}
	first, ok := entries[0].(map[string]any)
	if !ok {
		t.Fatalf("expected first entry object, got %T", entries[0])
	}
	if first["project_name"] != projectName {
		t.Fatalf("expected project_name %q, got %v", projectName, first["project_name"])
	}
	if first["project_slug"] != projectSlug {
		t.Fatalf("expected project_slug %q, got %v", projectSlug, first["project_slug"])
	}
	if first["job_name"] != jobName {
		t.Fatalf("expected job_name %q, got %v", jobName, first["job_name"])
	}
	if first["priority"] != float64(9) {
		t.Fatalf("expected priority 9, got %v", first["priority"])
	}
	if first["repository_url"] != repoURL {
		t.Fatalf("expected repository_url %q, got %v", repoURL, first["repository_url"])
	}
	if first["trigger_ref"] != triggerRef {
		t.Fatalf("expected trigger_ref %q, got %v", triggerRef, first["trigger_ref"])
	}
	if first["source_commit_sha"] != sourceCommit {
		t.Fatalf("expected source_commit_sha %q, got %v", sourceCommit, first["source_commit_sha"])
	}
	if first["trigger_commit_sha"] != triggerCommit {
		t.Fatalf("expected trigger_commit_sha %q, got %v", triggerCommit, first["trigger_commit_sha"])
	}
	second, ok := entries[1].(map[string]any)
	if !ok {
		t.Fatalf("expected second entry object, got %T", entries[1])
	}
	if second["worker_id"] != workerID {
		t.Fatalf("expected worker_id %q, got %v", workerID, second["worker_id"])
	}
	if _, ok := second["lease_expires_at"].(string); !ok {
		t.Fatalf("expected lease_expires_at string, got %T", second["lease_expires_at"])
	}
}

func TestBuildHandler_ListQueue_StatusAndProjectFilters(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	repo := &fakeRepo{queueEntries: []domain.QueueEntry{
		{Build: domain.Build{ID: "build-queued", ProjectID: "project-1", Priority: 8, Status: domain.BuildStatusQueued, CreatedAt: now}},
		{Build: domain.Build{ID: "build-running", ProjectID: "project-2", Priority: 3, Status: domain.BuildStatusRunning, CreatedAt: now.Add(time.Second)}},
	}}
	h := NewBuildHandler(buildsvc.NewBuildService(repo, nil, nil))

	tests := []struct {
		name       string
		url        string
		wantIDs    []string
		wantStatus string
		wantProjID string
	}{
		{name: "queued only", url: "/api/queue?status=queued", wantIDs: []string{"build-queued"}, wantStatus: "queued"},
		{name: "running only", url: "/api/queue?status=running", wantIDs: []string{"build-running"}, wantStatus: "running"},
		{name: "project filter", url: "/api/queue?project_id=project-2", wantIDs: []string{"build-running"}, wantProjID: "project-2"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.url, nil)
			rr := httptest.NewRecorder()

			h.ListQueue(rr, req)

			if rr.Code != http.StatusOK {
				t.Fatalf("expected status %d, got %d", http.StatusOK, rr.Code)
			}
			lastCall := repo.queueParams[len(repo.queueParams)-1]
			if lastCall.Status != tc.wantStatus {
				t.Fatalf("expected status filter %q, got %q", tc.wantStatus, lastCall.Status)
			}
			if lastCall.ProjectID != tc.wantProjID {
				t.Fatalf("expected project filter %q, got %q", tc.wantProjID, lastCall.ProjectID)
			}
			data := decodeDataMap(t, rr)
			entries, ok := data["entries"].([]any)
			if !ok {
				t.Fatalf("expected entries array, got %T", data["entries"])
			}
			if len(entries) != len(tc.wantIDs) {
				t.Fatalf("expected %d entries, got %d", len(tc.wantIDs), len(entries))
			}
			for i, wantID := range tc.wantIDs {
				entry, ok := entries[i].(map[string]any)
				if !ok {
					t.Fatalf("expected entry object, got %T", entries[i])
				}
				if entry["build_id"] != wantID {
					t.Fatalf("expected build_id %q, got %v", wantID, entry["build_id"])
				}
			}
		})
	}
}

func TestBuildHandler_ListQueue_InvalidStatus(t *testing.T) {
	h := NewBuildHandler(buildsvc.NewBuildService(&fakeRepo{}, nil, nil))
	req := httptest.NewRequest(http.MethodGet, "/api/queue?status=failed", nil)
	rr := httptest.NewRecorder()

	h.ListQueue(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d", http.StatusBadRequest, rr.Code)
	}
	if got := decodeErrorMessage(t, rr); got != "status must be queued or running" {
		t.Fatalf("expected invalid status message, got %q", got)
	}
}

func TestBuildHandler_GetBuild_IncludesProjectContext(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	jobRepo := repositorymemory.NewJobRepository()
	projectRepo := repositorymemory.NewProjectRepository(jobRepo)
	projectService := service.NewProjectService(projectRepo)
	project, err := projectService.CreateProject(context.Background(), service.CreateProjectInput{Name: "Platform", Slug: "platform"})
	if err != nil {
		t.Fatalf("create project failed: %v", err)
	}

	h := NewBuildHandler(buildsvc.NewBuildService(&fakeRepo{build: domain.Build{ID: "build-1", ProjectID: project.ID, Status: domain.BuildStatusQueued, CreatedAt: now, CurrentStepIndex: 2}}, nil, nil))
	h.SetAuthorization(auth.ModeDisabled, nil)
	h.SetProjectService(projectService)
	req := addBuildIDParam(httptest.NewRequest(http.MethodGet, "/builds/build-1", nil), "build-1")
	rr := httptest.NewRecorder()

	h.GetBuild(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rr.Code)
	}
	data := decodeDataMap(t, rr)
	if data["project_name"] != "Platform" {
		t.Fatalf("expected project_name Platform, got %v", data["project_name"])
	}
	if data["project_slug"] != "platform" {
		t.Fatalf("expected project_slug platform, got %v", data["project_slug"])
	}
}

func TestBuildHandler_ProjectLookupUsesBatchProjectFetch(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	jobRepo := repositorymemory.NewJobRepository()
	projectRepo := newTrackingProjectRepo(jobRepo)
	projectService := service.NewProjectService(projectRepo)
	project, err := projectService.CreateProject(context.Background(), service.CreateProjectInput{Name: "Platform", Slug: "platform"})
	if err != nil {
		t.Fatalf("create project failed: %v", err)
	}

	h := NewBuildHandler(buildsvc.NewBuildService(&fakeRepo{builds: map[string]domain.Build{
		"build-1": {ID: "build-1", ProjectID: project.ID, Status: domain.BuildStatusQueued, CreatedAt: now},
		"build-2": {ID: "build-2", ProjectID: project.ID, Status: domain.BuildStatusSuccess, CreatedAt: now.Add(time.Second)},
	}}, nil, nil))
	h.SetProjectService(projectService)
	req := httptest.NewRequest(http.MethodGet, "/builds", nil)
	rr := httptest.NewRecorder()

	h.ListBuilds(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rr.Code)
	}
	if projectRepo.listCalls != 0 {
		t.Fatalf("expected List not to be called, got %d", projectRepo.listCalls)
	}
	if projectRepo.getByIDsCalls != 1 {
		t.Fatalf("expected GetByIDs to be called once, got %d", projectRepo.getByIDsCalls)
	}
	if len(projectRepo.lastIDs) != 2 {
		t.Fatalf("expected 2 raw project ids passed to GetByIDs, got %v", projectRepo.lastIDs)
	}
}

func TestBuildHandler_GetBuild(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	tests := []struct {
		name       string
		buildID    string
		repo       *fakeRepo
		statusCode int
		errMsg     string
	}{
		{name: "missing build id", buildID: "", repo: &fakeRepo{}, statusCode: http.StatusBadRequest, errMsg: "build id is required"},
		{name: "build not found", buildID: "missing", repo: &fakeRepo{getErr: repository.ErrBuildNotFound}, statusCode: http.StatusNotFound, errMsg: "build not found"},
		{name: "success", buildID: "build-1", repo: &fakeRepo{build: domain.Build{ID: "build-1", ProjectID: "project-1", Status: domain.BuildStatusQueued, CreatedAt: now, CurrentStepIndex: 2, SourceAuthorName: stringPtr("Ada Lovelace"), SourceAuthorEmail: stringPtr("ada@example.com"), SourceCommitterName: stringPtr("Grace Hopper"), SourceCommitterEmail: stringPtr("grace@example.com")}}, statusCode: http.StatusOK},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := NewBuildHandler(buildsvc.NewBuildService(tc.repo, nil, nil))
			h.SetAuthorization(auth.ModeDisabled, nil)
			req := httptest.NewRequest(http.MethodGet, "/builds/"+tc.buildID, nil)
			req = addBuildIDParam(req, tc.buildID)
			rr := httptest.NewRecorder()
			h.GetBuild(rr, req)
			if rr.Code != tc.statusCode {
				t.Fatalf("expected status %d, got %d", tc.statusCode, rr.Code)
			}

			if tc.errMsg != "" {
				if got := decodeErrorMessage(t, rr); got != tc.errMsg {
					t.Fatalf("expected error %q, got %q", tc.errMsg, got)
				}
				return
			}

			data := decodeDataMap(t, rr)
			if data["id"] != "build-1" {
				t.Fatalf("expected id build-1, got %v", data["id"])
			}
			for _, field := range []string{"status", "created_at", "queued_at", "started_at", "finished_at", "current_step_index", "error_message"} {
				if _, ok := data[field]; !ok {
					t.Fatalf("expected build detail field %q, got %v", field, data)
				}
			}
			if currentSteps, ok := data["current_steps"].([]any); !ok || len(currentSteps) != 0 {
				t.Fatalf("expected empty current_steps array, got %v", data["current_steps"])
			}
			if data["source_author_email"] != "ada@example.com" {
				t.Fatalf("expected source_author_email ada@example.com, got %v", data["source_author_email"])
			}
			if data["source_committer_email"] != "grace@example.com" {
				t.Fatalf("expected source_committer_email grace@example.com, got %v", data["source_committer_email"])
			}
		})
	}
}

func TestBuildHandler_GetBuildIncludesJobNameAndCurrentSteps(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	jobRepo := repositorymemory.NewJobRepository()
	projectRepo := repositorymemory.NewProjectRepository(jobRepo)
	jobService := service.NewJobService(jobRepo, nil).WithProjectRepository(projectRepo)
	jobID := "job-1"
	if _, createProjectErr := projectRepo.Create(context.Background(), domain.Project{ID: "project-1", Name: "Default Project", Slug: "default", CreatedAt: now, UpdatedAt: now}); createProjectErr != nil {
		t.Fatalf("create project failed: %v", createProjectErr)
	}
	if _, createJobErr := jobRepo.Create(context.Background(), domain.Job{ID: jobID, ProjectID: "project-1", Name: "coyote-ci", RepositoryURL: "https://github.com/example/repo.git", DefaultRef: "main", PipelineYAML: "version: 1", Enabled: true, CreatedAt: now, UpdatedAt: now}); createJobErr != nil {
		t.Fatalf("create job failed: %v", createJobErr)
	}
	repo := &fakeRepo{
		build: domain.Build{ID: "build-1", ProjectID: "project-1", JobID: &jobID, Status: domain.BuildStatusRunning, CreatedAt: now},
		steps: map[string][]domain.BuildStep{
			"build-1": {
				{ID: "step-2", BuildID: "build-1", StepIndex: 2, Name: "frontend", Status: domain.BuildStepStatusRunning, StartedAt: &now},
				{ID: "step-0", BuildID: "build-1", StepIndex: 0, Name: "backend", Status: domain.BuildStepStatusRunning, StartedAt: &now},
				{ID: "step-3", BuildID: "build-1", StepIndex: 3, Name: "done", Status: domain.BuildStepStatusSuccess, StartedAt: &now, FinishedAt: &now},
			},
		},
	}
	h := NewBuildHandler(buildsvc.NewBuildService(repo, nil, nil))
	h.SetAuthorization(auth.ModeDisabled, nil)
	h.SetProjectService(service.NewProjectService(projectRepo))
	h.SetJobService(jobService)

	req := addBuildIDParam(httptest.NewRequest(http.MethodGet, "/builds/build-1", nil), "build-1")
	rr := httptest.NewRecorder()
	h.GetBuild(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusOK, rr.Code, rr.Body.String())
	}
	data := decodeDataMap(t, rr)
	if data["job_name"] != "coyote-ci" {
		t.Fatalf("expected job_name coyote-ci, got %v", data["job_name"])
	}
	currentSteps, ok := data["current_steps"].([]any)
	if !ok || len(currentSteps) != 2 {
		t.Fatalf("expected two running current_steps, got %+v", data["current_steps"])
	}
	first, firstOK := currentSteps[0].(map[string]any)
	second, secondOK := currentSteps[1].(map[string]any)
	if !firstOK || !secondOK {
		t.Fatalf("expected current_steps objects, got %+v", currentSteps)
	}
	if first["index"] != float64(0) || first["name"] != "backend" || second["index"] != float64(2) || second["name"] != "frontend" {
		t.Fatalf("unexpected current_steps order/content: %+v", currentSteps)
	}
	if _, ok := first["started_at"]; !ok {
		t.Fatalf("expected started_at on current step, got %+v", first)
	}
}

func TestBuildHandler_GetBuildIncludesSCMStatusAndDoesNotLeakClaims(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	provider := "github"
	repoOwner := "octo"
	repoName := "repo"
	jobRepo := repositorymemory.NewJobRepository()
	projectRepo := repositorymemory.NewProjectRepository(jobRepo)
	projectService := service.NewProjectService(projectRepo)
	project, err := projectService.CreateProject(context.Background(), service.CreateProjectInput{Name: "Payments", Slug: "payments"})
	if err != nil {
		t.Fatalf("create project failed: %v", err)
	}
	jobID := "job-1"
	if _, createJobErr := jobRepo.Create(context.Background(), domain.Job{ID: jobID, ProjectID: project.ID, Name: "ci", RepositoryURL: "https://github.com/octo/repo.git", DefaultRef: "main", PipelineYAML: "version: 1", Enabled: true, CreatedAt: now, UpdatedAt: now}); createJobErr != nil {
		t.Fatalf("create job failed: %v", createJobErr)
	}
	deliveryRepo := repositorymemory.NewSCMStatusDeliveryRepository()
	build := domain.Build{ID: "build-1", ProjectID: project.ID, JobID: &jobID, Status: domain.BuildStatusFailed, AttemptNumber: 1, CreatedAt: now, CommitSHA: stringPtr("deadbeefcafebabe"), Trigger: domain.BuildTrigger{SCMProvider: &provider, RepositoryOwner: &repoOwner, RepositoryName: &repoName}}
	claimed, claimErr := deliveryRepo.AcquireForDelivery(context.Background(), repository.SCMStatusDeliveryClaimInput{Delivery: domain.SCMStatusDelivery{BuildID: build.ID, BuildAttempt: build.AttemptNumber, BuildCreatedAt: build.CreatedAt, Provider: provider, RepositoryOwner: repoOwner, RepositoryName: repoName, CommitSHA: "deadbeefcafebabe", Context: "coyote/payments/job-1", DesiredState: domain.SCMCommitStatusStateFailure, Description: "Coyote build failed"}, ClaimOwner: "server-1", Now: now, ClaimDuration: time.Minute, MaxAttempts: 3})
	if claimErr != nil {
		t.Fatalf("claim delivery failed: %v", claimErr)
	}
	retryAt := now.Add(2 * time.Minute)
	if _, updateErr := deliveryRepo.RecordRetryableFailure(context.Background(), repository.SCMStatusDeliveryRecordFailureInput{DeliveryID: claimed.Delivery.ID, ClaimOwner: "server-1", ClaimedAt: *claimed.Delivery.ClaimedAt, FailedAt: now, NextAttemptAt: &retryAt, FailureCategory: domain.SCMStatusDeliveryFailureCategoryRetryable, FailureReason: "github_status_http_retryable", LastError: stringPtr("GitHub rate limit exceeded")}); updateErr != nil {
		t.Fatalf("record retryable failure failed: %v", updateErr)
	}

	buildService := buildsvc.NewBuildServiceFromConfig(&fakeRepo{build: build}, nil, nil, buildsvc.BuildServiceConfig{SCMStatusReporter: noopSCMBuildReporter{}, SCMStatusDeliveryRepo: deliveryRepo})
	h := NewBuildHandler(buildService)
	h.SetAuthorization(auth.ModeDisabled, nil)
	h.SetProjectService(projectService)
	h.SetJobService(service.NewJobService(jobRepo, nil).WithProjectRepository(projectRepo))

	req := addBuildIDParam(httptest.NewRequest(http.MethodGet, "/builds/build-1", nil), "build-1")
	rr := httptest.NewRecorder()
	h.GetBuild(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusOK, rr.Code, rr.Body.String())
	}
	body := rr.Body.String()
	if strings.Contains(body, "claimed_by") || strings.Contains(body, "claim_expires_at") || strings.Contains(body, "server-1") {
		t.Fatalf("response leaked internal claim metadata: %s", body)
	}
	data := decodeDataMap(t, rr)
	scmData, ok := data["scm_status"].(map[string]any)
	if !ok {
		t.Fatalf("expected scm_status object, got %+v", data["scm_status"])
	}
	if scmData["reportable"] != true || scmData["configured"] != true || scmData["provider"] != "github" || scmData["repository_owner"] != "octo" || scmData["repository_name"] != "repo" {
		t.Fatalf("unexpected scm identity payload: %+v", scmData)
	}
	if scmData["commit_sha"] != "deadbeefcafebabe" || scmData["context"] != "coyote/payments/job-1" || scmData["desired_state"] != "failure" || scmData["delivery_state"] != "retry_waiting" {
		t.Fatalf("unexpected scm state payload: %+v", scmData)
	}
	if scmData["attempts"] != float64(1) || scmData["last_error"] != "GitHub rate limit exceeded" || scmData["next_attempt_at"] != retryAt.Format(time.RFC3339) {
		t.Fatalf("unexpected scm retry payload: %+v", scmData)
	}
}

func TestBuildHandler_GetBuildReturnsInternalErrorWhenSCMVisibilityLookupFails(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	provider := "github"
	repoOwner := "octo"
	repoName := "repo"
	jobID := "job-1"
	projectRepo := repositorymemory.NewProjectRepository(repositorymemory.NewJobRepository())
	projectService := service.NewProjectService(projectRepo)
	project, err := projectService.CreateProject(context.Background(), service.CreateProjectInput{Name: "Payments", Slug: "payments"})
	if err != nil {
		t.Fatalf("create project failed: %v", err)
	}
	build := domain.Build{ID: "build-1", ProjectID: project.ID, JobID: &jobID, Status: domain.BuildStatusFailed, AttemptNumber: 1, CreatedAt: now, CommitSHA: stringPtr("deadbeefcafebabe"), Trigger: domain.BuildTrigger{SCMProvider: &provider, RepositoryOwner: &repoOwner, RepositoryName: &repoName}}
	buildService := buildsvc.NewBuildServiceFromConfig(&fakeRepo{build: build}, nil, nil, buildsvc.BuildServiceConfig{SCMStatusReporter: noopSCMBuildReporter{}, SCMStatusDeliveryRepo: &failingSCMStatusDeliveryRepo{err: errors.New("lookup failed")}})
	h := NewBuildHandler(buildService)
	h.SetAuthorization(auth.ModeDisabled, nil)
	h.SetProjectService(projectService)

	req := addBuildIDParam(httptest.NewRequest(http.MethodGet, "/builds/build-1", nil), "build-1")
	rr := httptest.NewRecorder()
	h.GetBuild(rr, req)
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusInternalServerError, rr.Code, rr.Body.String())
	}
	if got := decodeErrorMessage(t, rr); got != "internal server error" {
		t.Fatalf("expected internal server error response, got %q", got)
	}
}

func TestBuildHandler_GetBuildArtifactTriggers(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	buildRepo := &fakeRepo{build: domain.Build{ID: "build-1", ProjectID: "project-1", Status: domain.BuildStatusSuccess, CreatedAt: now, Trigger: domain.BuildTrigger{Kind: domain.BuildTriggerKindManual}}}
	artifactRepo := &fakeArtifactRepo{artifactsByBuild: map[string][]domain.BuildArtifact{
		"build-1": {{ID: "artifact-1", BuildID: "build-1", Name: "app.tgz", LogicalPath: "dist/app.tgz", SizeBytes: 42, CreatedAt: now}},
	}}
	buildService := buildsvc.NewBuildService(buildRepo, nil, nil)
	buildService.SetArtifactPersistence(artifactRepo, nil, "")
	jobRepo := repositorymemory.NewJobRepository()
	deliveryRepo := repositorymemory.NewArtifactTriggerDeliveryRepository()
	jobService := service.NewJobService(jobRepo, buildService).WithArtifactTriggerDeliveryRepository(deliveryRepo)
	if _, createDownstreamJobErr := jobRepo.Create(context.Background(), domain.Job{ID: "job-downstream", ProjectID: "project-1", Name: "downstream", RepositoryURL: "https://github.com/example/repo.git", DefaultRef: "main", PipelineYAML: "version: 1", Enabled: true, CreatedAt: now, UpdatedAt: now}); createDownstreamJobErr != nil {
		t.Fatalf("create downstream job failed: %v", createDownstreamJobErr)
	}
	errorMessage := "queue failed"
	queuedBuildID := "build-2"
	if _, createQueuedDeliveryErr := deliveryRepo.Create(context.Background(), domain.ArtifactTriggerDelivery{ID: "delivery-1", ArtifactID: "artifact-1", ConsumerJobID: "job-downstream", ProducerBuildID: "build-1", ProducerProjectID: "project-1", ProducerJobID: "job-upstream", ArtifactPath: "dist/app.tgz", QueuedBuildID: &queuedBuildID, Status: domain.ArtifactTriggerDeliveryStatusQueued, CreatedAt: now, UpdatedAt: now}); createQueuedDeliveryErr != nil {
		t.Fatalf("create queued delivery failed: %v", createQueuedDeliveryErr)
	}
	if _, createFailedDeliveryErr := deliveryRepo.Create(context.Background(), domain.ArtifactTriggerDelivery{ID: "delivery-2", ArtifactID: "artifact-missing", ConsumerJobID: "job-missing", ProducerBuildID: "build-1", ProducerProjectID: "project-1", ProducerJobID: "job-upstream", ArtifactPath: "dist/docs.tgz", ErrorMessage: &errorMessage, Status: domain.ArtifactTriggerDeliveryStatusFailed, CreatedAt: now.Add(time.Second), UpdatedAt: now.Add(time.Second)}); createFailedDeliveryErr != nil {
		t.Fatalf("create failed delivery failed: %v", createFailedDeliveryErr)
	}

	h := NewBuildHandler(buildService)
	h.SetJobService(jobService)

	req := addBuildIDParam(httptest.NewRequest(http.MethodGet, "/builds/build-1/artifact-triggers", nil), "build-1")
	rr := httptest.NewRecorder()
	h.GetBuildArtifactTriggers(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusOK, rr.Code, rr.Body.String())
	}
	data := decodeDataMap(t, rr)
	if data["build_id"] != "build-1" || data["build_trigger_kind"] != "manual" || data["recursive_dispatch_blocked"] != false {
		t.Fatalf("unexpected response metadata: %+v", data)
	}
	summary, ok := data["summary"].(map[string]any)
	if !ok || summary["delivery_count"] != float64(2) || summary["queued_count"] != float64(1) || summary["failed_count"] != float64(1) {
		t.Fatalf("unexpected summary: %+v", data["summary"])
	}
	deliveries, ok := data["deliveries"].([]any)
	if !ok || len(deliveries) != 2 {
		t.Fatalf("unexpected deliveries: %+v", data["deliveries"])
	}
	first, ok := deliveries[0].(map[string]any)
	if !ok {
		t.Fatalf("expected first delivery object, got %T", deliveries[0])
	}
	if first["delivery_id"] != "delivery-1" || first["consumer_job_name"] != "downstream" || first["artifact_name"] != "app.tgz" || first["artifact_size_bytes"] != float64(42) || first["downstream_build_id"] != "build-2" {
		t.Fatalf("unexpected first delivery: %+v", first)
	}
	second, ok := deliveries[1].(map[string]any)
	if !ok {
		t.Fatalf("expected second delivery object, got %T", deliveries[1])
	}
	if second["delivery_id"] != "delivery-2" || second["status"] != "failed" || second["error_message"] != "queue failed" {
		t.Fatalf("unexpected second delivery: %+v", second)
	}
	if _, ok := second["artifact_name"]; ok {
		t.Fatalf("did not expect artifact_name for missing artifact metadata, got %+v", second)
	}
}

func TestBuildHandler_GetBuildArtifactTriggersRecursiveBlockedEmpty(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	buildRepo := &fakeRepo{build: domain.Build{ID: "build-1", ProjectID: "project-1", Status: domain.BuildStatusSuccess, CreatedAt: now, Trigger: domain.BuildTrigger{Kind: domain.BuildTriggerKindArtifact}}}
	buildService := buildsvc.NewBuildService(buildRepo, nil, nil)
	jobService := service.NewJobService(repositorymemory.NewJobRepository(), buildService).WithArtifactTriggerDeliveryRepository(repositorymemory.NewArtifactTriggerDeliveryRepository())

	h := NewBuildHandler(buildService)
	h.SetJobService(jobService)

	req := addBuildIDParam(httptest.NewRequest(http.MethodGet, "/builds/build-1/artifact-triggers", nil), "build-1")
	rr := httptest.NewRecorder()
	h.GetBuildArtifactTriggers(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusOK, rr.Code, rr.Body.String())
	}
	data := decodeDataMap(t, rr)
	if data["recursive_dispatch_blocked"] != true {
		t.Fatalf("expected recursive_dispatch_blocked true, got %+v", data)
	}
	summary, ok := data["summary"].(map[string]any)
	if !ok || summary["delivery_count"] != float64(0) {
		t.Fatalf("unexpected summary: %+v", data["summary"])
	}
	deliveries, ok := data["deliveries"].([]any)
	if !ok || len(deliveries) != 0 {
		t.Fatalf("expected empty deliveries, got %+v", data["deliveries"])
	}
}

func TestBuildHandler_GetBuildArtifactTriggersErrorPaths(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)

	t.Run("missing build id", func(t *testing.T) {
		h := NewBuildHandler(buildsvc.NewBuildService(&fakeRepo{}, nil, nil))
		rr := httptest.NewRecorder()
		h.GetBuildArtifactTriggers(rr, httptest.NewRequest(http.MethodGet, "/builds//artifact-triggers", nil))
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected status %d, got %d body=%s", http.StatusBadRequest, rr.Code, rr.Body.String())
		}
	})

	t.Run("missing job service", func(t *testing.T) {
		buildRepo := &fakeRepo{build: domain.Build{ID: "build-1", ProjectID: "project-1", Status: domain.BuildStatusSuccess, CreatedAt: now, Trigger: domain.BuildTrigger{Kind: domain.BuildTriggerKindManual}}}
		h := NewBuildHandler(buildsvc.NewBuildService(buildRepo, nil, nil))
		req := addBuildIDParam(httptest.NewRequest(http.MethodGet, "/builds/build-1/artifact-triggers", nil), "build-1")
		rr := httptest.NewRecorder()
		h.GetBuildArtifactTriggers(rr, req)
		if rr.Code != http.StatusInternalServerError || !strings.Contains(rr.Body.String(), "job service is not configured") {
			t.Fatalf("unexpected missing job service response: status=%d body=%s", rr.Code, rr.Body.String())
		}
	})

	t.Run("missing delivery repository", func(t *testing.T) {
		buildRepo := &fakeRepo{build: domain.Build{ID: "build-1", ProjectID: "project-1", Status: domain.BuildStatusSuccess, CreatedAt: now, Trigger: domain.BuildTrigger{Kind: domain.BuildTriggerKindManual}}}
		buildService := buildsvc.NewBuildService(buildRepo, nil, nil)
		h := NewBuildHandler(buildService)
		h.SetJobService(service.NewJobService(repositorymemory.NewJobRepository(), buildService))
		req := addBuildIDParam(httptest.NewRequest(http.MethodGet, "/builds/build-1/artifact-triggers", nil), "build-1")
		rr := httptest.NewRecorder()
		h.GetBuildArtifactTriggers(rr, req)
		if rr.Code != http.StatusInternalServerError || !strings.Contains(rr.Body.String(), "artifact trigger delivery repository is not configured") {
			t.Fatalf("unexpected missing delivery repo response: status=%d body=%s", rr.Code, rr.Body.String())
		}
	})

	t.Run("artifact lookup failure maps through service error writer", func(t *testing.T) {
		buildRepo := &fakeRepo{build: domain.Build{ID: "build-1", ProjectID: "project-1", Status: domain.BuildStatusSuccess, CreatedAt: now, Trigger: domain.BuildTrigger{Kind: domain.BuildTriggerKindManual}}}
		artifactRepo := &fakeArtifactRepo{listByBuildErr: repository.ErrBuildNotFound}
		buildService := buildsvc.NewBuildService(buildRepo, nil, nil)
		buildService.SetArtifactPersistence(artifactRepo, nil, "")
		h := NewBuildHandler(buildService)
		h.SetJobService(service.NewJobService(repositorymemory.NewJobRepository(), buildService).WithArtifactTriggerDeliveryRepository(repositorymemory.NewArtifactTriggerDeliveryRepository()))
		req := addBuildIDParam(httptest.NewRequest(http.MethodGet, "/builds/build-1/artifact-triggers", nil), "build-1")
		rr := httptest.NewRecorder()
		h.GetBuildArtifactTriggers(rr, req)
		if rr.Code != http.StatusInternalServerError || !strings.Contains(rr.Body.String(), "internal server error") {
			t.Fatalf("unexpected artifact lookup failure response: status=%d body=%s", rr.Code, rr.Body.String())
		}
	})

	t.Run("job lookup failure becomes generic internal error", func(t *testing.T) {
		buildRepo := &fakeRepo{build: domain.Build{ID: "build-1", ProjectID: "project-1", Status: domain.BuildStatusSuccess, CreatedAt: now, Trigger: domain.BuildTrigger{Kind: domain.BuildTriggerKindManual}}}
		artifactRepo := &fakeArtifactRepo{artifactsByBuild: map[string][]domain.BuildArtifact{"build-1": {{ID: "artifact-1", BuildID: "build-1", Name: "app.tgz", LogicalPath: "dist/app.tgz", SizeBytes: 42, CreatedAt: now}}}}
		buildService := buildsvc.NewBuildService(buildRepo, nil, nil)
		buildService.SetArtifactPersistence(artifactRepo, nil, "")
		jobRepo := &erroringArtifactTriggerJobRepo{JobRepository: repositorymemory.NewJobRepository(), getByIDsErr: errors.New("lookup failed")}
		deliveryRepo := repositorymemory.NewArtifactTriggerDeliveryRepository()
		if _, createDeliveryErr := deliveryRepo.Create(context.Background(), domain.ArtifactTriggerDelivery{ID: "delivery-1", ArtifactID: "artifact-1", ConsumerJobID: "job-downstream", ProducerBuildID: "build-1", ProducerProjectID: "project-1", ProducerJobID: "job-upstream", ArtifactPath: "dist/app.tgz", Status: domain.ArtifactTriggerDeliveryStatusQueued, CreatedAt: now, UpdatedAt: now}); createDeliveryErr != nil {
			t.Fatalf("create delivery failed: %v", createDeliveryErr)
		}
		h := NewBuildHandler(buildService)
		h.SetJobService(service.NewJobService(jobRepo, buildService).WithArtifactTriggerDeliveryRepository(deliveryRepo))
		req := addBuildIDParam(httptest.NewRequest(http.MethodGet, "/builds/build-1/artifact-triggers", nil), "build-1")
		rr := httptest.NewRecorder()
		h.GetBuildArtifactTriggers(rr, req)
		if rr.Code != http.StatusInternalServerError || !strings.Contains(rr.Body.String(), "internal server error") {
			t.Fatalf("unexpected generic internal error response: status=%d body=%s", rr.Code, rr.Body.String())
		}
	})
}

func TestArtifactTriggerHandlerHelpers(t *testing.T) {
	if got := timeFormatRFC3339(); got != time.RFC3339 {
		t.Fatalf("expected RFC3339 layout, got %q", got)
	}
	if got := trimOptionalArtifactTriggerString(nil); got != nil {
		t.Fatalf("expected nil for nil input, got %v", got)
	}
	if got := trimOptionalArtifactTriggerString(stringPtr("   ")); got != nil {
		t.Fatalf("expected nil for blank input, got %v", got)
	}
	if got := trimOptionalArtifactTriggerString(stringPtr(" value ")); got == nil || *got != "value" {
		t.Fatalf("expected trimmed value, got %v", got)
	}
	artifactName, artifactSize := buildArtifactTriggerArtifactMetadata(domain.BuildArtifact{Name: " app.tgz ", SizeBytes: 42})
	if artifactName == nil || *artifactName != "app.tgz" || artifactSize == nil || *artifactSize != 42 {
		t.Fatalf("unexpected artifact trigger helper metadata: name=%v size=%v", artifactName, artifactSize)
	}
	buildService := buildsvc.NewBuildService(&fakeRepo{build: domain.Build{ID: "build-1", ProjectID: "project-1", Status: domain.BuildStatusSuccess, CreatedAt: time.Now().UTC()}}, nil, nil)
	buildService.SetArtifactPersistence(&fakeArtifactRepo{artifactsByBuild: map[string][]domain.BuildArtifact{"build-1": {}}}, nil, "")
	h := NewBuildHandler(buildService)
	artifactName, artifactSize, err := h.buildArtifactTriggerArtifactMetadata(httptest.NewRequest(http.MethodGet, "/", nil), domain.ArtifactTriggerDelivery{ProducerBuildID: "build-1", ArtifactID: "missing"})
	if err != nil || artifactName != nil || artifactSize != nil {
		t.Fatalf("expected missing artifact metadata lookup to return nil metadata without error, got name=%v size=%v err=%v", artifactName, artifactSize, err)
	}
}

func TestBuildHandler_RetryArtifactTriggerDelivery(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	jobRepo := repositorymemory.NewJobRepository()
	buildRepo := repositorymemory.NewBuildRepository()
	deliveryRepo := repositorymemory.NewArtifactBuildDeliveryRepository(jobRepo, buildRepo, repositorymemory.NewExecutionJobRepository(), repositorymemory.NewExecutionJobOutputRepository())
	artifactRepo := &fakeArtifactRepo{artifactsByBuild: map[string][]domain.BuildArtifact{}}
	buildService := buildsvc.NewBuildService(buildRepo, nil, nil)
	buildService.SetArtifactPersistence(artifactRepo, nil, "")
	jobService := service.NewJobService(jobRepo, buildService).WithArtifactTriggerDeliveryRepository(deliveryRepo)

	producerJob, err := jobRepo.Create(ctx, domain.Job{ID: "job-upstream", ProjectID: "project-1", Name: "upstream", Priority: 5, RepositoryURL: "https://github.com/example/repo.git", DefaultRef: "main", PipelineYAML: "version: 1\nsteps:\n  - name: build\n    run: make build\n", Enabled: true, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatalf("create producer job failed: %v", err)
	}
	consumerJob, err := jobRepo.Create(ctx, domain.Job{ID: "job-downstream", ProjectID: "project-1", Name: "downstream", Priority: 5, RepositoryURL: "https://github.com/example/repo.git", DefaultRef: "main", PipelineYAML: "version: 1\nsteps:\n  - name: consume\n    run: echo consume\n", Enabled: true, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatalf("create consumer job failed: %v", err)
	}
	producerBuild, err := buildRepo.CreateQueuedBuild(ctx, domain.Build{ID: "build-upstream", ProjectID: "project-1", JobID: &producerJob.ID, Status: domain.BuildStatusQueued, CreatedAt: now, Trigger: domain.BuildTrigger{Kind: domain.BuildTriggerKindManual}}, nil)
	if err != nil {
		t.Fatalf("create producer build failed: %v", err)
	}
	if _, completeErr := buildRepo.UpdateStatus(ctx, producerBuild.ID, domain.BuildStatusFailed, nil); completeErr != nil {
		t.Fatal(completeErr)
	}
	if _, createArtifactErr := artifactRepo.Create(ctx, domain.BuildArtifact{ID: "artifact-1", BuildID: producerBuild.ID, Name: "app.tgz", LogicalPath: "dist/app.tgz", SizeBytes: 42, CreatedAt: now}); createArtifactErr != nil {
		t.Fatalf("create artifact failed: %v", createArtifactErr)
	}
	errorMessage := "queue failed"
	if _, createFailedDeliveryErr := deliveryRepo.Create(ctx, domain.ArtifactTriggerDelivery{ID: "delivery-1", ArtifactID: "artifact-1", ConsumerJobID: consumerJob.ID, ProducerBuildID: producerBuild.ID, ProducerProjectID: producerBuild.ProjectID, ProducerJobID: producerJob.ID, ArtifactPath: "dist/app.tgz", ErrorMessage: &errorMessage, Status: domain.ArtifactTriggerDeliveryStatusFailed, CreatedAt: now, UpdatedAt: now}); createFailedDeliveryErr != nil {
		t.Fatalf("create failed delivery failed: %v", createFailedDeliveryErr)
	}

	h := NewBuildHandler(buildService)
	h.SetJobService(jobService)
	req := addURLParam(httptest.NewRequest(http.MethodPost, "/artifact-trigger-deliveries/delivery-1/retry", nil), "deliveryID", "delivery-1")
	rr := httptest.NewRecorder()
	h.RetryArtifactTriggerDelivery(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusOK, rr.Code, rr.Body.String())
	}
	data := decodeDataMap(t, rr)
	if data["result"] != "retried" {
		t.Fatalf("unexpected retry response: %+v", data)
	}
	delivery, ok := data["delivery"].(map[string]any)
	if !ok || delivery["delivery_id"] != "delivery-1" || delivery["status"] != "queued" || delivery["artifact_name"] != "app.tgz" {
		t.Fatalf("unexpected delivery payload: %+v", data["delivery"])
	}
	if _, ok := delivery["downstream_build_id"]; !ok {
		t.Fatalf("expected downstream build id in retry payload, got %+v", delivery)
	}

	if _, createPendingDeliveryErr := deliveryRepo.Create(ctx, domain.ArtifactTriggerDelivery{ID: "delivery-pending", ArtifactID: "artifact-pending", ConsumerJobID: consumerJob.ID, ProducerBuildID: producerBuild.ID, ProducerProjectID: producerBuild.ProjectID, ProducerJobID: producerJob.ID, ArtifactPath: "dist/app.tgz", Status: domain.ArtifactTriggerDeliveryStatusPending, CreatedAt: now, UpdatedAt: now}); createPendingDeliveryErr != nil {
		t.Fatalf("create pending delivery failed: %v", createPendingDeliveryErr)
	}
	pendingReq := addURLParam(httptest.NewRequest(http.MethodPost, "/artifact-trigger-deliveries/delivery-pending/retry", nil), "deliveryID", "delivery-pending")
	pendingRes := httptest.NewRecorder()
	h.RetryArtifactTriggerDelivery(pendingRes, pendingReq)
	if pendingRes.Code != http.StatusConflict {
		t.Fatalf("expected pending conflict status %d, got %d body=%s", http.StatusConflict, pendingRes.Code, pendingRes.Body.String())
	}

	missingReq := addURLParam(httptest.NewRequest(http.MethodPost, "/artifact-trigger-deliveries/missing/retry", nil), "deliveryID", "missing")
	missingRes := httptest.NewRecorder()
	h.RetryArtifactTriggerDelivery(missingRes, missingReq)
	if missingRes.Code != http.StatusNotFound {
		t.Fatalf("expected missing status %d, got %d body=%s", http.StatusNotFound, missingRes.Code, missingRes.Body.String())
	}
}

func TestBuildHandler_RetryArtifactTriggerDeliveryErrorPaths(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)

	t.Run("missing delivery id", func(t *testing.T) {
		h := NewBuildHandler(buildsvc.NewBuildService(&fakeRepo{}, nil, nil))
		rr := httptest.NewRecorder()
		h.RetryArtifactTriggerDelivery(rr, httptest.NewRequest(http.MethodPost, "/artifact-trigger-deliveries//retry", nil))
		if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "delivery id is required") {
			t.Fatalf("unexpected missing delivery id response: status=%d body=%s", rr.Code, rr.Body.String())
		}
	})

	t.Run("missing job service", func(t *testing.T) {
		h := NewBuildHandler(buildsvc.NewBuildService(&fakeRepo{}, nil, nil))
		req := addURLParam(httptest.NewRequest(http.MethodPost, "/artifact-trigger-deliveries/delivery-1/retry", nil), "deliveryID", "delivery-1")
		rr := httptest.NewRecorder()
		h.RetryArtifactTriggerDelivery(rr, req)
		if rr.Code != http.StatusInternalServerError || !strings.Contains(rr.Body.String(), "job service is not configured") {
			t.Fatalf("unexpected missing job service response: status=%d body=%s", rr.Code, rr.Body.String())
		}
	})

	t.Run("artifact metadata lookup failure after retry returns internal error", func(t *testing.T) {
		ctx := context.Background()
		jobRepo := repositorymemory.NewJobRepository()
		buildRepo := repositorymemory.NewBuildRepository()
		deliveryRepo := repositorymemory.NewArtifactTriggerDeliveryRepository()
		artifactRepo := &fakeArtifactRepo{artifactsByBuild: map[string][]domain.BuildArtifact{}, listByBuildErrs: []error{nil, repository.ErrBuildNotFound}}
		buildService := buildsvc.NewBuildService(buildRepo, nil, nil)
		buildService.SetArtifactPersistence(artifactRepo, nil, "")
		jobService := service.NewJobService(jobRepo, buildService).WithArtifactTriggerDeliveryRepository(deliveryRepo)
		producerJob, err := jobRepo.Create(ctx, domain.Job{ID: "job-upstream", ProjectID: "project-1", Name: "upstream", Priority: 5, RepositoryURL: "https://github.com/example/repo.git", DefaultRef: "main", PipelineYAML: "version: 1\nsteps:\n  - name: build\n    run: make build\n", Enabled: true, CreatedAt: now, UpdatedAt: now})
		if err != nil {
			t.Fatalf("create producer job failed: %v", err)
		}
		consumerJob, err := jobRepo.Create(ctx, domain.Job{ID: "job-downstream", ProjectID: "project-1", Name: "downstream", Priority: 5, RepositoryURL: "https://github.com/example/repo.git", DefaultRef: "main", PipelineYAML: "version: 1\nsteps:\n  - name: consume\n    run: echo consume\n", Enabled: true, CreatedAt: now, UpdatedAt: now})
		if err != nil {
			t.Fatalf("create consumer job failed: %v", err)
		}
		producerBuild, err := buildRepo.CreateQueuedBuild(ctx, domain.Build{ID: "build-upstream", ProjectID: "project-1", JobID: &producerJob.ID, Status: domain.BuildStatusQueued, CreatedAt: now, Trigger: domain.BuildTrigger{Kind: domain.BuildTriggerKindManual}}, nil)
		if err != nil {
			t.Fatalf("create producer build failed: %v", err)
		}
		if _, completeErr := buildRepo.UpdateStatus(ctx, producerBuild.ID, domain.BuildStatusCanceled, nil); completeErr != nil {
			t.Fatal(completeErr)
		}
		if _, createArtifactErr := artifactRepo.Create(ctx, domain.BuildArtifact{ID: "artifact-1", BuildID: producerBuild.ID, Name: "app.tgz", LogicalPath: "dist/app.tgz", SizeBytes: 42, CreatedAt: now}); createArtifactErr != nil {
			t.Fatalf("create artifact failed: %v", createArtifactErr)
		}
		errorMessage := "queue failed"
		if _, createDeliveryErr := deliveryRepo.Create(ctx, domain.ArtifactTriggerDelivery{ID: "delivery-1", ArtifactID: "artifact-1", ConsumerJobID: consumerJob.ID, ProducerBuildID: producerBuild.ID, ProducerProjectID: producerBuild.ProjectID, ProducerJobID: producerJob.ID, ArtifactPath: "dist/app.tgz", ErrorMessage: &errorMessage, Status: domain.ArtifactTriggerDeliveryStatusFailed, CreatedAt: now, UpdatedAt: now}); createDeliveryErr != nil {
			t.Fatalf("create failed delivery failed: %v", createDeliveryErr)
		}
		h := NewBuildHandler(buildService)
		h.SetJobService(jobService)
		req := addURLParam(httptest.NewRequest(http.MethodPost, "/artifact-trigger-deliveries/delivery-1/retry", nil), "deliveryID", "delivery-1")
		rr := httptest.NewRecorder()
		h.RetryArtifactTriggerDelivery(rr, req)
		if rr.Code != http.StatusInternalServerError || !strings.Contains(rr.Body.String(), "internal server error") {
			t.Fatalf("unexpected metadata lookup failure response: status=%d body=%s", rr.Code, rr.Body.String())
		}
	})

	t.Run("error mapper covers internal and conflict responses", func(t *testing.T) {
		h := NewBuildHandler(buildsvc.NewBuildService(&fakeRepo{}, nil, nil))
		for _, tc := range []struct {
			name       string
			err        error
			statusCode int
			bodyText   string
		}{
			{name: "missing repo", err: service.ErrJobArtifactTriggerDeliveryRepositoryNotConfigured, statusCode: http.StatusInternalServerError, bodyText: service.ErrJobArtifactTriggerDeliveryRepositoryNotConfigured.Error()},
			{name: "missing build service", err: service.ErrJobBuildServiceNotConfigured, statusCode: http.StatusInternalServerError, bodyText: service.ErrJobBuildServiceNotConfigured.Error()},
			{name: "conflict", err: service.ErrArtifactTriggerDeliveryRetryNotSupported, statusCode: http.StatusConflict, bodyText: service.ErrArtifactTriggerDeliveryRetryNotSupported.Error()},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rr := httptest.NewRecorder()
				h.writeArtifactTriggerDeliveryError(rr, tc.err)
				if rr.Code != tc.statusCode || !strings.Contains(rr.Body.String(), tc.bodyText) {
					t.Fatalf("unexpected mapped response: status=%d body=%s", rr.Code, rr.Body.String())
				}
			})
		}
	})
}

func TestBuildHandler_GetBuildSteps_HappyPathOrdered(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	workerID := "worker-1"
	exitCode := 0
	stdout := "lint ok\n"
	stderr := ""
	repo := &fakeRepo{
		build: domain.Build{ID: "build-1", ProjectID: "project-1", Status: domain.BuildStatusRunning, CreatedAt: now},
		steps: map[string][]domain.BuildStep{
			"build-1": {
				{ID: "step-2", BuildID: "build-1", StepIndex: 1, Name: "test", Command: "go", Args: []string{"test", "./..."}, Status: domain.BuildStepStatusPending},
				{ID: "step-1", BuildID: "build-1", StepIndex: 0, Name: "checkout", Command: "sh", Args: []string{"-c", "echo hello"}, Status: domain.BuildStepStatusSuccess, WorkerID: &workerID, StartedAt: &now, FinishedAt: &now, ExitCode: &exitCode, Stdout: &stdout, Stderr: &stderr},
			},
		},
	}
	h := NewBuildHandler(buildsvc.NewBuildService(repo, nil, nil))

	stepsReq := addBuildIDParam(httptest.NewRequest(http.MethodGet, "/builds/build-1/steps", nil), "build-1")
	stepsRes := httptest.NewRecorder()
	h.GetBuildSteps(stepsRes, stepsReq)
	if stepsRes.Code != http.StatusOK {
		t.Fatalf("expected steps status %d, got %d", http.StatusOK, stepsRes.Code)
	}
	stepsData := decodeDataMap(t, stepsRes)
	if stepsData["build_id"] != "build-1" {
		t.Fatalf("expected build_id build-1, got %v", stepsData["build_id"])
	}
	steps, ok := stepsData["steps"].([]any)
	if !ok {
		t.Fatalf("expected steps array, got %T", stepsData["steps"])
	}
	if len(steps) != 2 {
		t.Fatalf("expected two steps, got %d", len(steps))
	}
	first, ok := steps[0].(map[string]any)
	if !ok {
		t.Fatalf("expected first step object, got %T", steps[0])
	}
	second, ok := steps[1].(map[string]any)
	if !ok {
		t.Fatalf("expected second step object, got %T", steps[1])
	}
	if first["step_index"] != float64(0) || second["step_index"] != float64(1) {
		t.Fatalf("expected steps ordered by step_index asc, got first=%v second=%v", first["step_index"], second["step_index"])
	}
	for _, field := range []string{"id", "build_id", "step_index", "name", "command", "status", "worker_id", "started_at", "finished_at", "exit_code", "stdout", "stderr", "error_message"} {
		if _, ok := first[field]; !ok {
			t.Fatalf("expected step field %q, got %v", field, first)
		}
	}
	if first["command"] != "echo hello" {
		t.Fatalf("expected command %q, got %v", "echo hello", first["command"])
	}
	if second["command"] != "go test ./..." {
		t.Fatalf("expected command %q, got %v", "go test ./...", second["command"])
	}
	if first["stdout"] != stdout {
		t.Fatalf("expected stdout %q, got %v", stdout, first["stdout"])
	}
	if first["stderr"] != stderr {
		t.Fatalf("expected stderr %q, got %v", stderr, first["stderr"])
	}
}

func TestBuildHandler_GetBuildSteps_NotFound(t *testing.T) {
	h := NewBuildHandler(buildsvc.NewBuildService(&fakeRepo{getErr: repository.ErrBuildNotFound}, nil, nil))
	stepsReq := addBuildIDParam(httptest.NewRequest(http.MethodGet, "/builds/missing/steps", nil), "missing")
	stepsRes := httptest.NewRecorder()

	h.GetBuildSteps(stepsRes, stepsReq)

	if stepsRes.Code != http.StatusNotFound {
		t.Fatalf("expected status %d, got %d", http.StatusNotFound, stepsRes.Code)
	}
	if got := decodeErrorMessage(t, stepsRes); got != "build not found" {
		t.Fatalf("expected build not found error, got %q", got)
	}
}

func TestBuildHandler_GetBuildSteps_EmptyForExistingBuild(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	repo := &fakeRepo{build: domain.Build{ID: "build-1", ProjectID: "project-1", Status: domain.BuildStatusQueued, CreatedAt: now}}
	h := NewBuildHandler(buildsvc.NewBuildService(repo, nil, nil))

	stepsReq := addBuildIDParam(httptest.NewRequest(http.MethodGet, "/builds/build-1/steps", nil), "build-1")
	stepsRes := httptest.NewRecorder()

	h.GetBuildSteps(stepsRes, stepsReq)

	if stepsRes.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, stepsRes.Code)
	}
	stepsData := decodeDataMap(t, stepsRes)
	steps, ok := stepsData["steps"].([]any)
	if !ok {
		t.Fatalf("expected steps array, got %T", stepsData["steps"])
	}
	if len(steps) != 0 {
		t.Fatalf("expected empty steps array, got %d", len(steps))
	}
}

func TestBuildHandler_GetBuildLogs(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	repo := &fakeRepo{
		build: domain.Build{ID: "build-1", ProjectID: "project-1", Status: domain.BuildStatusRunning, CreatedAt: now},
		steps: map[string][]domain.BuildStep{
			"build-1": {
				{ID: "step-1", BuildID: "build-1", StepIndex: 0, Name: "setup", Status: domain.BuildStepStatusRunning},
			},
		},
	}
	logSink := logs.NewMemorySink()
	_, _ = logSink.AppendStepLogChunk(context.Background(), logs.StepLogChunk{BuildID: "build-1", StepID: "step-1", StepIndex: 0, StepName: "setup", Stream: logs.StepLogStreamStdout, ChunkText: "setup-line", CreatedAt: now})
	h := NewBuildHandler(buildsvc.NewBuildService(repo, nil, logSink))

	logsReq := addBuildIDParam(httptest.NewRequest(http.MethodGet, "/builds/build-1/logs", nil), "build-1")
	logsRes := httptest.NewRecorder()
	h.GetBuildLogs(logsRes, logsReq)
	if logsRes.Code != http.StatusOK {
		t.Fatalf("expected logs status %d, got %d", http.StatusOK, logsRes.Code)
	}
	logsData := decodeDataMap(t, logsRes)
	if logsData["build_id"] != "build-1" {
		t.Fatalf("expected build_id build-1, got %v", logsData["build_id"])
	}
	if logsData["truncated"] != false {
		t.Fatalf("expected truncated false, got %v", logsData["truncated"])
	}
	logsList, ok := logsData["logs"].([]any)
	if !ok || len(logsList) != 1 {
		t.Fatalf("expected one log entry, got %+v", logsData["logs"])
	}
	entry, ok := logsList[0].(map[string]any)
	if !ok {
		t.Fatalf("expected object log entry, got %T", logsList[0])
	}
	if entry["line"] != "setup-line" || entry["message"] != "setup-line" {
		t.Fatalf("unexpected log entry payload: %+v", entry)
	}
}

func TestBuildHandler_GetBuildLogs_FilteredByStepAndTail(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	exitCode := 1
	repo := &fakeRepo{
		build: domain.Build{ID: "build-1", ProjectID: "project-1", Status: domain.BuildStatusFailed, CreatedAt: now},
		steps: map[string][]domain.BuildStep{
			"build-1": {
				{ID: "step-1", BuildID: "build-1", StepIndex: 0, Name: "setup", Status: domain.BuildStepStatusSuccess},
				{ID: "step-2", BuildID: "build-1", StepIndex: 1, Name: "test", Status: domain.BuildStepStatusFailed, ExitCode: &exitCode},
			},
		},
	}
	logSink := logs.NewMemorySink()
	_, _ = logSink.AppendStepLogChunk(context.Background(), logs.StepLogChunk{BuildID: "build-1", StepID: "step-1", StepIndex: 0, StepName: "setup", Stream: logs.StepLogStreamStdout, ChunkText: "setup-line", CreatedAt: now})
	_, _ = logSink.AppendStepLogChunk(context.Background(), logs.StepLogChunk{BuildID: "build-1", StepID: "step-2", StepIndex: 1, StepName: "test", Stream: logs.StepLogStreamStdout, ChunkText: "test-line-1", CreatedAt: now.Add(time.Second)})
	_, _ = logSink.AppendStepLogChunk(context.Background(), logs.StepLogChunk{BuildID: "build-1", StepID: "step-2", StepIndex: 1, StepName: "test", Stream: logs.StepLogStreamStderr, ChunkText: "test-line-2", CreatedAt: now.Add(2 * time.Second)})
	h := NewBuildHandler(buildsvc.NewBuildService(repo, nil, logSink))

	req := addBuildIDParam(httptest.NewRequest(http.MethodGet, "/builds/build-1/logs?failed=true&tail=1", nil), "build-1")
	res := httptest.NewRecorder()

	h.GetBuildLogs(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, res.Code)
	}
	data := decodeDataMap(t, res)
	selectedStep, ok := data["selected_step"].(map[string]any)
	if !ok {
		t.Fatalf("expected selected_step object, got %T", data["selected_step"])
	}
	if selectedStep["step_index"] != float64(1) || selectedStep["name"] != "test" || selectedStep["status"] != "failed" {
		t.Fatalf("unexpected selected_step payload: %+v", selectedStep)
	}
	if data["truncated"] != true {
		t.Fatalf("expected truncated true, got %v", data["truncated"])
	}
	logsList, ok := data["logs"].([]any)
	if !ok || len(logsList) != 1 {
		t.Fatalf("expected single tailed log entry, got %+v", data["logs"])
	}
	entry, ok := logsList[0].(map[string]any)
	if !ok {
		t.Fatalf("expected object log entry, got %T", logsList[0])
	}
	if entry["step_index"] != float64(1) || entry["stream"] != "stderr" || entry["line"] != "test-line-2" {
		t.Fatalf("unexpected tailed log entry payload: %+v", entry)
	}
}

func TestBuildHandler_GetBuildLogs_DefaultTailAndCap(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	repo := &fakeRepo{
		build: domain.Build{ID: "build-1", ProjectID: "project-1", Status: domain.BuildStatusRunning, CreatedAt: now},
		steps: map[string][]domain.BuildStep{
			"build-1": {
				{ID: "step-1", BuildID: "build-1", StepIndex: 0, Name: "setup", Status: domain.BuildStepStatusRunning},
			},
		},
	}
	logSink := logs.NewMemorySink()
	for idx := 0; idx < 600; idx++ {
		_, appendErr := logSink.AppendStepLogChunk(context.Background(), logs.StepLogChunk{BuildID: "build-1", StepID: "step-1", StepIndex: 0, StepName: "setup", Stream: logs.StepLogStreamStdout, ChunkText: fmt.Sprintf("line-%03d", idx), CreatedAt: now.Add(time.Duration(idx) * time.Second)})
		if appendErr != nil {
			t.Fatalf("append chunk failed at index %d: %v", idx, appendErr)
		}
	}
	h := NewBuildHandler(buildsvc.NewBuildService(repo, nil, logSink))

	req := addBuildIDParam(httptest.NewRequest(http.MethodGet, "/builds/build-1/logs", nil), "build-1")
	res := httptest.NewRecorder()
	h.GetBuildLogs(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, res.Code)
	}
	data := decodeDataMap(t, res)
	if data["truncated"] != true {
		t.Fatalf("expected truncated true, got %v", data["truncated"])
	}
	logsList, ok := data["logs"].([]any)
	if !ok || len(logsList) != defaultBuildLogsTail {
		t.Fatalf("expected %d logs, got %+v", defaultBuildLogsTail, data["logs"])
	}
	first, _ := logsList[0].(map[string]any)
	last, _ := logsList[len(logsList)-1].(map[string]any)
	if first["line"] != "line-100" || last["line"] != "line-599" {
		t.Fatalf("unexpected default tail window: first=%+v last=%+v", first, last)
	}

	req = addBuildIDParam(httptest.NewRequest(http.MethodGet, "/builds/build-1/logs?tail=999999", nil), "build-1")
	res = httptest.NewRecorder()
	h.GetBuildLogs(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, res.Code)
	}
	data = decodeDataMap(t, res)
	logsList, ok = data["logs"].([]any)
	if !ok || len(logsList) != 600 {
		t.Fatalf("expected full log list capped by available entries, got %+v", data["logs"])
	}
	if data["truncated"] != false {
		t.Fatalf("expected truncated false when available entries fit inside cap, got %v", data["truncated"])
	}
}

func TestBuildHandler_GetBuildLogs_InvalidFilters(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	repo := &fakeRepo{
		build: domain.Build{ID: "build-1", ProjectID: "project-1", Status: domain.BuildStatusFailed, CreatedAt: now},
		steps: map[string][]domain.BuildStep{
			"build-1": {
				{ID: "step-1", BuildID: "build-1", StepIndex: 0, Name: "setup", Status: domain.BuildStepStatusFailed},
				{ID: "step-2", BuildID: "build-1", StepIndex: 1, Name: "test", Status: domain.BuildStepStatusFailed},
			},
		},
	}
	h := NewBuildHandler(buildsvc.NewBuildService(repo, nil, logs.NewMemorySink()))

	tests := []struct {
		name       string
		url        string
		wantStatus int
		wantText   string
	}{
		{name: "step and failed", url: "/builds/build-1/logs?step=0&failed=true", wantStatus: http.StatusBadRequest, wantText: "step and failed cannot be used together"},
		{name: "bad step", url: "/builds/build-1/logs?step=nope", wantStatus: http.StatusBadRequest, wantText: "step must be a non-negative integer"},
		{name: "missing step", url: "/builds/build-1/logs?step=9", wantStatus: http.StatusNotFound, wantText: "build step not found"},
		{name: "negative tail", url: "/builds/build-1/logs?tail=-1", wantStatus: http.StatusBadRequest, wantText: "tail must be a positive integer"},
		{name: "bad tail", url: "/builds/build-1/logs?tail=0", wantStatus: http.StatusBadRequest, wantText: "tail must be a positive integer"},
		{name: "ambiguous failed", url: "/builds/build-1/logs?failed=true", wantStatus: http.StatusBadRequest, wantText: "failed step selection requires exactly one failed step"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := addBuildIDParam(httptest.NewRequest(http.MethodGet, tc.url, nil), "build-1")
			res := httptest.NewRecorder()

			h.GetBuildLogs(res, req)

			if res.Code != tc.wantStatus {
				t.Fatalf("expected status %d, got %d", tc.wantStatus, res.Code)
			}
			if got := decodeErrorMessage(t, res); got != tc.wantText {
				t.Fatalf("expected message %q, got %q", tc.wantText, got)
			}
		})
	}
}

func TestBuildHandler_GetBuildStepLogs(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	repo := &fakeRepo{build: domain.Build{ID: "build-1", ProjectID: "project-1", Status: domain.BuildStatusRunning, CreatedAt: now}}
	logSink := logs.NewMemorySink()

	_, _ = logSink.AppendStepLogChunk(context.Background(), logs.StepLogChunk{BuildID: "build-1", StepID: "step-1", StepIndex: 0, StepName: "setup", Stream: logs.StepLogStreamStdout, ChunkText: "line-1", CreatedAt: now})
	_, _ = logSink.AppendStepLogChunk(context.Background(), logs.StepLogChunk{BuildID: "build-1", StepID: "step-1", StepIndex: 0, StepName: "setup", Stream: logs.StepLogStreamStderr, ChunkText: "line-2", CreatedAt: now.Add(time.Second)})

	h := NewBuildHandler(buildsvc.NewBuildService(repo, nil, logSink))
	req := addStepIndexParam(addBuildIDParam(httptest.NewRequest(http.MethodGet, "/builds/build-1/steps/0/logs?after=0&limit=10", nil), "build-1"), "0")
	res := httptest.NewRecorder()

	h.GetBuildStepLogs(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, res.Code)
	}
	data := decodeDataMap(t, res)
	if data["build_id"] != "build-1" {
		t.Fatalf("expected build_id build-1, got %v", data["build_id"])
	}
	if data["step_index"] != float64(0) {
		t.Fatalf("expected step_index 0, got %v", data["step_index"])
	}
	chunks, ok := data["chunks"].([]any)
	if !ok {
		t.Fatalf("expected chunks array, got %T", data["chunks"])
	}
	if len(chunks) != 2 {
		t.Fatalf("expected 2 chunks, got %d", len(chunks))
	}
}

func TestBuildHandler_GetBuildStepLogs_InvalidInputs(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	repo := &fakeRepo{build: domain.Build{ID: "build-1", ProjectID: "project-1", Status: domain.BuildStatusRunning, CreatedAt: now}}
	h := NewBuildHandler(buildsvc.NewBuildService(repo, nil, logs.NewMemorySink()))

	tests := []struct {
		name     string
		buildID  string
		stepID   string
		url      string
		wantText string
	}{
		{name: "missing build id", buildID: "", stepID: "0", url: "/builds//steps/0/logs", wantText: "build id is required"},
		{name: "missing step index", buildID: "build-1", stepID: "", url: "/builds/build-1/steps//logs", wantText: "step index is required"},
		{name: "invalid step index", buildID: "build-1", stepID: "nope", url: "/builds/build-1/steps/nope/logs", wantText: "step index must be a non-negative integer"},
		{name: "negative step index", buildID: "build-1", stepID: "-1", url: "/builds/build-1/steps/-1/logs", wantText: "step index must be a non-negative integer"},
		{name: "invalid after", buildID: "build-1", stepID: "0", url: "/builds/build-1/steps/0/logs?after=bad", wantText: "invalid 'after' query parameter"},
		{name: "negative after", buildID: "build-1", stepID: "0", url: "/builds/build-1/steps/0/logs?after=-1", wantText: "invalid 'after' query parameter"},
		{name: "invalid limit", buildID: "build-1", stepID: "0", url: "/builds/build-1/steps/0/logs?limit=bad", wantText: "invalid 'limit' query parameter"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := addStepIndexParam(addBuildIDParam(httptest.NewRequest(http.MethodGet, tc.url, nil), tc.buildID), tc.stepID)
			res := httptest.NewRecorder()

			h.GetBuildStepLogs(res, req)

			if res.Code != http.StatusBadRequest {
				t.Fatalf("expected status %d, got %d", http.StatusBadRequest, res.Code)
			}
			if got := decodeErrorMessage(t, res); got != tc.wantText {
				t.Fatalf("expected message %q, got %q", tc.wantText, got)
			}
		})
	}
}

func TestBuildHandler_LogQueryParsers(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/logs?after=12&limit=25&bad=nope", nil)

	if got := parseQueryInt64(req, "after", 7); got != 12 {
		t.Fatalf("expected parsed after 12, got %d", got)
	}
	if got := parseQueryInt64(req, "missing", 7); got != 7 {
		t.Fatalf("expected int64 fallback 7, got %d", got)
	}
	if got := parseQueryInt64(req, "bad", 7); got != 7 {
		t.Fatalf("expected invalid int64 fallback 7, got %d", got)
	}
	if got := parseQueryInt(req, "limit", 3); got != 25 {
		t.Fatalf("expected parsed limit 25, got %d", got)
	}
	if got := parseQueryInt(req, "missing", 3); got != 3 {
		t.Fatalf("expected int fallback 3, got %d", got)
	}
	if got := parseQueryInt(req, "bad", 3); got != 3 {
		t.Fatalf("expected invalid int fallback 3, got %d", got)
	}
}

func TestBuildHandler_QueueBuild_WithTemplate(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	repo := &fakeRepo{build: domain.Build{ID: "build-1", ProjectID: "project-1", Status: domain.BuildStatusPending, CreatedAt: now}}
	h := NewBuildHandler(buildsvc.NewBuildService(repo, nil, nil))

	queueReq := addBuildIDParam(
		httptest.NewRequest(http.MethodPost, "/builds/build-1/queue", bytes.NewBufferString(`{"template":"test"}`)),
		"build-1",
	)
	queueRes := httptest.NewRecorder()
	h.QueueBuild(queueRes, queueReq)

	if queueRes.Code != http.StatusOK {
		t.Fatalf("expected queue status %d, got %d", http.StatusOK, queueRes.Code)
	}

	stepsReq := addBuildIDParam(httptest.NewRequest(http.MethodGet, "/builds/build-1/steps", nil), "build-1")
	stepsRes := httptest.NewRecorder()
	h.GetBuildSteps(stepsRes, stepsReq)
	if stepsRes.Code != http.StatusOK {
		t.Fatalf("expected steps status %d, got %d", http.StatusOK, stepsRes.Code)
	}

	stepsData := decodeDataMap(t, stepsRes)
	steps, ok := stepsData["steps"].([]any)
	if !ok {
		t.Fatalf("expected steps array, got %T", stepsData["steps"])
	}
	if len(steps) != 3 {
		t.Fatalf("expected 3 steps for test template, got %d", len(steps))
	}

	expectedNames := []string{"setup", "test", "teardown"}
	for idx, expectedName := range expectedNames {
		stepMap, ok := steps[idx].(map[string]any)
		if !ok {
			t.Fatalf("expected step object, got %T", steps[idx])
		}
		if stepMap["step_index"] != float64(idx) {
			t.Fatalf("expected step_index %d, got %v", idx, stepMap["step_index"])
		}
		if stepMap["name"] != expectedName {
			t.Fatalf("expected step name %q, got %v", expectedName, stepMap["name"])
		}
	}
}

func TestBuildHandler_QueueBuild_EmptyBodyUsesDefaultTemplate(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	repo := &fakeRepo{build: domain.Build{ID: "build-1", ProjectID: "project-1", Status: domain.BuildStatusPending, CreatedAt: now}}
	h := NewBuildHandler(buildsvc.NewBuildService(repo, nil, nil))

	queueReq := addBuildIDParam(httptest.NewRequest(http.MethodPost, "/builds/build-1/queue", nil), "build-1")
	queueRes := httptest.NewRecorder()
	h.QueueBuild(queueRes, queueReq)

	if queueRes.Code != http.StatusOK {
		t.Fatalf("expected queue status %d, got %d", http.StatusOK, queueRes.Code)
	}

	stepsReq := addBuildIDParam(httptest.NewRequest(http.MethodGet, "/builds/build-1/steps", nil), "build-1")
	stepsRes := httptest.NewRecorder()
	h.GetBuildSteps(stepsRes, stepsReq)
	if stepsRes.Code != http.StatusOK {
		t.Fatalf("expected steps status %d, got %d", http.StatusOK, stepsRes.Code)
	}

	stepsData := decodeDataMap(t, stepsRes)
	steps, ok := stepsData["steps"].([]any)
	if !ok {
		t.Fatalf("expected steps array, got %T", stepsData["steps"])
	}
	if len(steps) != 1 {
		t.Fatalf("expected 1 default step, got %d", len(steps))
	}

	stepMap, ok := steps[0].(map[string]any)
	if !ok {
		t.Fatalf("expected step object, got %T", steps[0])
	}
	if stepMap["name"] != "default" {
		t.Fatalf("expected default step name, got %v", stepMap["name"])
	}
}

func TestBuildHandler_QueueBuild_CustomTemplateWithCommands(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	repo := &fakeRepo{build: domain.Build{ID: "build-1", ProjectID: "project-1", Status: domain.BuildStatusPending, CreatedAt: now}}
	h := NewBuildHandler(buildsvc.NewBuildService(repo, nil, nil))

	body := `{"template":"custom","steps":[{"command":"echo ok && exit 0"},{"name":"fail","command":"echo fail && exit 1"}]}`
	queueReq := addBuildIDParam(httptest.NewRequest(http.MethodPost, "/builds/build-1/queue", bytes.NewBufferString(body)), "build-1")
	queueRes := httptest.NewRecorder()
	h.QueueBuild(queueRes, queueReq)

	if queueRes.Code != http.StatusOK {
		t.Fatalf("expected queue status %d, got %d", http.StatusOK, queueRes.Code)
	}

	stepsReq := addBuildIDParam(httptest.NewRequest(http.MethodGet, "/builds/build-1/steps", nil), "build-1")
	stepsRes := httptest.NewRecorder()
	h.GetBuildSteps(stepsRes, stepsReq)

	if stepsRes.Code != http.StatusOK {
		t.Fatalf("expected steps status %d, got %d", http.StatusOK, stepsRes.Code)
	}

	stepsData := decodeDataMap(t, stepsRes)
	steps, ok := stepsData["steps"].([]any)
	if !ok {
		t.Fatalf("expected steps array, got %T", stepsData["steps"])
	}
	if len(steps) != 2 {
		t.Fatalf("expected 2 custom steps, got %d", len(steps))
	}

	first, ok := steps[0].(map[string]any)
	if !ok {
		t.Fatalf("expected first step object, got %T", steps[0])
	}
	second, ok := steps[1].(map[string]any)
	if !ok {
		t.Fatalf("expected second step object, got %T", steps[1])
	}
	if first["name"] != "step-1" {
		t.Fatalf("expected generated first step name step-1, got %v", first["name"])
	}
	if second["name"] != "fail" {
		t.Fatalf("expected explicit second step name fail, got %v", second["name"])
	}
}

func TestBuildHandler_QueueBuild_CustomTemplateValidationErrors(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	repo := &fakeRepo{build: domain.Build{ID: "build-1", ProjectID: "project-1", Status: domain.BuildStatusPending, CreatedAt: now}}
	h := NewBuildHandler(buildsvc.NewBuildService(repo, nil, nil))

	missingStepsReq := addBuildIDParam(
		httptest.NewRequest(http.MethodPost, "/builds/build-1/queue", bytes.NewBufferString(`{"template":"custom","steps":[]}`)),
		"build-1",
	)
	missingStepsRes := httptest.NewRecorder()
	h.QueueBuild(missingStepsRes, missingStepsReq)
	if missingStepsRes.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d for missing custom steps, got %d", http.StatusBadRequest, missingStepsRes.Code)
	}
	if got := decodeErrorMessage(t, missingStepsRes); got != buildsvc.ErrCustomTemplateStepsRequired.Error() {
		t.Fatalf("expected error %q, got %q", buildsvc.ErrCustomTemplateStepsRequired.Error(), got)
	}

	emptyCommandReq := addBuildIDParam(
		httptest.NewRequest(http.MethodPost, "/builds/build-1/queue", bytes.NewBufferString(`{"template":"custom","steps":[{"command":"  "}]}`)),
		"build-1",
	)
	emptyCommandRes := httptest.NewRecorder()
	h.QueueBuild(emptyCommandRes, emptyCommandReq)
	if emptyCommandRes.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d for empty custom command, got %d", http.StatusBadRequest, emptyCommandRes.Code)
	}
	if got := decodeErrorMessage(t, emptyCommandRes); got != buildsvc.ErrCustomTemplateStepCommandRequired.Error() {
		t.Fatalf("expected error %q, got %q", buildsvc.ErrCustomTemplateStepCommandRequired.Error(), got)
	}
}
