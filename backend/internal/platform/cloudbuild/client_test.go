package cloudbuild

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	artifactregistry "google.golang.org/api/artifactregistry/v1"
	googlecloudbuild "google.golang.org/api/cloudbuild/v1"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"

	"github.com/radiation/coyote-ci/backend/internal/domain"
	"github.com/radiation/coyote-ci/backend/internal/service"
)

func TestBuildRequestDerivesConfiguredArtifactRegistryDestination(t *testing.T) {
	client := &Client{projectID: "coyote-prod", artifactRegistryRepository: "us-central1-docker.pkg.dev/coyote-prod/ci-images", runtimeServiceAccount: "cloud-build@coyote-prod.iam.gserviceaccount.com"}
	build, err := client.buildRequest(domain.ImageBuildRequest{
		ExecutionJobID: "job-1",
		Source:         domain.ImageBuildSource{Bucket: "sources", Object: "job-1.tar.gz", Generation: "42"},
		Spec:           domain.RemoteImageBuildSpec{ContextPath: "backend", DockerfilePath: "backend/Dockerfile", TargetImageReference: "coyote-ci/backend"},
		Timeout:        10 * time.Minute,
	})
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	want := "us-central1-docker.pkg.dev/coyote-prod/ci-images/coyote-ci/backend"
	if len(build.Images) != 1 || build.Images[0] != want || build.Steps[0].Args[2] != "--tag="+want {
		t.Fatalf("image destination=%#v args=%#v, want %q", build.Images, build.Steps[0].Args, want)
	}
	if build.Timeout != "600s" {
		t.Fatalf("timeout=%q, want protobuf duration seconds", build.Timeout)
	}
	if build.Options == nil || build.Options.Logging != "CLOUD_LOGGING_ONLY" {
		t.Fatalf("logging options=%+v, want CLOUD_LOGGING_ONLY", build.Options)
	}
	if build.ServiceAccount != "projects/coyote-prod/serviceAccounts/cloud-build@coyote-prod.iam.gserviceaccount.com" {
		t.Fatalf("service account=%q", build.ServiceAccount)
	}
}

func TestBuildRequestDerivesVersionedArtifactRegistryDestination(t *testing.T) {
	client := &Client{artifactRegistryRepository: "us-central1-docker.pkg.dev/coyote-prod/ci-images"}
	target, targetErr := client.ResolveTargetImageReference("acme/api", "1.4.2")
	if targetErr != nil {
		t.Fatalf("resolve target: %v", targetErr)
	}
	build, buildErr := client.buildRequest(domain.ImageBuildRequest{
		ExecutionJobID:          "job-1",
		Source:                  domain.ImageBuildSource{Bucket: "sources", Object: "job-1.tar.gz", Generation: "42"},
		Spec:                    domain.RemoteImageBuildSpec{ContextPath: ".", DockerfilePath: "Dockerfile", TargetImageReference: "acme/api"},
		PublishedImageReference: target,
	})
	if buildErr != nil {
		t.Fatalf("build request: %v", buildErr)
	}
	if want := "us-central1-docker.pkg.dev/coyote-prod/ci-images/acme/api:1.4.2"; target != want || build.Images[0] != want || build.Steps[0].Args[2] != "--tag="+want {
		t.Fatalf("target=%q images=%#v args=%#v, want %q", target, build.Images, build.Steps[0].Args, want)
	}
}

func TestBuildRequestSelectsExplicitTarget(t *testing.T) {
	client := &Client{artifactRegistryRepository: "registry.example/ci"}
	request := domain.ImageBuildRequest{ExecutionJobID: "job-1", Source: domain.ImageBuildSource{Generation: "1"}, Spec: domain.RemoteImageBuildSpec{ContextPath: "backend", DockerfilePath: "backend/Dockerfile", Target: "source-runtime", TargetImageReference: "coyote-ci/backend"}, Artifacts: []domain.ImageBuildArtifact{{Name: "coyote-server"}}}
	build, err := client.buildRequest(request)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if strings.Join(build.Steps[0].Args, " ") == "" || !contains(build.Steps[0].Args, "--target=source-runtime") {
		t.Fatalf("build args=%#v, want source runtime target", build.Steps[0].Args)
	}
	request.Spec.Target = ""
	build, err = client.buildRequest(request)
	if err != nil || contains(build.Steps[0].Args, "--target=source-runtime") {
		t.Fatalf("artifact build args=%#v err=%v", build.Steps[0].Args, err)
	}
}

