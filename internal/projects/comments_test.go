package projects

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestNormalizeComment(t *testing.T) {
	for _, s := range []string{"", "\t\n\u00a0", "\u200b\u200d", "\xff", "x\x00", "\vx", strings.Repeat("🙂", 4001)} {
		if _, err := normalizeComment(s); !errors.Is(err, ErrInvalid) {
			t.Error("accepted invalid comment")
		}
	}
	for _, tc := range []struct{ input, want string }{
		{" α\r\nβ\r🙂\tγ ", "α\nβ\n🙂\tγ"},
		{strings.Repeat("🙂", 4000), strings.Repeat("🙂", 4000)},
	} {
		if got, err := normalizeComment(tc.input); err != nil || got != tc.want {
			t.Error("lost valid comment")
		}
	}
}

type savedComment struct {
	target  CommentTarget
	comment Comment
}

func (s savedComment) FindCommentRequest(context.Context, string, string) (CommentTarget, Comment, error) {
	return s.target, s.comment, nil
}

func (s savedComment) InsertComment(context.Context, CommentTarget, string, string, CommentDraft) (Comment, error) {
	return Comment{}, errors.New("unexpected insert on replay")
}

func TestCommentReplayAfterNewRevision(t *testing.T) {
	original := savedComment{target: CommentTarget{PageID: "page"}, comment: Comment{ID: "original", CommentDraft: CommentDraft{Revision: 1, Text: "first\nsecond"}}}
	req := commentRequest{target: original.target, key: strings.Repeat("a", 32), draft: CommentDraft{Revision: 1, Text: " first\r\nsecond "}}
	if err := req.validate(); err != nil {
		t.Fatal(err)
	}
	got, created, err := req.save(t.Context(), original, 2, 0)
	if err != nil || created || got.ID != original.comment.ID {
		t.Fatalf("replay = %q, %t, %v", got.ID, created, err)
	}
	req.draft.Text = "changed"
	if _, _, err := req.save(t.Context(), original, 2, 0); !errors.Is(err, ErrCommentKey) {
		t.Fatalf("conflicting replay = %v", err)
	}
}
