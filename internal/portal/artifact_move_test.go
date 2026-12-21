package portal_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/identity"
	"github.com/oartemiy/synapse/internal/projects"
	"github.com/oartemiy/synapse/internal/storage"
)

func TestArtifactMove(t *testing.T) {
	f := newArtifactFixture(t)
	owner, ownerBrowser := f.account(t, "move_owner")
	editor, editorBrowser := f.account(t, "move_editor")
	viewer, viewerBrowser := f.account(t, "move_viewer")
	project, page := f.project(t, owner, "Move experiment", map[identity.User]acl.ProjectRole{editor: acl.Editor, viewer: acl.Viewer})
	other, _ := f.project(t, owner, "Separate project", nil)
	source := f.connect(t, project.ID, "local", "hot", true)
	target := f.connect(t, project.ID, "second", "cold", false)
	foreign := f.connect(t, other.ID, "second", "cold", false)
	key := identity.RandomToken()[:32]
	api := "/api/projects/" + project.ID
	const payload = "original data"
	upload := uploadRequest(t, ownerBrowser, api+"/artifacts", key, "data.csv", payload, "", false)
	status(t, upload, http.StatusCreated)
	original := decode[artifactResponse](t, upload)
	attachments := api + "/pages/" + page.ID + "/attachments"
	status(t, ownerBrowser.request(http.MethodPut, attachments+"/"+original.ID, "", "", pageWriteHeaders(ownerBrowser, "")), http.StatusNoContent)

	movePath := api + "/artifacts/" + original.ID + "/storage"
	move := func(b *browser, destination string, want int) *httptest.ResponseRecorder {
		t.Helper()
		res := b.request(http.MethodPut, movePath, "application/json",
			fmt.Sprintf(`{"storage_id":%q}`, destination), pageWriteHeaders(b, ""))
		status(t, res, want)
		return res
	}
	status(t, newBrowser(f.handler).request(http.MethodPut, movePath, "application/json", "{}", nil), http.StatusUnauthorized)
	status(t, editorBrowser.request(http.MethodPut, movePath, "application/json", "{}", nil), http.StatusForbidden)
	move(viewerBrowser, target.ID, http.StatusForbidden)
	move(editorBrowser, foreign.ID, http.StatusNotFound)
	move(editorBrowser, "", http.StatusBadRequest)
	retrievable := func(location string) {
		t.Helper()
		res := viewerBrowser.request(http.MethodGet, original.DownloadURL, "", "", nil)
		status(t, res, http.StatusOK)
		if res.Body.String() != payload {
			t.Fatal("download bytes changed")
		}
		res = viewerBrowser.request(http.MethodGet, attachments, "", "", nil)
		status(t, res, http.StatusOK)
		list := decode[projects.ArtifactList](t, res)
		if len(list.Items) != 1 || list.Items[0].ID != original.ID || list.Items[0].StorageID != location {
			t.Fatalf("unexpected attachment: %+v", list.Items)
		}
	}

	ctx := t.Context()
	record, err := f.repo.FindUpload(ctx, project.ID, owner.ID, key)
	if err != nil {
		t.Fatal(err)
	}
	sourceFile := filepath.Join(f.root, record.ObjectKey)
	if err := os.WriteFile(sourceFile, []byte("corrupted abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	move(editorBrowser, target.ID, http.StatusServiceUnavailable)
	if err := f.other.Check(ctx, nil, false, func(finding storage.Finding) {
		t.Errorf("integrity failure left a candidate: %+v", finding)
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sourceFile, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	retrievable(source.ID)

	got := decode[artifactResponse](t, move(editorBrowser, target.ID, http.StatusOK))
	if got.ID != original.ID || got.DownloadURL != original.DownloadURL || got.StorageID != target.ID ||
		got.Filename != original.Filename || got.SizeBytes != original.SizeBytes || !got.CreatedAt.Equal(original.CreatedAt) {
		t.Fatalf("move changed the artifact identity or metadata: %+v", got)
	}
	retrievable(target.ID)
	if _, err := os.Stat(sourceFile); err != nil {
		t.Fatal("a previously admitted download needs the original object:", err)
	}
	move(editorBrowser, target.ID, http.StatusOK)
	move(ownerBrowser, source.ID, http.StatusOK)
	retrievable(source.ID)
}

func TestArtifactMoveConcurrentPublication(t *testing.T) {
	f := newArtifactFixture(t)
	owner, _ := f.account(t, "parallel_owner")
	editor, _ := f.account(t, "parallel_editor")
	project, _ := f.project(t, owner, "Concurrent moves", map[identity.User]acl.ProjectRole{editor: acl.Editor})
	f.connect(t, project.ID, "local", "hot", true)
	target := f.connect(t, project.ID, "second", "hot", false)
	key := identity.RandomToken()[:32]
	artifact, _, err := f.service.UploadArtifact(t.Context(), owner.Principal(), project.ID, projects.ArtifactUpload{
		Filename: "data.bin", Key: key, Content: strings.NewReader("scientific data"),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	destination := blockedStore{BlobStore: f.other, saved: make(chan struct{}, 3), release: make(chan struct{})}
	transferService := projects.NewWithStorage(f.repo, map[string]projects.BlobStore{"local": f.local, "second": destination})
	type moveResult struct {
		file projects.Artifact
		err  error
	}
	startMove := func(actor acl.Principal) <-chan moveResult {
		finished := make(chan moveResult, 1)
		go func() {
			file, err := transferService.MoveArtifact(ctx, actor, project.ID, artifact.ID, target.ID)
			finished <- moveResult{file, err}
		}()
		select {
		case <-destination.saved:
			return finished
		case result := <-finished:
			t.Fatalf("move ended before staging: %v", result.err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		return finished
	}

	revoked := startMove(editor.Principal())
	first := startMove(owner.Principal())
	second := startMove(owner.Principal())
	if err := f.service.RevokeMembership(ctx, owner.Principal(), project.ID, editor.ID); err != nil {
		t.Fatal(err)
	}
	name, description := "New label", "Updated during transfer"
	if _, err := f.service.UpdateArtifact(ctx, owner.Principal(), project.ID, artifact.ID, projects.ArtifactPatch{
		DisplayName: &name, Description: &description,
	}); err != nil {
		t.Fatal(err)
	}
	close(destination.release)
	if err := (<-revoked).err; !errors.Is(err, projects.ErrNotFound) {
		t.Fatalf("move by a revoked editor: %v", err)
	}
	winner, loser := <-first, <-second
	if winner.err != nil {
		winner, loser = loser, winner
	}
	if winner.err != nil || !errors.Is(loser.err, projects.ErrMoveConflict) {
		t.Fatalf("expected one move and one conflict: %v, %v", winner.err, loser.err)
	}
	if winner.file.DisplayName != name || winner.file.Description != description || winner.file.StorageID != target.ID {
		t.Fatalf("move returned stale metadata: %+v", winner.file)
	}
	current, err := f.repo.FindUpload(ctx, project.ID, owner.ID, key)
	if err != nil || current.StorageID != target.ID {
		t.Fatalf("could not read moved record: %+v, %v", current, err)
	}
	if err := f.other.Check(ctx, []string{current.ObjectKey}, false, func(finding storage.Finding) {
		t.Errorf("unexpected destination object: %+v", finding)
	}); err != nil {
		t.Fatal(err)
	}
}

func TestNewVersionSupersedesInFlightMove(t *testing.T) {
	f := newArtifactFixture(t)
	owner, _ := f.account(t, "version_move_owner")
	project, _ := f.project(t, owner, "Concurrent move and version", nil)
	local := f.connect(t, project.ID, "local", "hot", true)
	target := f.connect(t, project.ID, "second", "hot", false)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	upload := func(content string) projects.ArtifactUpload {
		return projects.ArtifactUpload{
			Filename: "data.bin", Key: identity.RandomToken()[:32], Content: strings.NewReader(content),
		}
	}
	first, _, err := f.service.UploadArtifact(ctx, owner.Principal(), project.ID, upload("original data"))
	if err != nil {
		t.Fatal(err)
	}

	destination := blockedStore{BlobStore: f.other, saved: make(chan struct{}, 1), release: make(chan struct{})}
	transfer := projects.NewWithStorage(f.repo, map[string]projects.BlobStore{"local": f.local, "second": destination})
	finished := make(chan error, 1)
	go func() {
		_, err := transfer.MoveArtifact(ctx, owner.Principal(), project.ID, first.ID, target.ID)
		finished <- err
	}()
	select {
	case <-destination.saved:
	case err := <-finished:
		t.Fatalf("move ended before copying the object: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	second, _, err := f.service.AppendArtifactVersion(ctx, owner.Principal(), project.ID, first.ID, upload("updated data"))
	if err != nil {
		t.Fatal(err)
	}
	close(destination.release)
	if err := <-finished; !errors.Is(err, projects.ErrMoveConflict) {
		t.Fatalf("move should conflict with the new current version: %v", err)
	}

	history, err := f.service.ListArtifactVersions(ctx, owner.Principal(), project.ID, first.ID, "", "")
	if err != nil || len(history.Items) != 2 || history.Current.VersionID != second.VersionID ||
		history.Items[0].StorageID != local.ID || history.Items[1].StorageID != local.ID {
		t.Fatalf("move changed the version history: %+v, %v", history, err)
	}
	if err := f.other.Check(ctx, nil, false, func(finding storage.Finding) {
		t.Errorf("conflicting move left a candidate: %+v", finding)
	}); err != nil {
		t.Fatal(err)
	}
}
