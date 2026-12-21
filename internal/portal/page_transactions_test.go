package portal_test

import (
	"context"
	"errors"
	"testing"
	"time"

	identitypostgres "github.com/oartemiy/synapse/internal/identity/postgres"
	"github.com/oartemiy/synapse/internal/projects"
	projectpostgres "github.com/oartemiy/synapse/internal/projects/postgres"
)

func TestPageSaveAndRevocation(t *testing.T) {
	pool := testPool(t)
	repo := projectpostgres.NewRepository(pool)
	service := projects.NewWithRepository(repo)
	identities := identitypostgres.NewService(pool, time.Hour)
	owner, err := identities.Register(t.Context(), "owner", password)
	if err != nil {
		t.Fatal(err)
	}
	editor, err := identities.Register(t.Context(), "editor", password)
	if err != nil {
		t.Fatal(err)
	}

	check := projectLockCheck(t, pool, repo, projects.NewWithRepository)

	for _, tt := range []struct {
		name         string
		saveFirst    bool
		wantSecond   error
		wantContent  string
		wantRevision int64
	}{
		{"revoke before save", false, projects.ErrNotFound, "Original text", 1},
		{"save before revoke", true, nil, "Saved text", 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			project, err := service.Create(ctx, owner.Principal(), "Concurrent edits")
			if err != nil {
				t.Fatal(err)
			}
			invitation, err := service.Invite(ctx, owner.Principal(), project.ID, editor.Username, "editor")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := service.AcceptInvitation(ctx, editor.Principal(), invitation.ID); err != nil {
				t.Fatal(err)
			}
			page, err := service.CreatePage(ctx, owner.Principal(), project.ID, projects.PageDraft{Title: "Notes", Content: "Original text"})
			if err != nil {
				t.Fatal(err)
			}

			save := func(s *projects.Service) error {
				return s.UpdatePage(ctx, editor.Principal(), project.ID, page.ID,
					projects.PageDraft{Title: page.Title, Content: "Saved text"},
					&projects.PageVersion{PageID: page.ID, Revision: page.Revision})
			}
			revoke := func(s *projects.Service) error {
				return s.RevokeMembership(ctx, owner.Principal(), project.ID, editor.ID)
			}
			first, second := revoke, save
			if tt.saveFirst {
				first, second = save, revoke
			}
			check(t, ctx, first, second, tt.wantSecond)
			result, err := service.GetPage(ctx, owner.Principal(), page.ID, project.ID)
			if err != nil || result.Content != tt.wantContent || result.Revision != tt.wantRevision {
				t.Fatalf("unexpected saved state: %+v, %v", result, err)
			}
			if _, err := service.GetPage(ctx, editor.Principal(), page.ID, project.ID); !errors.Is(err, projects.ErrNotFound) {
				t.Fatalf("revoked editor could still read: %v", err)
			}
		})
	}
}
