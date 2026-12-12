package portal

import (
	"strings"
	"testing"
)

func TestRenderPageMarkdown(t *testing.T) {
	source := "## Protocol\n\n- **One**\n- *Two*\n\n" +
		"```python\nprint(\"trial\")\n```\n\n" +
		"[Результаты](/projects/project-id/pages/page-id)\n\n" +
		"[GitLab](https://gitlab.com/group/project?one=1&two=2)\n\n" +
		"<http://example.org/notebook>\n\n" +
		"[Previous section](#protocol)"
	rendered, err := renderPageMarkdown(source)
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{
		"<h2>Protocol</h2>", "<ul>", "<li><strong>One</strong></li>", "<li><em>Two</em></li>",
		`<pre><code class="language-python">`, `<a href="/projects/project-id/pages/page-id">Результаты</a>`,
		`<a href="https://gitlab.com/group/project?one=1&amp;two=2">GitLab</a>`,
		`<a href="http://example.org/notebook">http://example.org/notebook</a>`, `<a href="#protocol">Previous section</a>`,
	} {
		if !strings.Contains(string(rendered), fragment) {
			t.Errorf("missing %q in %s", fragment, rendered)
		}
	}
}

func TestRenderPageMarkdownRejectsActiveContent(t *testing.T) {
	source := "<script>sideEffect()</script>\n\n" +
		"<img src=\"/image\" onerror=\"sideEffect()\">\n\n" +
		"[**label retained**](javascript:void%280%29)\n\n" +
		"[encoded scheme][link]\n\n[link]: javascript&colon;void%280%29\n\n" +
		"[unsupported scheme](data:text/plain,example)\n\n" +
		"[external without scheme](//example.org)\n\n" +
		"<ftp://example.org/path>\n\n<reader@example.org>\n\n" +
		"![image description](https://example.org/image.png)"
	rendered, err := renderPageMarkdown(source)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"<script", "<img", "onerror=", "sideEffect()", "href="} {
		if strings.Contains(string(rendered), forbidden) {
			t.Errorf("unexpected %q in %s", forbidden, rendered)
		}
	}
	for _, label := range []string{"<strong>label retained</strong>", "encoded scheme", "image description"} {
		if !strings.Contains(string(rendered), label) {
			t.Errorf("label %q was lost in %s", label, rendered)
		}
	}
}
