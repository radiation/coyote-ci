package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/radiation/coyote-ci/backend/internal/domain"
	workspacepkg "github.com/radiation/coyote-ci/backend/internal/workspace"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestEnsureCacheMountPathsCreatesAllPresetPaths(t *testing.T) {
	root := t.TempDir()
	if err := ensureCacheMountPaths(root, "go", "."); err != nil {
		t.Fatalf("ensure cache mount paths: %v", err)
	}
	for _, path := range []string{"paths/000", "paths/001"} {
		info, err := os.Stat(filepath.Join(root, path))
		if err != nil || !info.IsDir() {
			t.Fatalf("cache path %s: info=%v err=%v", path, info, err)
		}
	}
}

func TestEnsureCacheMountPathsRejectsUnsupportedPreset(t *testing.T) {
	if err := ensureCacheMountPaths(t.TempDir(), "unknown", "."); err == nil {
		t.Fatal("expected unsupported cache preset error")
	}
}

func TestRetryCacheOperationSuppressesRetryDeadlineButNotSetupErrors(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 0)
	defer cancel()
	if err := retryCacheOperation(ctx, "restore", func(context.Context) error { return errLeaseTransition }); err != nil {
		t.Fatalf("optional cache failure after retry deadline: %v", err)
	}
	setupErr := errors.New("invalid cache configuration")
	if err := retryCacheOperation(t.Context(), "restore", func(context.Context) error { return setupErr }); !errors.Is(err, setupErr) {
		t.Fatalf("setup error = %v, want %v", err, setupErr)
	}
}

func TestRunCacheSaveAfterBuildTreatsObservationFailuresAsSideEffects(t *testing.T) {
	t.Setenv(workspaceHelperPodName, "pod")
	t.Setenv(workspaceHelperNamespace, "ci")
	t.Setenv(workspaceHelperPodUID, "pod-uid")
	originalClient := newWorkspacePublishPodClient
	t.Cleanup(func() { newWorkspacePublishPodClient = originalClient })
	newWorkspacePublishPodClient = func() (workspacePublishPodClient, error) {
		return nil, errors.New("Kubernetes API unavailable")
	}
	if err := runCacheSaveAfterBuild(context.Background()); err != nil {
		t.Fatalf("cache save observation error must be non-fatal: %v", err)
	}
}

func TestRunCacheSaveAfterBuildTreatsMissingPodIdentityAsSideEffect(t *testing.T) {
	t.Setenv(workspaceHelperPodName, "")
	t.Setenv(workspaceHelperNamespace, "")
	t.Setenv(workspaceHelperPodUID, "")
	if err := runCacheSaveAfterBuild(context.Background()); err != nil {
		t.Fatalf("missing cache save identity must be non-fatal: %v", err)
	}
}

func TestRunCacheSaveAfterBuildSavesAfterSuccessfulBuild(t *testing.T) {
	exchanges, claims, uploads := 0, 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/internal/workspace-helper/capabilities":
			exchanges++
			_, _ = w.Write([]byte(`{"data":{"capability":"save-capability"}}`))
		case "/api/internal/workspace-helper/cache/publish-claim":
			claims++
			if claims == 1 {
				w.WriteHeader(http.StatusTooEarly)
				return
			}
			writeAcquiredCacheClaim(w)
		case "/api/internal/workspace-helper/cache/save":
			uploads++
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
	}))
	defer server.Close()
	root := configureCacheHelperForTest(t, server.URL, domain.CachePolicyPush)
	if mkdirErr := os.MkdirAll(filepath.Join(root, "paths", "000"), 0o755); mkdirErr != nil {
		t.Fatalf("create cache path: %v", mkdirErr)
	}
	if preparedErr := savePreparedCacheKey(os.Getenv(cacheHelperStateRoot), "go:prepared"); preparedErr != nil {
		t.Fatalf("prepare cache key: %v", preparedErr)
	}
	t.Setenv(workspaceHelperPodName, "pod")
	t.Setenv(workspaceHelperNamespace, "ci")
	originalClient := newWorkspacePublishPodClient
	t.Cleanup(func() { newWorkspacePublishPodClient = originalClient })
	newWorkspacePublishPodClient = func() (workspacePublishPodClient, error) {
		return fakeWorkspacePublishPodClient{pod: workspacePublishTestPod(0)}, nil
	}
	if handled, saveErr := runWorkspaceHelperCommand(t.Context(), []string{"cache", "save-after-build"}); !handled || saveErr != nil {
		t.Fatalf("save after successful build: handled=%t err=%v", handled, saveErr)
	}
	if exchanges != 2 || claims != 2 || uploads != 1 {
		t.Fatalf("exchanges=%d claims=%d uploads=%d, want 2, 2, 1", exchanges, claims, uploads)
	}
}

