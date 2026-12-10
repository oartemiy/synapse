package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"

	"github.com/oartemiy/synapse/internal/config"
)

func TestS3BlobStore(t *testing.T) {
	if os.Getenv("SYNAPSE_TEST_S3") != "1" {
		t.Skip("set SYNAPSE_TEST_S3=1 with an S3 backend named s3")
	}
	configs, err := config.LoadS3Storages()
	if err != nil {
		t.Fatal(err)
	}
	cfg, ok := configs["s3"]
	if !ok {
		t.Fatal("missing S3 backend named s3")
	}
	store, err := NewS3(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	var entropy [16]byte
	rand.Read(entropy[:])
	scope := hex.EncodeToString(entropy[:]) + "/"
	live := scope + strings.Repeat("a", 32)
	empty := scope + strings.Repeat("b", 32)
	failed := scope + strings.Repeat("c", 32)
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		for _, key := range []string{live, empty, failed} {
			if err := store.Delete(cleanup, key); err != nil {
				t.Error(err)
			}
		}
	})

	want := bytes.Repeat([]byte("field notes\n"), s3PartSize/6)
	if err := store.Put(ctx, live, bytes.NewReader(want)); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(ctx, live, strings.NewReader("different content")); minio.ToErrorResponse(err).Code != "PreconditionFailed" {
		t.Fatalf("existing object must reject a second write: %v", err)
	}
	assertObject := func(key string, expected []byte) {
		t.Helper()
		body, size, err := store.Open(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = body.Close() }()
		actual, err := io.ReadAll(body)
		if err != nil || size != int64(len(expected)) || !bytes.Equal(actual, expected) {
			t.Fatalf("unexpected object size or content, size=%d err=%v", size, err)
		}
	}
	assertObject(live, want)
	if err := store.Put(ctx, empty, bytes.NewReader(nil)); err != nil {
		t.Fatal(err)
	}
	assertObject(empty, nil)

	broken := errors.New("request stream interrupted")
	input := io.MultiReader(bytes.NewReader(want[:s3PartSize]), errorReader{broken})
	if err := store.Put(ctx, failed, input); !errors.Is(err, broken) {
		t.Fatalf("stream error was lost: %v", err)
	}
	var findings []Finding
	if err := store.Check(ctx, []string{live, failed}, false, func(f Finding) { findings = append(findings, f) }); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(findings, Finding{Kind: "unreferenced", Key: empty}) ||
		!slices.Contains(findings, Finding{Kind: "missing", Key: failed}) {
		t.Fatalf("unexpected reconciliation findings: %v", findings)
	}
	if err := store.Delete(ctx, empty); err != nil {
		t.Fatal(err)
	}
	if body, _, err := store.Open(ctx, empty); err == nil {
		_ = body.Close()
		t.Fatal("deleted object could still be opened")
	}
}

type errorReader struct{ err error }

func (r errorReader) Read([]byte) (int, error) {
	return 0, r.err
}
