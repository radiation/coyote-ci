package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/radiation/coyote-ci/backend/internal/api"
	"github.com/radiation/coyote-ci/backend/internal/domain"
	"github.com/radiation/coyote-ci/backend/internal/repository"
	"github.com/radiation/coyote-ci/backend/internal/service"
	"github.com/radiation/coyote-ci/backend/internal/workspace"
)

type workspaceHelperCapabilityExchanger interface {
	Exchange(context.Context, string, domain.WorkspaceHelperCapability) (string, domain.WorkspaceHelperCapability, error)
}

type workspacePrepareOpener interface {
	Open(context.Context, string, string, string) (service.WorkspacePreparePayload, error)
}

type workspacePublisher interface {
	Publish(context.Context, string, string, string, io.Reader) (domain.WorkspaceRevision, error)
}

type workspaceCacheHelper interface {
	Restore(context.Context, string, string, string, string, string) (service.WorkspaceHelperCachePayload, bool, error)
	ClaimPublish(context.Context, string, string, string, string, string) (service.WorkspaceHelperCachePublishClaim, error)
	Save(context.Context, string, string, string, string, string, io.Reader, domain.WorkspaceRevisionPublication) error
	SaveClaimed(context.Context, string, string, string, string, string, string, io.Reader, domain.WorkspaceRevisionPublication) error
	ReleasePublishClaim(context.Context, string, string, string, string, string, string) error
}

type workspaceArtifactHelper interface {
	Plan(context.Context, string, string, string, bool) (service.WorkspaceHelperArtifactPlan, error)
	Upload(context.Context, string, string, string, string, string, bool, io.Reader) error
}

type WorkspaceHelperHandler struct {
	capabilities           workspaceHelperCapabilityExchanger
	prepare                workspacePrepareOpener
	publish                workspacePublisher
	cache                  workspaceCacheHelper
	artifacts              workspaceArtifactHelper
	cacheMaxUploadBytes    int64
	artifactMaxUploadBytes int64
}

func (h *WorkspaceHelperHandler) SetArtifactService(artifacts workspaceArtifactHelper) {
	if h != nil {
		h.artifacts = artifacts
	}
}

func NewWorkspaceHelperHandler(capabilities workspaceHelperCapabilityExchanger) *WorkspaceHelperHandler {
	return &WorkspaceHelperHandler{capabilities: capabilities}
}

func (h *WorkspaceHelperHandler) SetPrepareService(prepare workspacePrepareOpener) {
	if h != nil {
		h.prepare = prepare
	}
}

func (h *WorkspaceHelperHandler) SetPublishService(publish workspacePublisher) {
	if h != nil {
		h.publish = publish
	}
}

func (h *WorkspaceHelperHandler) SetCacheService(cache workspaceCacheHelper) {
	if h != nil {
		h.cache = cache
	}
}

func (h *WorkspaceHelperHandler) SetCacheMaxUploadBytes(maxBytes int64) {
	if h != nil {
		h.cacheMaxUploadBytes = maxBytes
	}
}

func (h *WorkspaceHelperHandler) SetArtifactMaxUploadBytes(maxBytes int64) {
	if h != nil {
		h.artifactMaxUploadBytes = maxBytes
	}
}

func (h *WorkspaceHelperHandler) PrepareCapabilityAuthorizer() service.WorkspacePrepareCapabilityAuthorizer {
	if h == nil {
		return nil
	}
	authorizer, _ := h.capabilities.(service.WorkspacePrepareCapabilityAuthorizer)
	return authorizer
}

func (h *WorkspaceHelperHandler) ExchangeCapability(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.capabilities == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "workspace helper exchange is not configured")
		return
	}
	projectedToken, ok := bearerToken(r)
	if !ok || projectedToken == "" {
		writeErrorJSON(w, http.StatusUnauthorized, "unauthorized", "workload identity is required")
		return
	}
	var request api.WorkspaceHelperCapabilityExchangeRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}
	capability := domain.WorkspaceHelperCapability{ExecutionJobID: strings.TrimSpace(request.ExecutionJobID), PodUID: strings.TrimSpace(request.PodUID), Role: domain.WorkspaceHelperRole(strings.TrimSpace(request.Role))}
	token, issued, err := h.capabilities.Exchange(r.Context(), projectedToken, capability)
	if err != nil {
		if writeLeaseTransition(w, err) {
			return
		}
		if errors.Is(err, service.ErrWorkspaceHelperUnauthorized) || errors.Is(err, service.ErrWorkspaceHelperCapabilityMalformed) {
			log.Printf("WARN workspace helper capability denied execution_job_id=%s pod_uid=%s role=%s", capability.ExecutionJobID, capability.PodUID, capability.Role)
			writeErrorJSON(w, http.StatusUnauthorized, "unauthorized", "workspace helper authorization failed")
			return
		}
		log.Printf("ERROR workspace helper capability exchange failed execution_job_id=%s pod_uid=%s role=%s err=%v", capability.ExecutionJobID, capability.PodUID, capability.Role, err)
		writeErrorJSON(w, http.StatusInternalServerError, "internal_error", "internal server error")
		return
	}
	log.Printf("INFO workspace helper capability issued execution_job_id=%s pod_uid=%s role=%s", issued.ExecutionJobID, issued.PodUID, issued.Role)
	writeDataJSON(w, http.StatusCreated, api.WorkspaceHelperCapabilityExchangeResponse{Capability: token, ExpiresAt: issued.ExpiresAt.UTC().Format(time.RFC3339)})
}

