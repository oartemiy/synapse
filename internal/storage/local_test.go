package storage

import (
	"context"

	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLocalObjectDurabilityAndReconciliation(t *testing.T) {
	directory := t.TempDir()
	store := NewLocal(directory)
	ctx := t.Context()
	project := "11111111111111111111111111111111/"
	live := project + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	orphan := project + "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	missing := project + "cccccccccccccccccccccccccccccccc"
	staged := project + "dddddddddddddddddddddddddddddddd.part"
	ignored := project + "readme"
	for _, key := range []string{live, orphan} {
		if err := store.Put(ctx, key, strings.NewReader("original")); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Put(ctx, live, strings.NewReader("replacement")); !errors.Is(err, os.ErrExist) {
		t.Fatalf("immutable object was overwritten: %v", err)
	}
	for _, key := range []string{staged, ignored} {
		if err := os.WriteFile(filepath.Join(directory, key), []byte("staged"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var findings []Finding
	report := func(f Finding) { findings = append(findings, f) }
	for _, apply := range []bool{false, true} {
		findings = nil
		if err := store.Check(ctx, []string{live, missing}, apply, report); err != nil {
			t.Fatal(err)
		}
		want := []Finding{{Kind: "unreferenced", Key: orphan}, {Kind: "staged", Key: staged}, {Kind: "missing", Key: missing}}
		if !reflect.DeepEqual(findings, want) {
			t.Fatalf("apply %t findings %v, want %v", apply, findings, want)
		}
	}
	for _, key := range []string{orphan, staged} {
		if _, err := os.Stat(filepath.Join(directory, key)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("candidate not cleaned: %v", err)
		}
	}
	if _, err := os.Stat(filepath.Join(directory, ignored)); err != nil {
		t.Fatal(err)
	}
	content, size, err := NewLocal(directory).Open(ctx, live)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = content.Close() }()
	if data, err := io.ReadAll(content); err != nil || string(data) != "original" || size != 8 {
		t.Fatalf("reopened object was changed: %q size %d (%v)", data, size, err)
	}
}

func TestLocalCheckCancellationBeforeCleanup(t *testing.T) {
	dir := t.TempDir()
	store := NewLocal(dir)
	key := strings.Repeat("a", 32) + "/" + strings.Repeat("b", 32)
	if err := store.Put(t.Context(), key, strings.NewReader("survives interruption")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err := store.Check(ctx, nil, true, func(Finding) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, key)); err != nil {
		t.Fatalf("cleanup started before inventory completed: %v", err)
	}
}
