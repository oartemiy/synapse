package portal

import (
	"strings"
	"testing"
)

func TestGuestMarkdown(t *testing.T) {
	rendered, err := renderMarkdown(guestMarkdown, "[**text**](/private \"secret\") ![alt](https://private.example/a) <https://private.example/autolink> <a@private.example> [more](../private) <script>alert(1)</script>")
	if err != nil {
		t.Fatal(err)
	}
	html := string(rendered)
	for _, bad := range []string{"href", "private", "secret", "<img", "<script"} {
		if strings.Contains(html, bad) {
			t.Fatal("unsafe guest Markdown")
		}
	}
	if !strings.Contains(html, "<strong>text</strong>") || !strings.Contains(html, "alt") {
		t.Fatal("labels lost")
	}
}
