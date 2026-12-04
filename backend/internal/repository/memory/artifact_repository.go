package memory

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/radiation/coyote-ci/backend/internal/domain"
	"github.com/radiation/coyote-ci/backend/internal/repository"
)

// ArtifactRepository is an in-memory implementation of repository.ArtifactRepository.
type ArtifactRepository struct {
	mu         sync.RWMutex
	artifacts  []domain.BuildArtifact
	builds     map[string]domain.Build
	packages   map[string]string
	deliveries *ArtifactTriggerDeliveryRepository
}

func NewPublishingArtifactRepository(deliveries *ArtifactTriggerDeliveryRepository) *ArtifactRepository {
	return &ArtifactRepository{deliveries: deliveries, builds: make(map[string]domain.Build)}
}

func NewArtifactRepository() *ArtifactRepository {
	return &ArtifactRepository{}
}

func (r *ArtifactRepository) SeedBuilds(builds ...domain.Build) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.builds == nil {
		r.builds = make(map[string]domain.Build, len(builds))
	}
	for _, build := range builds {
		r.builds[build.ID] = build
	}
}

func (r *ArtifactRepository) Create(_ context.Context, artifact domain.BuildArtifact) (domain.BuildArtifact, error) {
	return r.create(artifact, "", "")
}

func (r *ArtifactRepository) CreateIfClaimed(_ context.Context, artifact domain.BuildArtifact, executionID, digest string) (domain.BuildArtifact, error) {
	if executionID == "" || digest == "" || r.deliveries == nil || r.deliveries.jobs == nil {
		return domain.BuildArtifact{}, repository.ErrWorkloadDenied
	}
	return r.create(artifact, executionID, digest)
}

func (r *ArtifactRepository) create(artifact domain.BuildArtifact, executionID, digest string) (domain.BuildArtifact, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if deliveries := r.deliveries; deliveries != nil {
		deliveries.mu.Lock()
		defer deliveries.mu.Unlock()
		if executionID != "" {
			deliveries.jobs.mu.RLock()
			defer deliveries.jobs.mu.RUnlock()
			job := deliveries.jobs.jobsByID[executionID]
			if job.BuildID != artifact.BuildID || job.Status != domain.ExecutionJobStatusRunning || job.ClaimToken == nil || job.ClaimExpiresAt == nil || !job.ClaimExpiresAt.After(time.Now()) || domain.ExecutionJobClaimDigest(*job.ClaimToken) != digest {
				return domain.BuildArtifact{}, repository.ErrWorkloadLeaseTransition
			}
		}
	}

	for _, existing := range r.artifacts {
		if existing.ID == artifact.ID {
			return domain.BuildArtifact{}, repository.ErrArtifactConflict
		}
		if existing.BuildID != artifact.BuildID || existing.LogicalPath != artifact.LogicalPath {
			continue
		}
		// Step-scoped: conflict only when step_id matches.
		if existing.StepID != nil && artifact.StepID != nil && *existing.StepID == *artifact.StepID {
			return domain.BuildArtifact{}, repository.ErrArtifactConflict
		}
		// Shared-scoped: conflict when both have nil step_id.
		if existing.StepID == nil && artifact.StepID == nil {
			return domain.BuildArtifact{}, repository.ErrArtifactConflict
		}
	}
	if deliveries := r.deliveries; deliveries != nil {
		deliveries.consumers.mu.RLock()
		defer deliveries.consumers.mu.RUnlock()
		deliveries.builds.mu.RLock()
		defer deliveries.builds.mu.RUnlock()
		producer, ok := deliveries.builds.builds[artifact.BuildID]
		if !ok {
			return domain.BuildArtifact{}, repository.ErrArtifactNotFound
		}
		var pending []domain.ArtifactTriggerDelivery
		for _, job := range deliveries.consumers.jobs {
			if producer.JobID == nil || job.ID == *producer.JobID || producer.Trigger.Kind == domain.BuildTriggerKindArtifact || !job.Enabled || job.ProjectID != producer.ProjectID {
				continue
			}
			for _, trigger := range domain.NormalizeJobArtifactTriggers(job.ArtifactTriggers) {
				if trigger.ProducerJobID == *producer.JobID && trigger.Path == artifact.LogicalPath {
					if _, exists := deliveries.index[artifactTriggerDeliveryKey(artifact.ID, job.ID)]; exists {
						return domain.BuildArtifact{}, repository.ErrArtifactTriggerDeliveryDuplicate
					}
					pending = append(pending, domain.ArtifactTriggerDelivery{ProducerProjectID: producer.ProjectID, ProducerBuildID: producer.ID, ProducerJobID: *producer.JobID, ConsumerJobID: job.ID, ArtifactID: artifact.ID, ArtifactPath: artifact.LogicalPath, Status: domain.ArtifactTriggerDeliveryStatusPending})
					break
				}
			}
		}
		for _, delivery := range pending {
			deliveries.insertLocked(delivery)
		}
		r.builds[producer.ID] = producer
	}
	if artifact.PackageID == "" {
		artifact.PackageID = r.packageIDLocked(artifact.BuildID, artifact.LogicalPath)
	}

	r.artifacts = append(r.artifacts, artifact)
	return artifact, nil
}