func TestRunCacheSaveAfterBuildWaitsForBuildTermination(t *testing.T) {
	var saveRequests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/internal/workspace-helper/capabilities":
			_, _ = w.Write([]byte(`{"data":{"capability":"save-capability"}}`))
		case "/api/internal/workspace-helper/cache/publish-claim":
			writeAcquiredCacheClaim(w)
		case "/api/internal/workspace-helper/cache/save":
			saveRequests++
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
	}))
	defer server.Close()
	root := configureCacheHelperForTest(t, server.URL, domain.CachePolicyPush)
	if mkdirErr := os.MkdirAll(filepath.Join(root, "paths", "000"), 0o755); mkdirErr != nil {
		t.Fatalf("create cache path: %v", mkdirErr)
	}
	if preparedErr := savePreparedCacheKey(os.Getenv(cacheHelperStateRoot), "go:prepared"); preparedErr != nil {
		t.Fatalf("prepare cache key: %v", preparedErr)
	}
	t.Setenv(workspaceHelperPodName, "pod")
	t.Setenv(workspaceHelperNamespace, "ci")
	originalClient := newWorkspacePublishPodClient
	t.Cleanup(func() { newWorkspacePublishPodClient = originalClient })
	client := &sequencedWorkspacePublishPodClient{pods: []*corev1.Pod{pendingWorkspacePublishTestPod(), workspacePublishTestPod(0)}}
	newWorkspacePublishPodClient = func() (workspacePublishPodClient, error) { return client, nil }

	if saveErr := runCacheSaveAfterBuild(context.Background()); saveErr != nil {
		t.Fatalf("save after build termination: %v", saveErr)
	}
	if client.calls != 2 || saveRequests != 1 {
		t.Fatalf("pod checks=%d save requests=%d, want 2 and 1", client.calls, saveRequests)
	}
}

func TestRunCacheSaveAfterBuildSkipsFailedBuild(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("cache save request after failed build: %s", r.URL.Path)
	}))
	defer server.Close()
	configureCacheHelperForTest(t, server.URL, domain.CachePolicyPush)
	t.Setenv(workspaceHelperPodName, "pod")
	t.Setenv(workspaceHelperNamespace, "ci")
	originalClient := newWorkspacePublishPodClient
	t.Cleanup(func() { newWorkspacePublishPodClient = originalClient })
	newWorkspacePublishPodClient = func() (workspacePublishPodClient, error) {
		return fakeWorkspacePublishPodClient{pod: workspacePublishTestPod(1)}, nil
	}

	if saveErr := runCacheSaveAfterBuild(context.Background()); saveErr != nil {
		t.Fatalf("failed build must skip cache save: %v", saveErr)
	}
}

type sequencedWorkspacePublishPodClient struct {
	pods  []*corev1.Pod
	calls int
}

func (c *sequencedWorkspacePublishPodClient) Get(context.Context, string, metav1.GetOptions) (*corev1.Pod, error) {
	index := c.calls
	c.calls++
	if index >= len(c.pods) {
		index = len(c.pods) - 1
	}
	return c.pods[index], nil
}

func pendingWorkspacePublishTestPod() *corev1.Pod {
	pod := workspacePublishTestPod(0)
	pod.Status.ContainerStatuses = nil
	return pod
}

func TestRunCacheRestoreExchangesCapabilityAndRestoresCache(t *testing.T) {
	source := t.TempDir()
	if mkdirErr := os.MkdirAll(filepath.Join(source, "paths", "000"), 0o755); mkdirErr != nil {
		t.Fatalf("create source cache path: %v", mkdirErr)
	}
	if writeErr := os.WriteFile(filepath.Join(source, "paths", "000", "module"), []byte("cached"), 0o644); writeErr != nil {
		t.Fatalf("write source: %v", writeErr)
	}
	archive, publication, archiveErr := workspacepkg.ArchiveDirectory(context.Background(), source)
	if archiveErr != nil {
		t.Fatalf("archive source: %v", archiveErr)
	}
	defer func() { _ = archive.Close() }()
	payload, readErr := io.ReadAll(archive)
	if readErr != nil {
		t.Fatalf("read archive: %v", readErr)
	}
	exchanges := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/internal/workspace-helper/capabilities":
			exchanges++
			if exchanges == 1 {
				w.WriteHeader(http.StatusTooEarly)
				return
			}
			_, _ = w.Write([]byte(`{"data":{"capability":"restore-capability"}}`))
		case "/api/internal/workspace-helper/cache/restore":
			if r.Header.Get("Authorization") != "Bearer restore-capability" {
				t.Fatalf("restore authorization=%q", r.Header.Get("Authorization"))
			}
			w.Header().Set("Content-Digest", publication.ContentDigest)
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			_, _ = w.Write(payload)
		default:
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
	}))
	defer server.Close()
	root := configureCacheHelperForTest(t, server.URL, domain.CachePolicyPullPush)
	if handled, restoreErr := runWorkspaceHelperCommand(t.Context(), []string{"cache", "restore"}); !handled || restoreErr != nil || exchanges != 2 {
		t.Fatalf("restore cache: handled=%t exchanges=%d err=%v", handled, exchanges, restoreErr)
	}
	contents, readErr := os.ReadFile(filepath.Join(root, "paths", "000", "module"))
	if readErr != nil || string(contents) != "cached" {
		t.Fatalf("restored content=%q err=%v", contents, readErr)
	}
	if preparedKey, keyErr := loadPreparedCacheKey(os.Getenv(cacheHelperStateRoot)); keyErr != nil || !strings.HasPrefix(preparedKey, "go:") {
		t.Fatalf("prepared cache key=%q err=%v", preparedKey, keyErr)
	}
}

