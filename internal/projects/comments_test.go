package projects

import (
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
