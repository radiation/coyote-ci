package release

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"

	"cloud.google.com/go/storage"
)

var _ CLIArchivePublisher = (*GCSStore)(nil)

func (s *GCSStore) PublishCLIArchives(ctx context.Context, manifest *Manifest, staged map[string]CoyoteArtifact) error {
	if err := ValidateExactSemanticVersion(manifest.Release); err != nil {
		return err
	}
	for _, platform := range CoyoteCLIPlatforms {
		archive := manifest.CLIArtifacts[platform]
		if archive.Filename != coyoteCLIFilename(platform) {
			return fmt.Errorf("invalid CLI archive filename for %s: %q", platform, archive.Filename)
		}
	}
	for _, platform := range CoyoteCLIPlatforms {
		archive := manifest.CLIArtifacts[platform]
		name := s.objectName(path.Join("releases", manifest.Release, "cli", archive.Filename))
		object := s.archiveBucket.Object(name)
		if err := publishCLIArchive(ctx, object, staged["cli-"+platform].Path, archive); err != nil {
			return fmt.Errorf("publish CLI archive %s: %w", name, err)
		}
		location := url.URL{Scheme: "https", Host: "storage.googleapis.com", Path: "/" + s.archiveBucket.BucketName() + "/" + name}
		archive.URL = location.String()
		manifest.CLIArtifacts[platform] = archive
	}
	return nil
}

func publishCLIArchive(ctx context.Context, object *storage.ObjectHandle, filename string, archive CLIArtifact) error {
	file, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	uploadCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	writer := object.If(storage.Conditions{DoesNotExist: true}).NewWriter(uploadCtx)
	writer.ContentType = "application/octet-stream"
	writer.ChunkSize = 1024 * 1024
	uploadHash := sha256.New()
	uploadSize, writeErr := io.Copy(writer, io.TeeReader(file, uploadHash))
	if writeErr == nil && (uploadSize != archive.Size || hex.EncodeToString(uploadHash.Sum(nil)) != archive.SHA256) {
		cancel()
		_ = writer.Close()
		return errors.New("staged CLI archive changed after verification")
	}
	if writeErr != nil {
		cancel()
	}
	createErr := errors.Join(writeErr, writer.Close())
	reader, readErr := object.NewReader(ctx)
	if readErr != nil {
		return errors.Join(createErr, readErr)
	}
	hash := sha256.New()
	size, verifyErr := io.Copy(hash, reader)
	if verifyCloseErr := errors.Join(verifyErr, reader.Close()); verifyCloseErr != nil {
		return errors.Join(createErr, verifyCloseErr)
	}
	if size != archive.Size || hex.EncodeToString(hash.Sum(nil)) != archive.SHA256 {
		return fmt.Errorf("stored archive differs from verified build artifact (expected %d bytes, SHA-256 %s)", archive.Size, archive.SHA256)
	}
	return nil
}
