package projects

import (
	"crypto/sha256"
	"hash"
	"io"
)

type artifactUploadStream struct {
	source   io.Reader
	checksum hash.Hash
	size     int64
	failure  error
	finished bool
}

func newArtifactUploadStream(source io.Reader) *artifactUploadStream {
	return &artifactUploadStream{source: source, checksum: sha256.New()}
}

func (stream *artifactUploadStream) Read(p []byte) (int, error) {
	if stream.failure != nil {
		return 0, stream.failure
	}
	if stream.finished {
		return 0, io.EOF
	}

	// Probe one byte past the limit. Oversized input returns an error to the
	// backend so it cannot publish a truncated object as a successful write.
	remaining := MaxArtifactBytes - stream.size
	if int64(len(p)) > remaining {
		p = p[:remaining+1]
	}
	n, err := stream.source.Read(p)
	if int64(n) > remaining {
		stream.failure = ErrArtifactSize
		return 0, stream.failure
	}
	stream.size += int64(n)
	_, _ = stream.checksum.Write(p[:n])
	if err == io.EOF {
		stream.finished = true
	} else if err != nil {
		stream.failure = err
	}
	return n, err
}