func (h *WorkspaceHelperHandler) PrepareWorkspace(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.prepare == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "workspace prepare is not configured")
		return
	}
	capability, ok := bearerToken(r)
	if !ok || capability == "" {
		writeErrorJSON(w, http.StatusUnauthorized, "unauthorized", "workspace helper capability is required")
		return
	}
	var request api.WorkspaceHelperPrepareRequest
	if decodeErr := json.NewDecoder(r.Body).Decode(&request); decodeErr != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}
	prepared, openErr := h.prepare.Open(r.Context(), capability, strings.TrimSpace(request.ExecutionJobID), strings.TrimSpace(request.PodUID))
	if openErr != nil {
		if writeLeaseTransition(w, openErr) {
			return
		}
		if errors.Is(openErr, service.ErrWorkspaceHelperUnauthorized) {
			writeErrorJSON(w, http.StatusUnauthorized, "unauthorized", "workspace helper authorization failed")
			return
		}
		log.Printf("ERROR workspace prepare failed execution_job_id=%s pod_uid=%s err=%v", strings.TrimSpace(request.ExecutionJobID), strings.TrimSpace(request.PodUID), openErr)
		writeErrorJSON(w, http.StatusInternalServerError, "internal_error", "workspace prepare failed")
		return
	}
	if prepared.Archive == nil || prepared.Publication.Validate() != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "internal_error", "workspace prepare failed")
		return
	}
	defer func() { _ = prepared.Archive.Close() }()
	temporary, createErr := os.CreateTemp("", "coyote-workspace-prepare-*")
	if createErr != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "internal_error", "workspace prepare failed")
		return
	}
	temporaryPath := temporary.Name()
	defer func() { _ = os.Remove(temporaryPath) }()
	size, copyErr := io.Copy(temporary, prepared.Archive)
	if closeErr := temporary.Close(); copyErr != nil || closeErr != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "internal_error", "workspace prepare failed")
		return
	}
	if prepared.Publication.SizeBytes == nil || size != *prepared.Publication.SizeBytes {
		writeErrorJSON(w, http.StatusInternalServerError, "internal_error", "workspace prepare failed")
		return
	}
	payload, openErr := os.Open(temporaryPath)
	if openErr != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "internal_error", "workspace prepare failed")
		return
	}
	defer func() { _ = payload.Close() }()
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Digest", prepared.Publication.ContentDigest)
	w.Header().Set("Content-Length", fmt.Sprintf("%d", *prepared.Publication.SizeBytes))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, payload)
}