func TestRestoreCacheArchivePreservesExistingCacheRootAndClearsContents(t *testing.T) {
	source := t.TempDir()
	if mkdirErr := os.MkdirAll(filepath.Join(source, "paths", "000"), 0o755); mkdirErr != nil {
		t.Fatalf("create source cache path: %v", mkdirErr)
	}
	if writeErr := os.WriteFile(filepath.Join(source, "paths", "000", "module"), []byte("restored"), 0o644); writeErr != nil {
		t.Fatalf("write source cache: %v", writeErr)
	}
	archive, publication, archiveErr := workspacepkg.ArchiveDirectory(context.Background(), source)
	if archiveErr != nil {
		t.Fatalf("archive source: %v", archiveErr)
	}
	defer func() { _ = archive.Close() }()

	root := t.TempDir()
	if writeErr := os.WriteFile(filepath.Join(root, "stale-file"), []byte("stale"), 0o644); writeErr != nil {
		t.Fatalf("write stale file: %v", writeErr)
	}
	if mkdirErr := os.MkdirAll(filepath.Join(root, "stale-directory"), 0o755); mkdirErr != nil {
		t.Fatalf("create stale directory: %v", mkdirErr)
	}
	if restoreErr := restoreCacheArchive(context.Background(), archive, publication, root, "go", "."); restoreErr != nil {
		t.Fatalf("restore cache into existing root: %v", restoreErr)
	}
	if rootInfo, statErr := os.Stat(root); statErr != nil || !rootInfo.IsDir() {
		t.Fatalf("cache root info=%v err=%v", rootInfo, statErr)
	}
	if _, statErr := os.Stat(filepath.Join(root, "stale-file")); !os.IsNotExist(statErr) {
		t.Fatalf("stale file error=%v, want not exist", statErr)
	}
	contents, readErr := os.ReadFile(filepath.Join(root, "paths", "000", "module"))
	if readErr != nil || string(contents) != "restored" {
		t.Fatalf("restored content=%q err=%v", contents, readErr)
	}
}

func TestCacheKeyForHelperUsesBackendGoSum(t *testing.T) {
	workspaceRoot := t.TempDir()
	if mkdirErr := os.MkdirAll(filepath.Join(workspaceRoot, "backend"), 0o755); mkdirErr != nil {
		t.Fatalf("create backend workspace: %v", mkdirErr)
	}
	if writeErr := os.WriteFile(filepath.Join(workspaceRoot, "backend", "go.sum"), []byte("example.test/dependency v1.0.0 h1:checksum\n"), 0o644); writeErr != nil {
		t.Fatalf("write backend go.sum: %v", writeErr)
	}
	t.Setenv(workspaceHelperWorkspacePath, workspaceRoot)
	t.Setenv(cacheHelperWorkingDir, "backend")

	key, keyErr := cacheKeyForHelper(t.TempDir(), "go")
	if keyErr != nil || !strings.HasPrefix(key, "go:") {
		t.Fatalf("cache key=%q err=%v", key, keyErr)
	}
}

func TestCacheKeysForHelperGoBuildUsesBuildImageIdentity(t *testing.T) {
	configureCacheHelperForTest(t, "http://127.0.0.1:1", domain.CachePolicyPullPush)
	t.Setenv(cacheHelperComponents, "split")
	components, componentErr := cacheComponentsForHelper("go", ".")
	if componentErr != nil {
		t.Fatalf("resolve components: %v", componentErr)
	}
	t.Setenv(cacheHelperBuildImage, "golang:1.27.1@sha256:first")
	first, firstErr := cacheKeysForHelper(components)
	if firstErr != nil {
		t.Fatalf("first keys: %v", firstErr)
	}
	t.Setenv(cacheHelperBuildImage, "golang:1.28.0@sha256:second")
	second, secondErr := cacheKeysForHelper(components)
	if secondErr != nil {
		t.Fatalf("second keys: %v", secondErr)
	}
	if first["go-module"] != second["go-module"] {
		t.Fatalf("module key changed with build image: %q != %q", first["go-module"], second["go-module"])
	}
	if first["go-build"] == second["go-build"] {
		t.Fatal("build key did not change with build image identity")
	}
}

