package portal

import (
	"bytes"
	"html/template"
	"net/url"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Keep Goldmark's default renderer, which omits raw HTML.
var pageMarkdown = goldmark.New(goldmark.WithParserOptions(
	parser.WithASTTransformers(util.Prioritized(pageLinkPolicy{}, 100)),
))

func renderPageMarkdown(content string) (template.HTML, error) {
	var output bytes.Buffer
	if err := pageMarkdown.Convert([]byte(content), &output); err != nil {
		return "", err
	}
	return template.HTML(output.String()), nil //nolint:gosec // Goldmark omits raw HTML and the AST transformer enforces the link policy.
}

type pageLinkPolicy struct{}

func (pageLinkPolicy) Transform(document *ast.Document, reader text.Reader, _ parser.Context) {
	source := reader.Source()
	var unwrap []ast.Node
	// Collect descendants before their parents and leave the tree intact during the walk.
	_ = ast.Walk(document, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			return ast.WalkContinue, nil
		}
		switch link := node.(type) {
		case *ast.Link:
			if !allowedPageLink(util.URLEscape(link.Destination, true)) {
				unwrap = append(unwrap, link)
			}
		case *ast.AutoLink:
			if link.AutoLinkType == ast.AutoLinkEmail || !allowedPageLink(util.URLEscape(link.URL(source), false)) {
				unwrap = append(unwrap, link)
			}
		case *ast.Image:
			// Keep the description without embedding an external resource.
			unwrap = append(unwrap, link)
		}
		return ast.WalkContinue, nil
	})
	for _, node := range unwrap {
		parent := node.Parent()
		if link, ok := node.(*ast.AutoLink); ok {
			parent.ReplaceChild(parent, node, ast.NewString(link.Label(source)))
			continue
		}
		for child := node.FirstChild(); child != nil; child = node.FirstChild() {
			node.RemoveChild(node, child)
			parent.InsertBefore(parent, node, child)
		}
		parent.RemoveChild(parent, node)
	}
}

func allowedPageLink(destination []byte) bool {
	raw := string(destination)
	u, err := url.Parse(raw)
	if err != nil || strings.HasPrefix(raw, "//") {
		return false
	}
	switch u.Scheme {
	case "":
		return u.Host == ""
	case "https", "http":
		return u.Hostname() != ""
	default:
		return false
	}
}
