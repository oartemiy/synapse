package projects

import (
	"context"
	"io"
)

type PublishedFile struct {
	VersionID     string
	VersionNumber int64
	Filename      string
	SizeBytes     int64
}

type PublishedFileLocation struct {
	PublishedFile
	BackendKey string
	ObjectKey  string
}

type PublishedPage struct {
	PageSummary
	Content string
	Files   []PublishedFile
}

// Each caller applies its own limits and checks its own grant.
func validSnapshotSelection(pageID string, revision int64, versions []string) bool {
	if !compactID.MatchString(pageID) || revision < 1 {
		return false
	}
	seen := make(map[string]bool, len(versions))
	for _, id := range versions {
		if !compactID.MatchString(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

// The repository has already authorized this exact version and closed the read transaction.
func (s *Service) openSnapshotFile(ctx context.Context, location PublishedFileLocation) (PublishedFile, io.ReadCloser, error) {
	body, err := s.openArtifactContent(ctx, location.BackendKey, location.ObjectKey, location.SizeBytes)
	if err != nil {
		return PublishedFile{}, nil, err
	}
	return location.PublishedFile, body, nil
}