func TestCacheHelperRoundTripRestoresSavedCache(t *testing.T) {
	var savedArchive []byte
	var savedDigest string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/internal/workspace-helper/capabilities":
			_, _ = w.Write([]byte(`{"data":{"capability":"cache-capability"}}`))
		case "/api/internal/workspace-helper/cache/restore":
			if len(savedArchive) == 0 {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			w.Header().Set("Content-Digest", savedDigest)
			w.Header().Set("Content-Length", strconv.Itoa(len(savedArchive)))
			_, _ = w.Write(savedArchive)
		case "/api/internal/workspace-helper/cache/publish-claim":
			writeAcquiredCacheClaim(w)
		case "/api/internal/workspace-helper/cache/save":
			archive, readErr := io.ReadAll(r.Body)
			if readErr != nil {
				t.Fatalf("read saved archive: %v", readErr)
			}
			savedArchive = archive
			savedDigest = r.Header.Get("Content-Digest")
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
	}))
	defer server.Close()

	firstRoot := configureCacheHelperForTest(t, server.URL, domain.CachePolicyPullPush)
	if restoreErr := runCacheRestore(context.Background()); restoreErr != nil {
		t.Fatalf("first restore miss: %v", restoreErr)
	}
	if mkdirErr := os.MkdirAll(filepath.Join(firstRoot, "paths", "000"), 0o755); mkdirErr != nil {
		t.Fatalf("create first cache path: %v", mkdirErr)
	}
	if writeErr := os.WriteFile(filepath.Join(firstRoot, "paths", "000", "module"), []byte("cached"), 0o644); writeErr != nil {
		t.Fatalf("write first cache: %v", writeErr)
	}
	if saveErr := runCacheSave(context.Background()); saveErr != nil {
		t.Fatalf("save first cache: %v", saveErr)
	}
	if len(savedArchive) == 0 || savedDigest == "" {
		t.Fatal("expected cache archive from first execution")
	}

	secondRoot := configureCacheHelperForTest(t, server.URL, domain.CachePolicyPullPush)
	if restoreErr := runCacheRestore(context.Background()); restoreErr != nil {
		t.Fatalf("restore second cache: %v", restoreErr)
	}
	contents, readErr := os.ReadFile(filepath.Join(secondRoot, "paths", "000", "module"))
	if readErr != nil || string(contents) != "cached" {
		t.Fatalf("restored second cache=%q err=%v", contents, readErr)
	}
}

func TestRunCacheSaveExchangesCapabilityAndUploadsArchive(t *testing.T) {
	originalArchive := archiveCacheDirectory
	t.Cleanup(func() { archiveCacheDirectory = originalArchive })
	archiveCalls := 0
	archiveCacheDirectory = func(ctx context.Context, source string) (io.ReadCloser, domain.WorkspaceRevisionPublication, error) {
		archiveCalls++
		return workspacepkg.ArchiveDirectory(ctx, source)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/internal/workspace-helper/capabilities":
			_, _ = w.Write([]byte(`{"data":{"capability":"save-capability"}}`))
		case "/api/internal/workspace-helper/cache/publish-claim":
			writeAcquiredCacheClaim(w)
		case "/api/internal/workspace-helper/cache/save":
			if r.Header.Get("Coyote-Cache-Claim-Token") != "claim-token" {
				t.Fatalf("save claim token=%q", r.Header.Get("Coyote-Cache-Claim-Token"))
			}
			if r.Header.Get("Authorization") != "Bearer save-capability" || r.Header.Get("Coyote-Cache-Preset") != "go" {
				t.Fatalf("save headers=%v", r.Header)
			}
			payload, readErr := io.ReadAll(r.Body)
			if readErr != nil || len(payload) == 0 || r.ContentLength != int64(len(payload)) || !strings.HasPrefix(r.Header.Get("Content-Digest"), "sha256:") {
				t.Fatalf("save content length=%d payload=%d err=%v headers=%v", r.ContentLength, len(payload), readErr, r.Header)
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
	}))
	defer server.Close()
	root := configureCacheHelperForTest(t, server.URL, domain.CachePolicyPullPush)
	if mkdirErr := os.MkdirAll(filepath.Join(root, "paths", "000"), 0o755); mkdirErr != nil {
		t.Fatalf("create cache path: %v", mkdirErr)
	}
	if writeErr := os.WriteFile(filepath.Join(root, "paths", "000", "module"), []byte("cached"), 0o644); writeErr != nil {
		t.Fatalf("write cache: %v", writeErr)
	}
	if preparedErr := savePreparedCacheKey(os.Getenv(cacheHelperStateRoot), "go:prepared"); preparedErr != nil {
		t.Fatalf("prepare cache key: %v", preparedErr)
	}
	if saveErr := runCacheSave(context.Background()); saveErr != nil {
		t.Fatalf("save cache: %v", saveErr)
	}
	if archiveCalls != 1 {
		t.Fatalf("archive calls=%d, want 1", archiveCalls)
	}
}

