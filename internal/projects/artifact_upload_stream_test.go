package projects

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func TestArtifactUploadStreamRejectsOversizeWithoutEOF(t *testing.T) {
	stream := newArtifactUploadStream(strings.NewReader("ab"))
	stream.size = MaxArtifactBytes - 1

	if _, err := io.Copy(io.Discard, stream); !errors.Is(err, ErrArtifactSize) {
		t.Fatalf("backend read returned %v, want size error", err)
	}
	if stream.finished {
		t.Fatal("oversized upload reached a successful end of stream")
	}
}

func TestArtifactUploadStreamAcceptsExactLimit(t *testing.T) {
	stream := newArtifactUploadStream(strings.NewReader("a"))
	stream.size = MaxArtifactBytes - 1

	if _, err := io.Copy(io.Discard, stream); err != nil {
		t.Fatal(err)
	}
	if !stream.finished || stream.size != MaxArtifactBytes {
		t.Fatalf("exact limit did not reach EOF: finished=%t size=%d", stream.finished, stream.size)
	}
}