func TestBuildRequestEnablesDockerBuildKit(t *testing.T) {
	client := &Client{artifactRegistryRepository: "registry.example/ci"}
	build, err := client.buildRequest(domain.ImageBuildRequest{
		ExecutionJobID: "job-1",
		Source:         domain.ImageBuildSource{Generation: "1"},
		Spec:           domain.RemoteImageBuildSpec{ContextPath: "backend", DockerfilePath: "backend/Dockerfile", TargetImageReference: "coyote-ci/backend"},
	})
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if !contains(build.Steps[0].Env, "DOCKER_BUILDKIT=1") {
		t.Fatalf("build step environment=%#v, want DOCKER_BUILDKIT=1", build.Steps[0].Env)
	}
}

func TestMultiPlatformBuildRequest(t *testing.T) {
	client := &Client{artifactRegistryRepository: "registry.example/ci"}
	request := domain.ImageBuildRequest{Source: domain.ImageBuildSource{Generation: "1"}, PublishedImageReference: "registry.example/ci/server:1.2.3", Spec: domain.RemoteImageBuildSpec{ContextPath: "backend", DockerfilePath: "backend/Dockerfile", Platforms: []string{"linux/amd64", "linux/arm64"}}}
	for _, timeout := range []time.Duration{10 * time.Minute, 15 * time.Minute, 20 * time.Minute} {
		request.Timeout = timeout
		timedBuild, timeoutErr := client.buildRequest(request)
		if timeoutErr != nil {
			t.Fatal(timeoutErr)
		}
		if timedBuild.Timeout != strconv.FormatInt(int64(timeout/time.Second), 10)+"s" {
			t.Fatalf("multi-platform timeout = %q, want %s", timedBuild.Timeout, timeout)
		}
		for _, step := range timedBuild.Steps {
			if step.Timeout != "" {
				t.Fatalf("step timeout %q overrides the build deadline", step.Timeout)
			}
		}
	}
	build, err := client.buildRequest(request)
	if err != nil {
		t.Fatal(err)
	}
	if len(build.Images) != 0 || len(build.Steps) != 3 || build.Substitutions["_COYOTE_IMAGE"] != request.PublishedImageReference {
		t.Fatalf("unexpected build: %+v", build)
	}
	encoded, marshalErr := json.Marshal(build)
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	var payload struct {
		Options *struct {
			Logging            string `json:"logging"`
			SubstitutionOption string `json:"substitutionOption"`
		} `json:"options"`
	}
	if decodeErr := json.Unmarshal(encoded, &payload); decodeErr != nil {
		t.Fatal(decodeErr)
	}
	if payload.Options == nil || payload.Options.Logging != "CLOUD_LOGGING_ONLY" || payload.Options.SubstitutionOption != "ALLOW_LOOSE" {
		t.Fatalf("missing multi-platform request options: %s", encoded)
	}
	args := build.Steps[2].Args
	for _, argument := range []string{"buildx", "--push", "--platform=linux/amd64,linux/arm64", "--tag=" + request.PublishedImageReference} {
		if !contains(args, argument) {
			t.Fatalf("missing %s in %v", argument, args)
		}
	}
	for _, platforms := range [][]string{{"linux/386"}, {"linux/amd64", "linux/amd64"}} {
		request.Spec.Platforms = platforms
		if _, buildErr := client.buildRequest(request); buildErr == nil {
			t.Fatal("invalid platforms accepted")
		}
	}
	request.Spec.Platforms = []string{"linux/amd64"}
	for _, reference := range []string{"registry.example/ci/server", "other.example/server:1.2.3"} {
		request.PublishedImageReference = reference
		if _, buildErr := client.buildRequest(request); buildErr == nil {
			t.Fatal("invalid target accepted")
		}
	}
}