func TestRunCacheHelperSkipsComponentsExcludedByPolicy(t *testing.T) {
	var restored []string
	var claimed []string
	var uploaded []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/internal/workspace-helper/capabilities":
			_, _ = w.Write([]byte(`{"data":{"capability":"cache-capability"}}`))
		case "/api/internal/workspace-helper/cache/restore":
			var request struct {
				Preset string `json:"preset"`
			}
			if decodeErr := json.NewDecoder(r.Body).Decode(&request); decodeErr != nil {
				t.Fatalf("decode restore request: %v", decodeErr)
			}
			restored = append(restored, request.Preset)
			w.WriteHeader(http.StatusNoContent)
		case "/api/internal/workspace-helper/cache/publish-claim":
			var request struct {
				Preset string `json:"preset"`
			}
			if decodeErr := json.NewDecoder(r.Body).Decode(&request); decodeErr != nil {
				t.Fatalf("decode claim request: %v", decodeErr)
			}
			claimed = append(claimed, request.Preset)
			writeAcquiredCacheClaim(w)
		case "/api/internal/workspace-helper/cache/save":
			uploaded = append(uploaded, r.Header.Get("Coyote-Cache-Preset"))
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
	}))
	defer server.Close()

	root := configureCacheHelperForTest(t, server.URL, domain.CachePolicyPull)
	t.Setenv(cacheHelperComponents, "split")
	t.Setenv(cacheHelperBuildImage, "golang:1.27.1")
	t.Setenv(cacheHelperComponentPolicies, `{"go-module":"pull-push","go-build":"push"}`)
	originalArchive := archiveCacheDirectory
	t.Cleanup(func() { archiveCacheDirectory = originalArchive })
	archiveCalls := 0
	archiveCacheDirectory = func(ctx context.Context, source string) (io.ReadCloser, domain.WorkspaceRevisionPublication, error) {
		archiveCalls++
		return workspacepkg.ArchiveDirectory(ctx, source)
	}

	if restoreErr := runCacheRestore(context.Background()); restoreErr != nil {
		t.Fatalf("restore cache: %v", restoreErr)
	}
	if writeErr := os.WriteFile(filepath.Join(root, "paths", "000", "module"), []byte("cached"), 0o644); writeErr != nil {
		t.Fatalf("write module cache: %v", writeErr)
	}
	if writeErr := os.WriteFile(filepath.Join(root, "paths", "001", "build"), []byte("cached"), 0o644); writeErr != nil {
		t.Fatalf("write build cache: %v", writeErr)
	}
	if saveErr := runCacheSave(context.Background()); saveErr != nil {
		t.Fatalf("save cache: %v", saveErr)
	}
	if len(restored) != 1 || restored[0] != "go-module" {
		t.Fatalf("restore requests=%#v, want go-module only", restored)
	}
	if strings.Join(claimed, ",") != "go-module,go-build" || strings.Join(uploaded, ",") != "go-module,go-build" || archiveCalls != 2 {
		t.Fatalf("claims=%#v uploads=%#v archive calls=%d", claimed, uploaded, archiveCalls)
	}

	t.Setenv(cacheHelperComponentPolicies, `{"go-module":"pull","go-build":"pull-push"}`)
	if saveErr := runCacheSave(context.Background()); saveErr != nil {
		t.Fatalf("save with build-only publication: %v", saveErr)
	}
	if strings.Join(claimed, ",") != "go-module,go-build,go-build" || strings.Join(uploaded, ",") != "go-module,go-build,go-build" || archiveCalls != 3 {
		t.Fatalf("claims=%#v uploads=%#v archive calls=%d, want go-build only in second save", claimed, uploaded, archiveCalls)
	}
}