func (r *ArtifactRepository) ListByBuildID(_ context.Context, buildID string) ([]domain.BuildArtifact, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]domain.BuildArtifact, 0)
	for _, a := range r.artifacts {
		if a.BuildID == buildID {
			out = append(out, a)
		}
	}
	return out, nil
}

func (r *ArtifactRepository) Browse(_ context.Context, params repository.BrowseArtifactsParams) ([]domain.ArtifactRecord, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	trimmedQuery := strings.TrimSpace(strings.ToLower(params.Query))
	records := make([]domain.ArtifactRecord, 0, len(r.artifacts))
	for _, artifact := range r.artifacts {
		build := r.builds[artifact.BuildID]
		if build.ID == "" {
			build = domain.Build{ID: artifact.BuildID, CreatedAt: artifact.CreatedAt}
		}
		if strings.TrimSpace(params.ProjectID) != "" && build.ProjectID != params.ProjectID {
			continue
		}
		if strings.TrimSpace(params.JobID) != "" {
			if build.JobID == nil || strings.TrimSpace(*build.JobID) != strings.TrimSpace(params.JobID) {
				continue
			}
		}
		if trimmedQuery != "" && !matchesBrowseQuery(trimmedQuery, artifact, build) {
			continue
		}
		records = append(records, domain.ArtifactRecord{
			Artifact: artifact,
			Build:    build,
		})
	}

	items := domain.GroupArtifacts(records)
	if params.Type != "" {
		filtered := make([]domain.Artifact, 0, len(items))
		for _, item := range items {
			if item.ArtifactType == params.Type {
				filtered = append(filtered, item)
			}
		}
		items = filtered
	}

	start := params.Offset
	if start > len(items) {
		start = len(items)
	}
	end := len(items)
	if params.Limit > 0 && start+params.Limit < end {
		end = start + params.Limit
	}

	out := make([]domain.ArtifactRecord, 0)
	for _, item := range items[start:end] {
		for _, version := range item.Versions {
			out = append(out, domain.ArtifactRecord(version))
		}
	}
	return out, nil
}

func matchesBrowseQuery(query string, artifact domain.BuildArtifact, build domain.Build) bool {
	if strings.Contains(strings.ToLower(strings.TrimSpace(artifact.Name)), query) {
		return true
	}
	if strings.Contains(strings.ToLower(strings.TrimSpace(artifact.LogicalPath)), query) {
		return true
	}
	if strings.Contains(strings.ToLower(strings.TrimSpace(build.ProjectID)), query) {
		return true
	}
	if build.JobID != nil && strings.Contains(strings.ToLower(strings.TrimSpace(*build.JobID)), query) {
		return true
	}
	return false
}

func (r *ArtifactRepository) GetByID(_ context.Context, buildID string, artifactID string) (domain.BuildArtifact, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	for _, a := range r.artifacts {
		if a.BuildID == buildID && a.ID == artifactID {
			return a, nil
		}
	}
	return domain.BuildArtifact{}, repository.ErrArtifactNotFound
}

func (r *ArtifactRepository) ListByStepID(_ context.Context, stepID string) ([]domain.BuildArtifact, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]domain.BuildArtifact, 0)
	for _, a := range r.artifacts {
		if a.StepID != nil && *a.StepID == stepID {
			out = append(out, a)
		}
	}
	return out, nil
}

func (r *ArtifactRepository) packageIDLocked(buildID string, logicalPath string) string {
	if r.packages == nil {
		r.packages = make(map[string]string)
	}
	build := r.builds[buildID]
	scopeID := buildID
	if build.JobID != nil && strings.TrimSpace(*build.JobID) != "" {
		scopeID = strings.TrimSpace(*build.JobID)
	}
	key := scopeID + "::" + strings.TrimSpace(logicalPath)
	if packageID, ok := r.packages[key]; ok {
		return packageID
	}
	packageID := key
	r.packages[key] = packageID
	return packageID
}