func TestValidateImageIndex(t *testing.T) {
	image := &artifactregistry.DockerImage{MediaType: "application/vnd.oci.image.index.v1+json", ImageManifests: []*artifactregistry.ImageManifest{{Os: "linux", Architecture: "amd64", Digest: "sha256:" + strings.Repeat("a", 64)}, {Os: "linux", Architecture: "arm64", Digest: "sha256:" + strings.Repeat("b", 64)}}}
	platforms := []string{"linux/amd64", "linux/arm64"}
	if err := validateImageIndex(image, platforms); err != nil {
		t.Fatal(err)
	}
	image.MediaType = "application/vnd.docker.distribution.manifest.list.v2+json"
	if err := validateImageIndex(image, platforms); err != nil {
		t.Fatal(err)
	}
	image.ImageManifests = image.ImageManifests[:1]
	if err := validateImageIndex(image, platforms); err == nil {
		t.Fatal("missing architecture accepted")
	}
	image.MediaType = "application/vnd.oci.image.manifest.v1+json"
	if err := validateImageIndex(image, platforms[:1]); err == nil {
		t.Fatal("single manifest accepted")
	}
}

func TestMultiPlatformPublishedIndexCapture(t *testing.T) {
	indexDigest := "sha256:" + strings.Repeat("a", 64)
	childDigest := "sha256:" + strings.Repeat("b", 64)
	failure := ""
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(request.URL.Path, "/builds/"):
			if failure == "build" {
				http.Error(writer, "unavailable", http.StatusServiceUnavailable)
				return
			}
			_ = json.NewEncoder(writer).Encode(googlecloudbuild.Build{Status: "SUCCESS", Substitutions: map[string]string{"_COYOTE_IMAGE": "us-central1-docker.pkg.dev/project/ci/server:1.2.3", "_COYOTE_PLATFORMS": "linux/amd64,linux/arm64"}, Results: &googlecloudbuild.Results{Images: []*googlecloudbuild.BuiltImage{{Digest: childDigest}}}})
		case strings.Contains(request.URL.Path, "/tags/"):
			if failure == "tag" {
				http.Error(writer, "unavailable", http.StatusServiceUnavailable)
				return
			}
			if failure == "missing" {
				http.NotFound(writer, request)
				return
			}
			_ = json.NewEncoder(writer).Encode(artifactregistry.Tag{Version: "projects/project/locations/us-central1/repositories/ci/packages/server/versions/" + indexDigest})
		case strings.Contains(request.URL.Path, "/dockerImages/"):
			if failure == "index" {
				http.Error(writer, "unavailable", http.StatusServiceUnavailable)
				return
			}
			if !strings.Contains(request.URL.Path, indexDigest) {
				t.Errorf("did not query actual index: %s", request.URL.Path)
			}
			mediaType := "application/vnd.oci.image.index.v1+json"
			if failure == "platform" {
				mediaType = "application/vnd.oci.image.manifest.v1+json"
			}
			_ = json.NewEncoder(writer).Encode(artifactregistry.DockerImage{MediaType: mediaType, ImageManifests: []*artifactregistry.ImageManifest{{Os: "linux", Architecture: "amd64", Digest: childDigest}, {Os: "linux", Architecture: "arm64", Digest: childDigest}}})
		default:
			_ = json.NewEncoder(writer).Encode(artifactregistry.Repository{DockerConfig: &artifactregistry.DockerRepositoryConfig{ImmutableTags: failure != "immutable"}})
		}
	}))
	defer server.Close()
	client, err := New(context.Background(), Config{ProjectID: "project", Location: "us-central1", RuntimeServiceAccount: "builder@example.com", ArtifactRegistryRepository: "us-central1-docker.pkg.dev/project/ci"}, option.WithEndpoint(server.URL), option.WithoutAuthentication())
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{"", "build", "immutable", "tag", "missing", "index", "platform"} {
		failure = scenario
		result, getErr := client.Get(context.Background(), domain.ImageBuildHandle{ID: "build-1"})
		if scenario == "" {
			if getErr != nil || result.ImageDigest != indexDigest || result.PublishedImageDigestReference != "us-central1-docker.pkg.dev/project/ci/server@"+indexDigest {
				t.Fatalf("index result=%+v error=%v", result, getErr)
			}
		} else if getErr == nil && result.Status != domain.ImageBuildStatusFailed {
			t.Fatalf("failure %s accepted: %+v", scenario, result)
		}
	}
}

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func TestBuildRequestRejectsNonLogicalImageName(t *testing.T) {
	client := &Client{artifactRegistryRepository: "us-central1-docker.pkg.dev/coyote-prod/ci-images"}
	_, err := client.buildRequest(domain.ImageBuildRequest{Spec: domain.RemoteImageBuildSpec{TargetImageReference: "../production/api"}})
	if err == nil {
		t.Fatal("expected non-logical image name to be rejected")
	}
}