func TestRunCacheSaveUsesKeyPreparedBeforeBuild(t *testing.T) {
	var preparedKey string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/internal/workspace-helper/capabilities":
			_, _ = w.Write([]byte(`{"data":{"capability":"cache-capability"}}`))
		case "/api/internal/workspace-helper/cache/restore":
			var request struct {
				CacheKey string `json:"cache_key"`
			}
			if decodeErr := json.NewDecoder(r.Body).Decode(&request); decodeErr != nil {
				t.Fatalf("decode restore request: %v", decodeErr)
			}
			preparedKey = request.CacheKey
			w.WriteHeader(http.StatusNoContent)
		case "/api/internal/workspace-helper/cache/publish-claim":
			writeAcquiredCacheClaim(w)
		case "/api/internal/workspace-helper/cache/save":
			if savedKey := r.Header.Get("Coyote-Cache-Key"); savedKey != preparedKey {
				t.Fatalf("saved key=%q, prepared key=%q", savedKey, preparedKey)
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
	}))
	defer server.Close()
	root := configureCacheHelperForTest(t, server.URL, domain.CachePolicyPullPush)
	if restoreErr := runCacheRestore(context.Background()); restoreErr != nil {
		t.Fatalf("restore cache: %v", restoreErr)
	}
	if writeErr := os.WriteFile(filepath.Join(os.Getenv(workspaceHelperWorkspacePath), "go.sum"), []byte("example.test/dependency v2.0.0 h1:changed\n"), 0o644); writeErr != nil {
		t.Fatalf("change go.sum: %v", writeErr)
	}
	if mkdirErr := os.MkdirAll(filepath.Join(root, "paths", "000"), 0o755); mkdirErr != nil {
		t.Fatalf("create cache path: %v", mkdirErr)
	}
	if saveErr := runCacheSave(context.Background()); saveErr != nil {
		t.Fatalf("save cache: %v", saveErr)
	}
}

func TestSaveCacheComponentConcurrentLoserSkipsArchiveAndUpload(t *testing.T) {
	var mutex sync.Mutex
	claims := 0
	uploads := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/internal/workspace-helper/cache/publish-claim":
			mutex.Lock()
			claims++
			claimNumber := claims
			mutex.Unlock()
			if claimNumber == 1 {
				writeAcquiredCacheClaim(w)
				return
			}
			_, _ = w.Write([]byte(`{"data":{"outcome":"not_acquired"}}`))
		case "/api/internal/workspace-helper/cache/save":
			mutex.Lock()
			uploads++
			mutex.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
	}))
	defer server.Close()
	originalArchive := archiveCacheDirectory
	t.Cleanup(func() { archiveCacheDirectory = originalArchive })
	archiveCalls := 0
	archiveCacheDirectory = func(ctx context.Context, source string) (io.ReadCloser, domain.WorkspaceRevisionPublication, error) {
		mutex.Lock()
		archiveCalls++
		mutex.Unlock()
		return workspacepkg.ArchiveDirectory(ctx, source)
	}
	source := t.TempDir()
	if writeErr := os.WriteFile(filepath.Join(source, "cache"), []byte("content"), 0o644); writeErr != nil {
		t.Fatalf("write cache source: %v", writeErr)
	}

	var waitGroup sync.WaitGroup
	saveErrors := make(chan error, 2)
	for range 2 {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			saveErrors <- saveCacheComponent(context.Background(), server.URL, "capability", "execution-job", "pod-uid", source, "go", "go:key")
		}()
	}
	waitGroup.Wait()
	close(saveErrors)
	for saveErr := range saveErrors {
		if saveErr != nil {
			t.Fatalf("save publisher: %v", saveErr)
		}
	}
	mutex.Lock()
	defer mutex.Unlock()
	if claims != 2 || archiveCalls != 1 || uploads != 1 {
		t.Fatalf("claims=%d archive calls=%d uploads=%d, want 2, 1, and 1", claims, archiveCalls, uploads)
	}
}

func TestSaveCacheComponentArchiveFailureReleasesClaim(t *testing.T) {
	var releases int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/internal/workspace-helper/cache/publish-claim":
			writeAcquiredCacheClaim(w)
		case "/api/internal/workspace-helper/cache/publish-claim/release":
			releases++
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
	}))
	defer server.Close()
	originalArchive := archiveCacheDirectory
	t.Cleanup(func() { archiveCacheDirectory = originalArchive })
	archiveFailure := errors.New("archive failed")
	archiveCacheDirectory = func(context.Context, string) (io.ReadCloser, domain.WorkspaceRevisionPublication, error) {
		return nil, domain.WorkspaceRevisionPublication{}, archiveFailure
	}

	saveErr := saveCacheComponent(context.Background(), server.URL, "capability", "execution-job", "pod-uid", t.TempDir(), "go", "go:key")
	if !errors.Is(saveErr, archiveFailure) {
		t.Fatalf("save error=%v, want archive failure", saveErr)
	}
	if releases != 1 {
		t.Fatalf("claim releases=%d, want 1", releases)
	}
}