func (h *WorkspaceHelperHandler) PublishWorkspace(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.publish == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "workspace publish is not configured")
		return
	}
	capability, ok := bearerToken(r)
	if !ok || capability == "" {
		writeErrorJSON(w, http.StatusUnauthorized, "unauthorized", "workspace helper capability is required")
		return
	}
	executionJobID := strings.TrimSpace(r.Header.Get("Coyote-Execution-Job-ID"))
	podUID := strings.TrimSpace(r.Header.Get("Coyote-Pod-UID"))
	published, publishErr := h.publish.Publish(r.Context(), capability, executionJobID, podUID, r.Body)
	if publishErr != nil {
		if writeLeaseTransition(w, publishErr) {
			return
		}
		if errors.Is(publishErr, service.ErrWorkspaceHelperUnauthorized) || errors.Is(publishErr, repository.ErrWorkspaceRevisionStaleClaim) {
			if errors.Is(publishErr, repository.ErrWorkspaceRevisionStaleClaim) {
				log.Printf("WARN workspace publish rejected for stale claim execution_job_id=%s pod_uid=%s", executionJobID, podUID)
			}
			writeErrorJSON(w, http.StatusUnauthorized, "unauthorized", "workspace helper authorization failed")
			return
		}
		if errors.Is(publishErr, service.ErrWorkspacePublishInvalidArchive) {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_archive", "workspace archive is invalid")
			return
		}
		if errors.Is(publishErr, service.ErrWorkspacePublishArchiveTooLarge) {
			writeErrorJSON(w, http.StatusRequestEntityTooLarge, "archive_too_large", "workspace archive exceeds the configured size limit")
			return
		}
		if errors.Is(publishErr, repository.ErrWorkspaceRevisionConflict) || errors.Is(publishErr, workspace.ErrWorkspaceRevisionConflict) {
			writeErrorJSON(w, http.StatusConflict, "conflict", "workspace publication conflicts with an existing revision")
			return
		}
		log.Printf("ERROR workspace publish failed execution_job_id=%s pod_uid=%s err=%v", executionJobID, podUID, publishErr)
		writeErrorJSON(w, http.StatusInternalServerError, "internal_error", "workspace publication failed")
		return
	}
	if published.ContentDigest == nil || published.SizeBytes == nil {
		writeErrorJSON(w, http.StatusInternalServerError, "internal_error", "workspace publication failed")
		return
	}
	writeDataJSON(w, http.StatusOK, api.WorkspaceHelperPublishResponse{RevisionID: published.ID, ContentDigest: *published.ContentDigest, SizeBytes: *published.SizeBytes})
}

func (h *WorkspaceHelperHandler) RestoreCache(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.cache == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "workspace cache is not configured")
		return
	}
	capability, ok := bearerToken(r)
	if !ok || capability == "" {
		writeErrorJSON(w, http.StatusUnauthorized, "unauthorized", "workspace helper capability is required")
		return
	}
	var request api.WorkspaceHelperCacheRequest
	if decodeErr := json.NewDecoder(r.Body).Decode(&request); decodeErr != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}
	payload, found, restoreErr := h.cache.Restore(r.Context(), capability, strings.TrimSpace(request.ExecutionJobID), strings.TrimSpace(request.PodUID), strings.TrimSpace(request.Preset), strings.TrimSpace(request.CacheKey))
	if restoreErr != nil {
		handleWorkspaceCacheError(w, restoreErr)
		return
	}
	if !found {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	defer func() { _ = payload.Archive.Close() }()
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Digest", payload.Publication.ContentDigest)
	w.Header().Set("Content-Length", fmt.Sprintf("%d", *payload.Publication.SizeBytes))
	w.WriteHeader(http.StatusOK)
	transferStarted := time.Now()
	bytesWritten, copyErr := io.Copy(w, payload.Archive)
	outcome := "hit"
	if copyErr != nil {
		outcome = "delivery_error"
	}
	log.Printf("INFO cache_transfer operation=restore_delivery outcome=%s preset=%s cache_key=%s compressed_bytes=%d helper_response_stream_ms=%d error=%v", outcome, payload.Preset, payload.CacheKey, bytesWritten, time.Since(transferStarted).Milliseconds(), copyErr)
}

func (h *WorkspaceHelperHandler) ClaimCachePublish(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.cache == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "workspace cache is not configured")
		return
	}
	capability, ok := bearerToken(r)
	if !ok || capability == "" {
		writeErrorJSON(w, http.StatusUnauthorized, "unauthorized", "workspace helper capability is required")
		return
	}
	var request api.WorkspaceHelperCacheRequest
	if decodeErr := json.NewDecoder(r.Body).Decode(&request); decodeErr != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}
	claim, claimErr := h.cache.ClaimPublish(r.Context(), capability, strings.TrimSpace(request.ExecutionJobID), strings.TrimSpace(request.PodUID), strings.TrimSpace(request.Preset), strings.TrimSpace(request.CacheKey))
	if claimErr != nil {
		handleWorkspaceCacheError(w, claimErr)
		return
	}
	outcome := "not_acquired"
	if claim.Acquired {
		outcome = "acquired"
	}
	writeDataJSON(w, http.StatusOK, api.WorkspaceHelperCachePublishClaimResponse{Outcome: outcome, ClaimToken: claim.ClaimToken})
}