func TestArtifactRegistryReferenceHelpers(t *testing.T) {
	repository, repositoryErr := artifactRegistryRepositoryName("us-central1-docker.pkg.dev/project/ci")
	if repositoryErr != nil || repository != "projects/project/locations/us-central1/repositories/ci" {
		t.Fatalf("repository=%q err=%v", repository, repositoryErr)
	}
	if _, invalidErr := artifactRegistryRepositoryName("registry.example/ci"); invalidErr == nil {
		t.Fatal("expected invalid repository error")
	}
	for _, testCase := range []struct {
		reference  string
		wantTag    string
		wantTagged bool
		wantRepo   string
	}{
		{reference: "us-central1-docker.pkg.dev/project/ci/acme/api:1.4.2", wantTag: "1.4.2", wantTagged: true, wantRepo: "us-central1-docker.pkg.dev/project/ci/acme/api"},
		{reference: "us-central1-docker.pkg.dev/project/ci/acme/api", wantRepo: "us-central1-docker.pkg.dev/project/ci/acme/api"},
	} {
		tag, tagged := imageTag(testCase.reference)
		if tag != testCase.wantTag || tagged != testCase.wantTagged || imageRepository(testCase.reference) != testCase.wantRepo {
			t.Fatalf("reference=%q tag=%q tagged=%t repository=%q", testCase.reference, tag, tagged, imageRepository(testCase.reference))
		}
	}
}

func TestClientRejectsInvalidVersionedPublicationReferencesBeforeRegistryCalls(t *testing.T) {
	client := &Client{artifactRegistryRepository: "us-central1-docker.pkg.dev/project/ci"}
	legacy, legacyErr := client.ResolveTargetImageReference("acme/api", "")
	if legacyErr != nil || legacy != "us-central1-docker.pkg.dev/project/ci/acme/api" {
		t.Fatalf("legacy=%q err=%v", legacy, legacyErr)
	}
	if _, targetErr := client.ResolveTargetImageReference("acme/api:1.4.2", "1.4.2"); targetErr == nil {
		t.Fatal("expected logical image validation error")
	}
	if immutableErr := client.EnsureImmutableTags(context.Background(), "registry.example/acme/api:1.4.2"); !errors.Is(immutableErr, service.ErrImmutableImageTagsRequired) {
		t.Fatalf("immutable error=%v", immutableErr)
	}
	if _, _, resolveErr := client.ResolvePublishedDigest(context.Background(), "us-central1-docker.pkg.dev/project/ci/acme/api"); resolveErr == nil {
		t.Fatal("expected untagged reference error")
	}
}

func TestBuildRequestRejectsInvalidSourceGeneration(t *testing.T) {
	client := &Client{artifactRegistryRepository: "registry.example/ci"}
	_, err := client.buildRequest(domain.ImageBuildRequest{Source: domain.ImageBuildSource{Generation: "not-a-generation"}, Spec: domain.RemoteImageBuildSpec{TargetImageReference: "coyote-ci/backend"}})
	if err == nil {
		t.Fatal("expected invalid source generation to be rejected")
	}
}