func TestSaveCacheComponentTransportFailureAttemptsReleaseWithoutMaskingError(t *testing.T) {
	var releases int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/internal/workspace-helper/cache/publish-claim":
			writeAcquiredCacheClaim(w)
		case "/api/internal/workspace-helper/cache/save":
			w.WriteHeader(http.StatusInternalServerError)
		case "/api/internal/workspace-helper/cache/publish-claim/release":
			releases++
			w.WriteHeader(http.StatusInternalServerError)
		default:
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
	}))
	defer server.Close()
	source := t.TempDir()
	if writeErr := os.WriteFile(filepath.Join(source, "cache"), []byte("content"), 0o644); writeErr != nil {
		t.Fatalf("write cache source: %v", writeErr)
	}

	saveErr := saveCacheComponent(context.Background(), server.URL, "capability", "execution-job", "pod-uid", source, "go", "go:key")
	if saveErr == nil || !strings.Contains(saveErr.Error(), "cache save returned HTTP 500") {
		t.Fatalf("save error=%v, want original save HTTP error", saveErr)
	}
	if releases != 1 {
		t.Fatalf("claim releases=%d, want 1", releases)
	}
}

func TestRunCacheHelperPolicyAndConfiguration(t *testing.T) {
	if restoreErr := runCacheRestore(context.Background()); restoreErr == nil {
		t.Fatal("expected restore configuration error")
	}
	root := configureCacheHelperForTest(t, "http://127.0.0.1:1", domain.CachePolicyOff)
	if restoreErr := runCacheRestore(context.Background()); restoreErr != nil {
		t.Fatalf("off-policy restore: %v", restoreErr)
	}
	if _, statErr := os.Stat(filepath.Join(root, "paths", "000")); statErr != nil {
		t.Fatalf("cache mount directory: %v", statErr)
	}
	if saveErr := runCacheSave(context.Background()); saveErr != nil {
		t.Fatalf("off-policy save: %v", saveErr)
	}
	t.Setenv(cacheHelperPolicy, string(domain.CachePolicyPull))
	if saveErr := runCacheSave(context.Background()); saveErr != nil {
		t.Fatalf("pull-policy save: %v", saveErr)
	}
}

func TestCacheComponentPolicies(t *testing.T) {
	testCases := []struct {
		name    string
		value   string
		want    map[string]domain.CachePolicy
		wantErr string
	}{
		{name: "absent"},
		{name: "malformed", value: "{", wantErr: "parse cache component policies"},
		{name: "empty", value: "{}", wantErr: "cannot be empty"},
		{name: "blank component", value: `{"":"pull"}`, wantErr: "invalid cache component policy"},
		{name: "invalid policy", value: `{"go-module":"invalid"}`, wantErr: "invalid cache component policy"},
		{name: "normalized", value: `{"go-module":" PULL ","go-build":"push"}`, want: map[string]domain.CachePolicy{"go-module": domain.CachePolicyPull, "go-build": domain.CachePolicyPush}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Setenv(cacheHelperComponentPolicies, testCase.value)
			policies, policyErr := cacheComponentPolicies()
			if testCase.wantErr != "" {
				if policyErr == nil || !strings.Contains(policyErr.Error(), testCase.wantErr) {
					t.Fatalf("component policy error=%v, want %q", policyErr, testCase.wantErr)
				}
				return
			}
			if policyErr != nil || !reflect.DeepEqual(policies, testCase.want) {
				t.Fatalf("component policies=%#v err=%v, want %#v", policies, policyErr, testCase.want)
			}
		})
	}
}

func TestCachePolicyOperationEligibility(t *testing.T) {
	testCases := []struct {
		policy      domain.CachePolicy
		wantRestore bool
		wantSave    bool
	}{
		{policy: domain.CachePolicyOff},
		{policy: domain.CachePolicyPull, wantRestore: true},
		{policy: domain.CachePolicyPush, wantSave: true},
		{policy: domain.CachePolicyPullPush, wantRestore: true, wantSave: true},
	}
	for _, testCase := range testCases {
		if got := cachePolicyAllowsRestore(testCase.policy); got != testCase.wantRestore {
			t.Fatalf("restore eligibility for %q=%t, want %t", testCase.policy, got, testCase.wantRestore)
		}
		if got := cachePolicyAllowsSave(testCase.policy); got != testCase.wantSave {
			t.Fatalf("save eligibility for %q=%t, want %t", testCase.policy, got, testCase.wantSave)
		}
	}
}

func writeAcquiredCacheClaim(w http.ResponseWriter) {
	_, _ = w.Write([]byte(`{"data":{"outcome":"acquired","claim_token":"claim-token"}}`))
}