func (h *WorkspaceHelperHandler) ReleaseCachePublishClaim(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.cache == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "workspace cache is not configured")
		return
	}
	capability, ok := bearerToken(r)
	if !ok || capability == "" {
		writeErrorJSON(w, http.StatusUnauthorized, "unauthorized", "workspace helper capability is required")
		return
	}
	var request api.WorkspaceHelperCacheRequest
	if decodeErr := json.NewDecoder(r.Body).Decode(&request); decodeErr != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}
	releaseErr := h.cache.ReleasePublishClaim(r.Context(), capability, strings.TrimSpace(request.ExecutionJobID), strings.TrimSpace(request.PodUID), strings.TrimSpace(request.Preset), strings.TrimSpace(request.CacheKey), strings.TrimSpace(request.ClaimToken))
	if releaseErr != nil {
		handleWorkspaceCacheError(w, releaseErr)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *WorkspaceHelperHandler) SaveCache(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.cache == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "workspace cache is not configured")
		return
	}
	capability, ok := bearerToken(r)
	if !ok || capability == "" {
		writeErrorJSON(w, http.StatusUnauthorized, "unauthorized", "workspace helper capability is required")
		return
	}
	if h.cacheMaxUploadBytes > 0 && r.ContentLength > h.cacheMaxUploadBytes {
		writeErrorJSON(w, http.StatusRequestEntityTooLarge, "archive_too_large", "cache archive exceeds the configured size limit")
		return
	}
	body := r.Body
	var limitedBody *uploadLimitReader
	if h.cacheMaxUploadBytes > 0 {
		limitedBody = &uploadLimitReader{ReadCloser: http.MaxBytesReader(w, r.Body, h.cacheMaxUploadBytes)}
		body = limitedBody
	}
	size := r.ContentLength
	publication := domain.WorkspaceRevisionPublication{StorageKey: "cache/transport.tar.gz", ContentDigest: strings.TrimSpace(r.Header.Get("Content-Digest")), StorageProvider: domain.StorageProviderFilesystem, SizeBytes: &size}
	executionJobID := strings.TrimSpace(r.Header.Get("Coyote-Execution-Job-ID"))
	podUID := strings.TrimSpace(r.Header.Get("Coyote-Pod-UID"))
	preset := strings.TrimSpace(r.Header.Get("Coyote-Cache-Preset"))
	cacheKey := strings.TrimSpace(r.Header.Get("Coyote-Cache-Key"))
	claimToken := strings.TrimSpace(r.Header.Get("Coyote-Cache-Claim-Token"))
	var saveErr error
	if claimToken == "" {
		saveErr = h.cache.Save(r.Context(), capability, executionJobID, podUID, preset, cacheKey, body, publication)
	} else {
		saveErr = h.cache.SaveClaimed(r.Context(), capability, executionJobID, podUID, preset, cacheKey, claimToken, body, publication)
	}
	if saveErr != nil {
		if limitedBody != nil && limitedBody.exceeded {
			writeErrorJSON(w, http.StatusRequestEntityTooLarge, "archive_too_large", "cache archive exceeds the configured size limit")
			return
		}
		logWorkspaceCacheArchiveRejection(saveErr, executionJobID, preset, cacheKey)
		handleWorkspaceCacheError(w, saveErr)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func logWorkspaceCacheArchiveRejection(err error, executionJobID string, preset string, cacheKey string) {
	var entryLimitErr *workspace.WorkspaceRevisionEntryLimitError
	if errors.As(err, &entryLimitErr) {
		log.Printf("WARN workspace cache archive rejected: execution_job_id=%q preset=%q cache_key=%q reason=entry_limit_exceeded observed_entries=%d configured_max_entries=%d", executionJobID, preset, cacheKey, entryLimitErr.ObservedEntries, entryLimitErr.MaxEntries)
		return
	}
	var sizeLimitErr *workspace.WorkspaceRevisionSizeLimitError
	if errors.As(err, &sizeLimitErr) {
		log.Printf("WARN workspace cache archive rejected: execution_job_id=%q preset=%q cache_key=%q reason=expanded_size_limit_exceeded observed_bytes=%d configured_max_bytes=%d", executionJobID, preset, cacheKey, sizeLimitErr.ObservedBytes, sizeLimitErr.MaxBytes)
		return
	}
	if errors.Is(err, service.ErrWorkspaceHelperCacheInvalidInput) {
		log.Printf("WARN workspace cache archive rejected: execution_job_id=%q preset=%q cache_key=%q reason=malformed_or_unsafe_archive error=%v", executionJobID, preset, cacheKey, err)
	}
}

func (h *WorkspaceHelperHandler) PlanArtifacts(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.artifacts == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "artifact collection is not configured")
		return
	}
	capability, ok := bearerToken(r)
	if !ok || capability == "" {
		writeErrorJSON(w, http.StatusUnauthorized, "unauthorized", "workspace helper capability is required")
		return
	}
	var request struct {
		ExecutionJobID string `json:"execution_job_id"`
		PodUID         string `json:"pod_uid"`
		BuildSucceeded bool   `json:"build_succeeded"`
	}
	if decodeErr := json.NewDecoder(r.Body).Decode(&request); decodeErr != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}
	plan, planErr := h.artifacts.Plan(r.Context(), capability, strings.TrimSpace(request.ExecutionJobID), strings.TrimSpace(request.PodUID), request.BuildSucceeded)
	if planErr != nil {
		handleWorkspaceArtifactError(w, planErr)
		return
	}
	writeDataJSON(w, http.StatusOK, plan)
}

