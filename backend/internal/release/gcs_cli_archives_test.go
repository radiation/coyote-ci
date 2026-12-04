package release

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"cloud.google.com/go/storage"
	"google.golang.org/api/option"
)

func TestPublicCLIArchivePathPreflight(t *testing.T) {
	manifest := Manifest{CLIArtifacts: map[string]CLIArtifact{}}
	for _, platform := range CoyoteCLIPlatforms {
		manifest.CLIArtifacts[platform] = CLIArtifact{Filename: coyoteCLIFilename(platform)}
	}
	store := &GCSStore{}
	for _, version := range []string{"", "../1.0.0", "1.0.0/cli", "1.0.0%2fother"} {
		manifest.Release = version
		if err := store.PublishCLIArchives(t.Context(), &manifest, nil); err == nil {
			t.Fatalf("accepted version %q", version)
		}
	}
	manifest.Release = "0.0.35"
	for _, filename := range []string{"../coyote_windows_arm64.zip", "coyote_windows_amd64.zip", "other.zip", ""} {
		manifest.CLIArtifacts["windows-arm64"] = CLIArtifact{Filename: filename}
		if err := store.PublishCLIArchives(t.Context(), &manifest, nil); err == nil {
			t.Fatalf("accepted filename %q", filename)
		}
	}
}

func TestPublicCLIArchiveReconciliation(t *testing.T) {
	contents := bytes.Repeat([]byte("archive"), maxReleaseDocumentBytes/7+1)
	filename := filepath.Join(t.TempDir(), "staged")
	if err := os.WriteFile(filename, contents, 0600); err != nil {
		t.Fatal(err)
	}
	archive := CLIArtifact{Size: int64(len(contents)), SHA256: fmt.Sprintf("%x", sha256.Sum256(contents))}
	stored := contents
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.Method {
		case http.MethodPost:
			if req.URL.Query().Get("ifGenerationMatch") != "0" {
				t.Error("missing create-only precondition")
			}
			w.WriteHeader(http.StatusPreconditionFailed)
		case http.MethodGet:
			if stored == nil {
				http.NotFound(w, req)
				return
			}
			w.Header().Set("Content-Length", fmt.Sprint(len(stored)))
			_, _ = io.Copy(w, bytes.NewReader(stored))
		default:
			t.Errorf("unexpected %s", req.Method)
			w.WriteHeader(405)
		}
	}))
	defer server.Close()
	t.Setenv("STORAGE_EMULATOR_HOST", server.URL)
	client, err := storage.NewClient(t.Context(), option.WithoutAuthentication())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	store, err := NewGCSStore(client, "gs://bucket/prefix%20one")
	if err != nil {
		t.Fatal(err)
	}
	manifest := Manifest{Release: "0.0.35", CLIArtifacts: map[string]CLIArtifact{}}
	staged := map[string]CoyoteArtifact{}
	for _, platform := range CoyoteCLIPlatforms {
		entry := archive
		entry.Filename = coyoteCLIFilename(platform)
		manifest.CLIArtifacts[platform] = entry
		staged["cli-"+platform] = CoyoteArtifact{Path: filename}
	}
	if publishErr := store.PublishCLIArchives(t.Context(), &manifest, staged); publishErr != nil {
		t.Fatal(publishErr)
	}
	for _, entry := range manifest.CLIArtifacts {
		if entry.URL != "https://storage.googleapis.com/bucket/prefix%20one/releases/0.0.35/cli/"+entry.Filename {
			t.Fatal(entry.URL)
		}
	}
	for _, existing := range [][]byte{contents[1:], nil} {
		stored = existing
		if publishErr := store.PublishCLIArchives(t.Context(), &manifest, staged); publishErr == nil {
			t.Fatal("accepted unverifiable object")
		}
	}
	if writeErr := os.WriteFile(filename, []byte("changed"), 0600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if publishErr := store.PublishCLIArchives(t.Context(), &manifest, staged); publishErr == nil || publishErr.Error() != "publish CLI archive prefix one/releases/0.0.35/cli/coyote_darwin_amd64.tar.gz: staged CLI archive changed after verification" {
		t.Fatalf("changed staging: %v", publishErr)
	}
	delete(staged, "cli-darwin-amd64")
	if publishErr := store.PublishCLIArchives(t.Context(), &manifest, staged); publishErr == nil {
		t.Fatal("accepted missing staged file")
	}
}