func TestRunCacheRestoreTreatsMissAndTransportFailuresAsSideEffects(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/internal/workspace-helper/capabilities":
			_, _ = w.Write([]byte(`{"data":{"capability":"restore-capability"}}`))
		case "/api/internal/workspace-helper/cache/restore":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
	}))
	defer server.Close()
	root := configureCacheHelperForTest(t, server.URL, domain.CachePolicyPull)
	if restoreErr := runCacheRestore(context.Background()); restoreErr != nil {
		t.Fatalf("cache miss: %v", restoreErr)
	}
	if _, statErr := os.Stat(filepath.Join(root, "paths", "001")); statErr != nil {
		t.Fatalf("cache mount directory: %v", statErr)
	}
	t.Setenv(workspaceHelperAPIURL, "http://127.0.0.1:1")
	if restoreErr := runCacheRestore(context.Background()); restoreErr != nil {
		t.Fatalf("cache transport failure must be non-fatal: %v", restoreErr)
	}
}

func TestRunCacheSaveTreatsTransportFailuresAsSideEffects(t *testing.T) {
	root := configureCacheHelperForTest(t, "http://127.0.0.1:1", domain.CachePolicyPush)
	if mkdirErr := os.MkdirAll(filepath.Join(root, "paths", "000"), 0o755); mkdirErr != nil {
		t.Fatalf("create cache path: %v", mkdirErr)
	}
	if saveErr := runCacheSave(context.Background()); saveErr != nil {
		t.Fatalf("cache transport failure must be non-fatal: %v", saveErr)
	}
}

func TestCacheHelperHTTPErrorIncludesBoundedSafeResponseBody(t *testing.T) {
	response := &http.Response{StatusCode: http.StatusBadRequest, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"invalid cache request"}}`))}
	if err := cacheHelperHTTPError("save", response); err == nil || err.Error() != `cache save returned HTTP 400: {"error":{"message":"invalid cache request"}}` {
		t.Fatalf("error=%v", err)
	}
	longBody := strings.Repeat("x", maxCacheHelperErrorResponseBytes+1)
	response = &http.Response{StatusCode: http.StatusInternalServerError, Header: http.Header{"Content-Type": []string{"text/plain"}}, Body: io.NopCloser(strings.NewReader(longBody))}
	if err := cacheHelperHTTPError("restore", response); err == nil || !strings.Contains(err.Error(), "... (truncated)") || len(err.Error()) > len("cache restore returned HTTP 500: ")+maxCacheHelperErrorResponseBytes+len("... (truncated)") {
		t.Fatalf("bounded error=%v", err)
	}
}

func TestRestoreCacheArchiveRecreatesMountPathsAfterFailure(t *testing.T) {
	root := t.TempDir()
	size := int64(7)
	publication := domain.WorkspaceRevisionPublication{ContentDigest: "sha256:invalid", SizeBytes: &size}
	if restoreErr := restoreCacheArchive(context.Background(), strings.NewReader("invalid"), publication, root, "go", "."); restoreErr == nil {
		t.Fatal("expected invalid archive error")
	}
	for _, path := range []string{"paths/000", "paths/001"} {
		if _, statErr := os.Stat(filepath.Join(root, path)); statErr != nil {
			t.Fatalf("cache mount directory %s: %v", path, statErr)
		}
	}
}

func configureCacheHelperForTest(t *testing.T, apiURL string, policy domain.CachePolicy) string {
	t.Helper()
	workspaceRoot := t.TempDir()
	if writeErr := os.WriteFile(filepath.Join(workspaceRoot, "go.mod"), []byte("module example.test/cache\n"), 0o644); writeErr != nil {
		t.Fatalf("write go.mod: %v", writeErr)
	}
	if writeErr := os.WriteFile(filepath.Join(workspaceRoot, "go.sum"), []byte("example.test/dependency v1.0.0 h1:checksum\n"), 0o644); writeErr != nil {
		t.Fatalf("write go.sum: %v", writeErr)
	}
	root := t.TempDir()
	stateRoot := t.TempDir()
	tokenPath := filepath.Join(t.TempDir(), "token")
	if writeErr := os.WriteFile(tokenPath, []byte("projected-token"), 0o600); writeErr != nil {
		t.Fatalf("write token: %v", writeErr)
	}
	t.Setenv(workspaceHelperAPIURL, apiURL)
	t.Setenv(workspaceHelperTokenPath, tokenPath)
	t.Setenv(workspaceHelperExecutionJobID, "execution-job")
	t.Setenv(workspaceHelperPodUID, "pod-uid")
	t.Setenv(workspaceHelperWorkspacePath, workspaceRoot)
	t.Setenv(cacheHelperRoot, root)
	t.Setenv(cacheHelperStateRoot, stateRoot)
	t.Setenv(cacheHelperPreset, "go")
	t.Setenv(cacheHelperPolicy, string(policy))
	t.Setenv(cacheHelperWorkingDir, ".")
	return root
}