func TestClientHelpers(t *testing.T) {
	client := &Client{projectID: "project", location: "us-central1", artifactRegistryRepository: "registry.example/ci"}
	if got := client.resourceName(domain.ImageBuildHandle{ID: "build-1"}); got != "projects/project/locations/us-central1/builds/build-1" {
		t.Fatalf("resource name=%q", got)
	}
	if got := client.resourceName(domain.ImageBuildHandle{ResourceName: "explicit"}); got != "explicit" {
		t.Fatalf("explicit resource name=%q", got)
	}
	for input, want := range map[string]domain.ImageBuildStatus{"PENDING": domain.ImageBuildStatusQueued, "QUEUED": domain.ImageBuildStatusQueued, "WORKING": domain.ImageBuildStatusRunning, "SUCCESS": domain.ImageBuildStatusSuccess, "CANCELLED": domain.ImageBuildStatusCanceled, "FAILURE": domain.ImageBuildStatusFailed} {
		if got := mapStatus(input); got != want {
			t.Fatalf("status %q=%q, want %q", input, got, want)
		}
	}
	result := resultFromBuild(&googlecloudbuild.Build{Status: "SUCCESS", CreateTime: "2026-09-14T10:00:00Z", StartTime: "2026-09-14T10:01:00Z", FinishTime: "2026-09-14T10:03:00Z", LogUrl: "https://logs", Results: &googlecloudbuild.Results{Images: []*googlecloudbuild.BuiltImage{{Name: "registry.example/ci/coyote-ci/backend:1.4.2", Digest: "sha256:abc"}}}})
	if result.Status != domain.ImageBuildStatusSuccess || result.PublishedImageReference != "registry.example/ci/coyote-ci/backend:1.4.2" || result.ImageDigest != "sha256:abc" || result.PublishedImageDigestReference != "registry.example/ci/coyote-ci/backend@sha256:abc" || result.ExternalLogURL != "https://logs" {
		t.Fatalf("result=%+v", result)
	}
	if result.Timing == nil || len(result.Timing.Phases) != 4 || result.Timing.Phases[1].Name != "queue" || result.Timing.Phases[1].StartedAt == nil || result.Timing.Phases[1].FinishedAt == nil || result.Timing.Phases[1].FinishedAt.Sub(*result.Timing.Phases[1].StartedAt) != time.Minute {
		t.Fatalf("timing=%+v", result.Timing)
	}
	failed := resultFromBuild(&googlecloudbuild.Build{Status: "FAILURE", StatusDetail: "status detail", FailureInfo: &googlecloudbuild.FailureInfo{Detail: "failure detail"}})
	if failed.FailureDetail != "failure detail" {
		t.Fatalf("failure result=%+v", failed)
	}
}

func TestClientCallsCloudBuildAPI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/builds"):
			var build googlecloudbuild.Build
			if decodeErr := json.NewDecoder(request.Body).Decode(&build); decodeErr != nil {
				t.Fatalf("decode submitted build: %v", decodeErr)
			}
			if build.Timeout != "60s" {
				t.Fatalf("submitted timeout=%q, want %q", build.Timeout, "60s")
			}
			_, _ = writer.Write([]byte(`{"metadata":{"build":{"id":"build-1","name":"projects/project/locations/us-central1/builds/build-1"}}}`))
		case request.Method == http.MethodGet && strings.HasSuffix(request.URL.Path, "/builds/build-1"):
			_, _ = writer.Write([]byte(`{"id":"build-1","status":"SUCCESS","results":{"images":[{"digest":"sha256:abc"}]}}`))
		case request.Method == http.MethodGet && strings.HasSuffix(request.URL.Path, "/builds"):
			_, _ = writer.Write([]byte(`{"builds":[{"id":"build-1","name":"projects/project/locations/us-central1/builds/build-1"}]}`))
		case request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, ":cancel"):
			_, _ = writer.Write([]byte(`{}`))
		default:
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL.String())
		}
	}))
	defer server.Close()
	client, newErr := New(context.Background(), Config{ProjectID: "project", Location: "us-central1", RuntimeServiceAccount: "build@example.com", ArtifactRegistryRepository: "us-central1-docker.pkg.dev/project/ci"}, option.WithEndpoint(server.URL+"/"), option.WithoutAuthentication())
	if newErr != nil {
		t.Fatalf("new client: %v", newErr)
	}

	handle, submitErr := client.Submit(context.Background(), domain.ImageBuildRequest{ExecutionJobID: "job-1", Source: domain.ImageBuildSource{Bucket: "sources", Object: "source.tar.gz", Generation: "1"}, Spec: domain.RemoteImageBuildSpec{ContextPath: "backend", DockerfilePath: "backend/Dockerfile", TargetImageReference: "coyote-ci/backend"}, Timeout: time.Minute})
	if submitErr != nil || handle.ID != "build-1" {
		t.Fatalf("submit handle=%+v err=%v", handle, submitErr)
	}
	result, getErr := client.Get(context.Background(), handle)
	if getErr != nil || result.ImageDigest != "sha256:abc" {
		t.Fatalf("get result=%+v err=%v", result, getErr)
	}
	adopted, found, findErr := client.FindByExecutionJobID(context.Background(), "job-1")
	if findErr != nil || !found || adopted.ID != "build-1" {
		t.Fatalf("find handle=%+v found=%t err=%v", adopted, found, findErr)
	}
	if cancelErr := client.Cancel(context.Background(), handle); cancelErr != nil {
		t.Fatalf("cancel: %v", cancelErr)
	}
}

