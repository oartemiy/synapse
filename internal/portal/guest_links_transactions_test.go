package portal_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/oartemiy/synapse/internal/projects"
)

func TestGuestTransactions(t *testing.T) {
	f := newArtifactFixture(t)
	owner, _ := f.account(t, "grant_locks")
	actor := owner.Principal()
	check := projectLockCheck(t, f.pool, f.repo, func(repo projects.Repository) *projects.Service { return f.withStore(repo, f.local) })
	for _, test := range []struct {
		name string
		want error
	}{
		{"page", projects.ErrPageConflict}, {"version", projects.ErrMaterialChanged}, {"delete", projects.ErrNotFound}, {"retry", projects.ErrGuestLinkExists},
	} {
		for _, issueFirst := range []bool{false, true} {
			order := "change-first"
			if issueFirst {
				order = "issue-first"
			}
			t.Run(test.name+"/"+order, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				p, m := f.project(t, owner, "Grant locks", nil)
				f.connect(t, p.ID, "local", "hot", true)
				upload := func() projects.ArtifactUpload {
					return projects.ArtifactUpload{Key: guestKey(), Filename: "sample", Content: strings.NewReader("sample")}
				}
				file, _, err := f.service.UploadArtifact(ctx, actor, p.ID, upload())
				if err != nil {
					t.Fatal(err)
				}
				if err := f.service.AttachArtifact(ctx, actor, p.ID, m.ID, file.ID); err != nil {
					t.Fatal(err)
				}
				key := guestKey()
				issue := func(s *projects.Service) error {
					_, err := s.IssueGuestLink(ctx, actor, p.ID, key, projects.GuestSelection{PageID: m.ID, Revision: 1, VersionIDs: []string{file.VersionID}, TTLDays: 7})
					return err
				}
				change := func(s *projects.Service) error {
					switch test.name {
					case "page":
						return s.UpdatePage(ctx, actor, p.ID, m.ID, projects.PageDraft{Title: "Changed"}, &projects.PageVersion{PageID: m.ID, Revision: 1})
					case "version":
						_, _, err := s.AppendArtifactVersion(ctx, actor, p.ID, file.ID, upload())
						return err
					case "delete":
						return s.DeleteArtifact(ctx, actor, p.ID, file.ID)
					default:
						return issue(s)
					}
				}
				first, second, want := change, issue, test.want
				if issueFirst && test.name != "retry" {
					first, second, want = issue, change, nil
				}
				check(t, ctx, first, second, want)
				history, err := f.service.GuestLinks(ctx, actor, p.ID, "")
				if err != nil {
					t.Fatal(err)
				}
				n := 0
				if issueFirst || test.name == "retry" {
					n = 1
				}
				if len(history.Items) != n {
					t.Fatal("incorrect grant count")
				}
				if n == 1 {
					g := history.Items[0]
					if g.Revision != 1 || g.Title != m.Title || len(g.Files) != 1 || g.Files[0].VersionNumber != 1 || g.Files[0].Deleted != (test.name == "delete") {
						t.Fatal("wrong captured selection")
					}
					revoke := func(s *projects.Service) error { return s.RevokeGuestLink(ctx, actor, p.ID, g.ID) }
					check(t, ctx, revoke, revoke, nil)
				}
			})
		}
	}
}

func TestGuestCommitOutcome(t *testing.T) {
	f := newArtifactFixture(t)
	ctx := t.Context()
	owner, _ := f.account(t, "grant_commit")
	p, m := f.project(t, owner, "Commit failure", nil)
	key := guestKey()
	save := func(repo projects.Repository) (projects.IssuedGuestLink, error) {
		return projects.NewWithRepository(repo).IssueGuestLink(ctx, owner.Principal(), p.ID, key, projects.GuestSelection{PageID: m.ID, Revision: 1, VersionIDs: []string{}, TTLDays: 1})
	}
	if _, err := f.pool.Exec(ctx, `CREATE FUNCTION fail_grant() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN RAISE EXCEPTION 'forced rollback'; END $$;
 CREATE CONSTRAINT TRIGGER reject_grant AFTER INSERT ON guest_links DEFERRABLE INITIALLY DEFERRED
 FOR EACH ROW EXECUTE FUNCTION fail_grant()`); err != nil {
		t.Fatal(err)
	}
	if issued, err := save(f.repo); err == nil || issued.Secret != "" || issued.ID != "" {
		t.Fatal("secret returned on failed commit")
	}
	if _, err := f.pool.Exec(ctx, "DROP TRIGGER reject_grant ON guest_links"); err != nil {
		t.Fatal(err)
	}
	if issued, err := save(uncertainArtifactCommit{f.repo}); err == nil || issued.Secret != "" || issued.ID != "" || errors.Is(err, projects.ErrGuestLinkExists) {
		t.Fatal("unexpected commit outcome")
	}
	issued, err := save(f.repo)
	if !errors.Is(err, projects.ErrGuestLinkExists) || issued.Secret != "" || issued.ID == "" {
		t.Fatal("lost response should recover only ID")
	}
	if err := f.service.RevokeGuestLink(ctx, owner.Principal(), p.ID, issued.ID); err != nil {
		t.Fatal(err)
	}
}

func TestGuestHistoryCursor(t *testing.T) {
	f := newArtifactFixture(t)
	owner, _ := f.account(t, "grant_cursor")
	p, m := f.project(t, owner, "History", nil)
	ctx := t.Context()
	for range projects.GuestHistorySize + 1 {
		if _, err := f.service.IssueGuestLink(ctx, owner.Principal(), p.ID, guestKey(), projects.GuestSelection{PageID: m.ID, Revision: 1, VersionIDs: []string{}, TTLDays: 1}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := f.service.GuestLinks(ctx, owner.Principal(), p.ID, "")
	if err != nil || len(first.Items) != projects.GuestHistorySize || first.NextBefore != first.Items[len(first.Items)-1].ID {
		t.Fatal("bad first window")
	}
	next, err := f.service.GuestLinks(ctx, owner.Principal(), p.ID, first.NextBefore)
	if err != nil || len(next.Items) != 1 || next.NextBefore != "" || next.Items[0].ID >= first.NextBefore {
		t.Fatal("bad next window")
	}
}
