package portal_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/identity"
	"github.com/oartemiy/synapse/internal/projects"
	projectpostgres "github.com/oartemiy/synapse/internal/projects/postgres"
)

func TestCommentTransactions(t *testing.T) {
	f := newArtifactFixture(t)
	owner, _ := f.account(t, "notes_owner")
	editor, _ := f.account(t, "notes_editor")
	cfg := f.pool.Config()
	name := "notes_" + cfg.ConnConfig.RuntimeParams["search_path"]
	cfg.ConnConfig.RuntimeParams["application_name"] = name
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	waiter := f.withStore(projectpostgres.NewRepository(pool), f.local)

	for _, test := range []struct {
		action string
		want   error
	}{
		{"deny", projects.ErrNotFound}, {"demote", projects.ErrForbidden}, {"revoke", projects.ErrNotFound},
		{"delete", projects.ErrNotFound}, {"version", projects.ErrMaterialChanged}, {"revision", projects.ErrMaterialChanged}, {"duplicate", nil},
	} {
		for _, saveFirst := range []bool{true, false} {
			order := "change-first"
			if saveFirst {
				order = "comment-first"
			}
			t.Run(test.action+"/"+order, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				p, page := f.project(t, owner, "Concurrency", map[identity.User]acl.ProjectRole{editor: acl.Editor})
				f.connect(t, p.ID, "local", "hot", true)
				upload := func() projects.ArtifactUpload {
					return projects.ArtifactUpload{Key: identity.RandomToken()[:32], Filename: "data", Content: strings.NewReader("sample")}
				}
				actor := owner.Principal()
				file, _, err := f.service.UploadArtifact(ctx, actor, p.ID, upload())
				if err != nil {
					t.Fatal(err)
				}
				target := projects.CommentTarget{ProjectID: p.ID, ArtifactID: file.ID}
				draft := projects.CommentDraft{Text: "note", VersionNumber: 1}
				if test.action == "revision" || test.action == "revoke" {
					target = projects.CommentTarget{ProjectID: p.ID, PageID: page.ID}
					draft = projects.CommentDraft{Text: "note", Revision: 1}
				}
				key := identity.RandomToken()[:32]
				save := func(s *projects.Service) error {
					_, _, err := s.CreateComment(ctx, editor.Principal(), target, key, draft)
					return err
				}
				change := func(s *projects.Service) error {
					switch test.action {
					case "deny":
						return s.SetArtifactPermission(ctx, actor, p.ID, file.ID, editor.ID, acl.Deny)
					case "demote":
						return s.UpdateMemberRole(ctx, actor, p.ID, editor.ID, acl.Viewer)
					case "revoke":
						return s.RevokeMembership(ctx, actor, p.ID, editor.ID)
					case "delete":
						return s.DeleteArtifact(ctx, actor, p.ID, file.ID)
					case "version":
						_, _, err := s.AppendArtifactVersion(ctx, actor, p.ID, file.ID, upload())
						return err
					case "revision":
						return s.UpdatePage(ctx, actor, p.ID, page.ID, projects.PageDraft{Title: "Modified"}, &projects.PageVersion{PageID: page.ID, Revision: 1})
					default:
						return save(s)
					}
				}
				first, second, want := change, save, test.want
				if saveFirst {
					first, second, want = save, change, nil
				}
				held := heldProjectTransaction{Repository: f.repo, ready: make(chan error, 1), release: make(chan struct{})}
				a, b := make(chan error, 1), make(chan error, 1)
				go func() { a <- first(f.withStore(held, f.local)) }()
				select {
				case err := <-held.ready:
					if err != nil {
						t.Fatal(err)
					}
				case err := <-a:
					t.Fatalf("lock not acquired: %v", err)
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				go func() { b <- second(waiter) }()
				waitForProjectLock(ctx, t, f.pool, name, b)
				close(held.release)
				if err := <-a; err != nil {
					t.Fatal(err)
				}
				if err := <-b; !errors.Is(err, want) {
					t.Fatalf("second operation: %v, want %v", err, want)
				}
				var count int
				if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM comments WHERE project_id=$1", p.ID).Scan(&count); err != nil {
					t.Fatal(err)
				}
				if (want == nil && count != 1) || (want != nil && count != 0) {
					t.Fatalf("got %d comments", count)
				}
			})
		}
	}
}

func TestCommentCommitOutcome(t *testing.T) {
	f := newArtifactFixture(t)
	ctx := t.Context()
	owner, _ := f.account(t, "uncertain_owner")
	p, pg := f.project(t, owner, "Retry", nil)
	target := projects.CommentTarget{ProjectID: p.ID, PageID: pg.ID}
	key := identity.RandomToken()[:32]
	draft := projects.CommentDraft{Text: "retry", Revision: 1}
	save := func(repo projects.Repository) (projects.Comment, bool, error) {
		return projects.NewWithRepository(repo).CreateComment(ctx, owner.Principal(), target, key, draft)
	}
	// Fail at commit, after INSERT ... RETURNING has already succeeded.
	if _, err := f.pool.Exec(ctx, `CREATE FUNCTION fail_commit() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN RAISE EXCEPTION 'forced rollback'; END $$;
 CREATE CONSTRAINT TRIGGER fail_comment AFTER INSERT ON comments DEFERRABLE INITIALLY DEFERRED
 FOR EACH ROW EXECUTE FUNCTION fail_commit()`); err != nil {
		t.Fatal(err)
	}
	if item, created, err := save(f.repo); err == nil || created || item.ID != "" {
		t.Fatal("reported failed commit as success")
	}
	if _, err := f.pool.Exec(ctx, "DROP TRIGGER fail_comment ON comments"); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM comments").Scan(&count); err != nil || count != 0 {
		t.Fatalf("rollback: %d, %v", count, err)
	}
	if _, _, err := save(uncertainArtifactCommit{f.repo}); err == nil {
		t.Fatal("missing simulated connection loss")
	}
	if item, created, err := save(f.repo); err != nil || created || item.ID == "" {
		t.Fatalf("replay: %v %v", created, err)
	}
}