func TestArtifactRegistryInspectorRequiresImmutableTagsAndResolvesDigest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.Method == http.MethodGet && strings.HasSuffix(request.URL.Path, "/repositories/ci"):
			_, _ = writer.Write([]byte(`{"dockerConfig":{"immutableTags":true}}`))
		case request.Method == http.MethodGet && strings.Contains(request.URL.Path, "/packages/") && strings.HasSuffix(request.URL.Path, "/tags/1.4.2"):
			_, _ = writer.Write([]byte(`{"name":"projects/project/locations/us-central1/repositories/ci/packages/acme%2Fapi/tags/1.4.2","version":"projects/project/locations/us-central1/repositories/ci/packages/acme%2Fapi/versions/sha256:` + strings.Repeat("a", 64) + `"}`))
		default:
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL.String())
		}
	}))
	defer server.Close()
	client, newErr := New(context.Background(), Config{ProjectID: "project", Location: "us-central1", RuntimeServiceAccount: "build@example.com", ArtifactRegistryRepository: "us-central1-docker.pkg.dev/project/ci"}, option.WithEndpoint(server.URL+"/"), option.WithoutAuthentication())
	if newErr != nil {
		t.Fatalf("new client: %v", newErr)
	}
	reference := "us-central1-docker.pkg.dev/project/ci/acme/api:1.4.2"
	if immutableErr := client.EnsureImmutableTags(context.Background(), reference); immutableErr != nil {
		t.Fatalf("ensure immutable tags: %v", immutableErr)
	}
	digest, found, resolveErr := client.ResolvePublishedDigest(context.Background(), reference)
	if resolveErr != nil || !found || digest != "us-central1-docker.pkg.dev/project/ci/acme/api@sha256:"+strings.Repeat("a", 64) {
		t.Fatalf("digest=%q found=%t err=%v", digest, found, resolveErr)
	}
}

func TestArtifactRegistryInspectorFailsClosedWhenImmutableTagsCannotBeVerified(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		response string
	}{
		{name: "mutable repository", response: `{"dockerConfig":{"immutableTags":false}}`},
		{name: "lookup failure", status: http.StatusServiceUnavailable, response: `{"error":{"code":503,"message":"unavailable"}}`},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				writer.Header().Set("Content-Type", "application/json")
				if testCase.status != 0 {
					writer.WriteHeader(testCase.status)
				}
				_, _ = writer.Write([]byte(testCase.response))
			}))
			defer server.Close()
			client, newErr := New(context.Background(), Config{ProjectID: "project", Location: "us-central1", RuntimeServiceAccount: "build@example.com", ArtifactRegistryRepository: "us-central1-docker.pkg.dev/project/ci"}, option.WithEndpoint(server.URL+"/"), option.WithoutAuthentication())
			if newErr != nil {
				t.Fatalf("new client: %v", newErr)
			}
			ensureErr := client.EnsureImmutableTags(context.Background(), "us-central1-docker.pkg.dev/project/ci/acme/api:1.4.2")
			if ensureErr == nil {
				t.Fatal("expected immutable tag verification failure")
			}
			if testCase.status == 0 && !errors.Is(ensureErr, service.ErrImmutableImageTagsRequired) {
				t.Fatalf("ensure error=%v", ensureErr)
			}
		})
	}
}

func TestClientSubmitClassifiesProviderErrors(t *testing.T) {
	for _, testCase := range []struct {
		name       string
		statusCode int
		retryable  bool
	}{
		{name: "bad request", statusCode: http.StatusBadRequest},
		{name: "unavailable", statusCode: http.StatusServiceUnavailable, retryable: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(testCase.statusCode)
				_, _ = writer.Write([]byte(`{"error":{"code":` + strconv.Itoa(testCase.statusCode) + `,"message":"provider failure"}}`))
			}))
			defer server.Close()

			client, newErr := New(context.Background(), Config{ProjectID: "project", Location: "us-central1", RuntimeServiceAccount: "build@example.com", ArtifactRegistryRepository: "us-central1-docker.pkg.dev/project/ci"}, option.WithEndpoint(server.URL+"/"), option.WithoutAuthentication())
			if newErr != nil {
				t.Fatalf("new client: %v", newErr)
			}
			_, submitErr := client.Submit(context.Background(), domain.ImageBuildRequest{ExecutionJobID: "job-1", Source: domain.ImageBuildSource{Bucket: "sources", Object: "source.tar.gz", Generation: "1"}, Spec: domain.RemoteImageBuildSpec{ContextPath: "backend", DockerfilePath: "backend/Dockerfile", TargetImageReference: "coyote-ci/backend"}, Timeout: time.Minute})
			var classifiedErr *submissionError
			if !errors.As(submitErr, &classifiedErr) || classifiedErr.Retryable() != testCase.retryable {
				t.Fatalf("submit error=%v retryable=%t, want %t", submitErr, classifiedErr != nil && classifiedErr.Retryable(), testCase.retryable)
			}
		})
	}
}