func (h *WorkspaceHelperHandler) UploadArtifact(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.artifacts == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "artifact collection is not configured")
		return
	}
	capability, ok := bearerToken(r)
	if !ok || capability == "" {
		writeErrorJSON(w, http.StatusUnauthorized, "unauthorized", "workspace helper capability is required")
		return
	}
	if h.artifactMaxUploadBytes > 0 && r.ContentLength > h.artifactMaxUploadBytes {
		writeErrorJSON(w, http.StatusRequestEntityTooLarge, "artifact_too_large", "artifact upload exceeds the configured size limit")
		return
	}
	body := r.Body
	var limitedBody *uploadLimitReader
	if h.artifactMaxUploadBytes > 0 {
		limitedBody = &uploadLimitReader{ReadCloser: http.MaxBytesReader(w, r.Body, h.artifactMaxUploadBytes)}
		body = limitedBody
	}
	buildSucceeded := strings.EqualFold(strings.TrimSpace(r.Header.Get("Coyote-Build-Succeeded")), "true")
	uploadErr := h.artifacts.Upload(r.Context(), capability, strings.TrimSpace(r.Header.Get("Coyote-Execution-Job-ID")), strings.TrimSpace(r.Header.Get("Coyote-Pod-UID")), strings.TrimSpace(r.Header.Get("Coyote-Step-ID")), strings.TrimSpace(r.Header.Get("Coyote-Artifact-Path")), buildSucceeded, body)
	if uploadErr != nil {
		if limitedBody != nil && limitedBody.exceeded {
			writeErrorJSON(w, http.StatusRequestEntityTooLarge, "artifact_too_large", "artifact upload exceeds the configured size limit")
			return
		}
		handleWorkspaceArtifactError(w, uploadErr)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func handleWorkspaceArtifactError(w http.ResponseWriter, err error) {
	if writeLeaseTransition(w, err) {
		return
	}
	if errors.Is(err, service.ErrWorkspaceHelperUnauthorized) {
		writeErrorJSON(w, http.StatusUnauthorized, "unauthorized", "workspace helper authorization failed")
		return
	}
	if errors.Is(err, service.ErrWorkspaceHelperArtifactInvalidInput) {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_request", "invalid artifact request")
		return
	}
	log.Printf("ERROR workspace artifact operation failed: %v", err)
	writeErrorJSON(w, http.StatusInternalServerError, "internal_error", "workspace artifact operation failed")
}

type uploadLimitReader struct {
	io.ReadCloser
	exceeded bool
}

func (r *uploadLimitReader) Read(buffer []byte) (int, error) {
	read, err := r.ReadCloser.Read(buffer)
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		r.exceeded = true
	}
	return read, err
}

func handleWorkspaceCacheError(w http.ResponseWriter, err error) {
	if writeLeaseTransition(w, err) {
		return
	}
	if errors.Is(err, service.ErrWorkspaceHelperUnauthorized) {
		writeErrorJSON(w, http.StatusUnauthorized, "unauthorized", "workspace helper authorization failed")
		return
	}
	if errors.Is(err, service.ErrWorkspaceHelperCacheInvalidInput) {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_request", "invalid cache request")
		return
	}
	if errors.Is(err, service.ErrWorkspaceHelperCachePublishClaimInvalid) {
		writeErrorJSON(w, http.StatusConflict, "invalid_publish_claim", "cache publish claim is invalid or expired")
		return
	}
	log.Printf("ERROR workspace cache operation failed: %v", err)
	writeErrorJSON(w, http.StatusInternalServerError, "internal_error", "workspace cache operation failed")
}

func writeLeaseTransition(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, repository.ErrWorkloadLeaseTransition) {
		return false
	}
	writeErrorJSON(w, http.StatusTooEarly, "execution_claim_transition", "execution ownership changed; exchange a fresh helper capability")
	return true
}

func bearerToken(r *http.Request) (string, bool) {
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", false
	}
	return parts[1], true
}