func TestMachineType(t *testing.T) {
	config := Config{ProjectID: "project", Location: "us-central1", RuntimeServiceAccount: "build@example.com", ArtifactRegistryRepository: "us-central1-docker.pkg.dev/project/ci"}
	for _, invalid := range []string{"UNSPECIFIED", "e2_highcpu_8", "E2_HIGHCPU_16"} {
		config.MachineType = invalid
		if _, newErr := New(t.Context(), config, option.WithoutAuthentication()); newErr == nil || !strings.Contains(newErr.Error(), "invalid CLOUD_BUILD_MACHINE_TYPE") {
			t.Fatalf("machine type %q: got %v", invalid, newErr)
		}
	}
	for _, machineType := range []string{"", "E2_MEDIUM", "E2_STANDARD_2", "E2_HIGHCPU_8", "E2_HIGHCPU_32", "N1_HIGHCPU_8", "N1_HIGHCPU_32"} {
		t.Run("create/"+machineType, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				var payload struct{ Options map[string]string }
				if decodeErr := json.NewDecoder(request.Body).Decode(&payload); decodeErr != nil {
					t.Error(decodeErr)
				}
				if got, present := payload.Options["machineType"]; got != machineType || present != (machineType != "") {
					t.Errorf("Create options = %v, want machine type %q (omitted when empty)", payload.Options, machineType)
				}
				writer.Header().Set("Content-Type", "application/json")
				_, _ = writer.Write([]byte(`{"metadata":{"build":{"id":"build-1"}}}`))
			}))
			defer server.Close()
			config.MachineType = machineType
			client, newErr := New(t.Context(), config, option.WithEndpoint(server.URL+"/"), option.WithoutAuthentication())
			if newErr != nil {
				t.Fatal(newErr)
			}
			for _, platforms := range [][]string{nil, {"linux/amd64", "linux/arm64"}} {
				request := domain.ImageBuildRequest{Source: domain.ImageBuildSource{Generation: "1"}, PublishedImageReference: config.ArtifactRegistryRepository + "/server:1.0.0", Spec: domain.RemoteImageBuildSpec{Platforms: platforms}}
				if _, submitErr := client.Submit(t.Context(), request); submitErr != nil {
					t.Fatal(submitErr)
				}
			}
		})
	}
}

func TestNewRequiresCloudBuildConfiguration(t *testing.T) {
	if _, err := New(context.Background(), Config{}); err == nil {
		t.Fatal("expected incomplete configuration error")
	}
}

func TestIsRetryableAPIError(t *testing.T) {
	for _, testCase := range []struct {
		name string
		err  error
		want bool
	}{
		{name: "bad request", err: &googleapi.Error{Code: http.StatusBadRequest}, want: false},
		{name: "rate limited", err: &googleapi.Error{Code: http.StatusTooManyRequests}, want: true},
		{name: "unavailable", err: &googleapi.Error{Code: http.StatusServiceUnavailable}, want: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if got := isRetryableAPIError(testCase.err); got != testCase.want {
				t.Fatalf("retryable=%t, want %t", got, testCase.want)
			}
		})
	}
}

func TestIsRetryableAPIErrorForContextAndNetworkErrors(t *testing.T) {
	for _, testCase := range []struct {
		name string
		err  error
	}{
		{name: "context canceled", err: context.Canceled},
		{name: "context deadline", err: context.DeadlineExceeded},
		{name: "network timeout", err: &net.DNSError{IsTimeout: true}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if !isRetryableAPIError(testCase.err) {
				t.Fatalf("error %v must be retryable", testCase.err)
			}
		})
	}
}

func TestSubmissionErrorPreservesCauseAndRetryability(t *testing.T) {
	cause := errors.New("cloud build unavailable")
	err := &submissionError{err: cause, retryable: true}
	if err.Error() != cause.Error() || !errors.Is(err, cause) || !err.Retryable() {
		t.Fatalf("submission error=%v retryable=%t", err, err.Retryable())
	}
}
