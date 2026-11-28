package main

import (
	"regexp"
	"strings"
	"sync"

	"github.com/charmbracelet/glamour"
	glamouransi "github.com/charmbracelet/glamour/ansi"
	"github.com/charmbracelet/glamour/styles"
)

// Markdown in PR descriptions is common (headings, lists, code and tables).
// Glamour renders it directly to ANSI while preserving the URLs needed for
// mouse links. Renderers are cached per width because rebuilding one on every
// spinner tick is unnecessarily expensive.
var markdownRenderers sync.Map

var (
	markdownImageSyntaxRE = regexp.MustCompile(`!\[([^\]]*)\]\(([^\s)]+)(?:\s+(["'][^)]*["']))?\)`)
	markdownLinkSyntaxRE  = regexp.MustCompile(`\[([^\]]*)\]\(([^\s)]+)(?:\s+(["'][^)]*["']))?\)`)
	angleLinkSyntaxRE     = regexp.MustCompile(`<(https?://[^>]+)>`)
	htmlAnchorSyntaxRE    = regexp.MustCompile(`(?i)<a\s+[^>]*href\s*=\s*["']([^"']+)["'][^>]*>([^<]*)</a>`)
	autoLinkRE            = regexp.MustCompile(`https?://[^\s<>"']+|www\.[^\s<>"')]+`)
	trailingSpaceRE       = regexp.MustCompile(`[ \t]+((?:\x1b\[[0-9;]*m)*)$`)
)

func mdString(s string) *string { return &s }

func mdBool(b bool) *bool { return &b }

// markdownStyle is a deliberately quiet variant of Glamour's dark style. It
// keeps markdown structure readable without reintroducing bright purple or
// pink accents into the overview.
func markdownStyle() glamouransi.StyleConfig {
	s := styles.DarkStyleConfig
	s.Document.Margin = nil
	s.Document.BlockPrefix = ""
	s.Document.BlockSuffix = ""
	s.Document.Color = nil

	s.Heading.Color = mdString("110")
	s.Heading.Bold = mdBool(true)
	s.H1.Color = mdString("110")
	s.H1.BackgroundColor = nil
	s.H1.Prefix = ""
	s.H1.Suffix = ""
	s.H2.Color = mdString("110")
	s.H2.Prefix = ""
	s.H2.Suffix = ""
	s.H3.Color = mdString("110")
	s.H3.Prefix = ""
	s.H4.Color = mdString("110")
	s.H4.Prefix = ""
	s.H5.Color = mdString("110")
	s.H5.Prefix = ""
	s.H6.Color = mdString("110")
	s.H6.Prefix = ""

	s.Link.Color = mdString("110")
	s.Link.Underline = mdBool(true)
	s.LinkText.Color = mdString("110")
	s.LinkText.Bold = mdBool(false)
	s.Image.Color = mdString("110")
	s.ImageText.Color = mdString("244")

	s.Code.Color = mdString("244")
	s.Code.BackgroundColor = mdString("235")
	s.CodeBlock.Color = mdString("244")
	s.CodeBlock.BackgroundColor = mdString("235")
	s.CodeBlock.Chroma = nil
	s.CodeBlock.Margin = nil

	s.HorizontalRule.Color = mdString("238")
	return s
}

func markdownRenderer(width int) *glamour.TermRenderer {
	if width < 20 {
		width = 20
	}
	if cached, ok := markdownRenderers.Load(width); ok {
		if r, ok := cached.(*glamour.TermRenderer); ok {
			return r
		}
	}
	r, err := glamour.NewTermRenderer(
		glamour.WithStyles(markdownStyle()),
		glamour.WithWordWrap(width),
	)
	if err != nil {
		return nil
	}
	markdownRenderers.Store(width, r)
	return r
}

// escapeBareURLs prevents GFM's automatic linkification from printing a bare
// URL twice (once as link text and once as the destination). This applies to
// http(s) URLs and to scheme-less www links. The rendered text still contains
// the URL, so decorateLinks/findLinks keep mouse links working.
func escapeBareURLs(s string) string {
	var b strings.Builder
	last := 0
	for _, loc := range autoLinkRE.FindAllStringIndex(s, -1) {
		start, end := loc[0], loc[1]
		b.WriteString(s[last:start])
		raw := s[start:end]
		if strings.HasPrefix(raw, "www.") {
			raw = "www&#46;" + raw[len("www."):]
		} else if i := strings.Index(raw, ":"); i >= 0 {
			raw = raw[:i] + "&#58;" + raw[i+1:]
		}
		b.WriteString(raw)
		last = end
	}
	b.WriteString(s[last:])
	return b.String()
}

func linkDisplayKey(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "https://")
	s = strings.TrimPrefix(s, "http://")
	s = strings.TrimPrefix(s, "www.")
	return strings.ToLower(strings.TrimRight(s, "/."))
}

// plainMarkdownLink keeps the label, destination and optional title visible
// instead of letting Glamour print the destination twice. When the label is
// just the URL, it is dropped so a self-labelled link appears only once.
func plainMarkdownLink(label, url, title string) string {
	label = strings.TrimSpace(label)
	title = strings.Trim(strings.TrimSpace(title), "'\"")
	var parts []string
	if label != "" && linkDisplayKey(label) != linkDisplayKey(url) {
		parts = append(parts, label)
	}
	if url != "" {
		parts = append(parts, url)
	}
	if title != "" && title != label && linkDisplayKey(title) != linkDisplayKey(url) &&
		!strings.Contains(" "+strings.ToLower(label)+" ", " "+strings.ToLower(title)+" ") {
		parts = append(parts, title)
	}
	return strings.Join(parts, " ")
}

// neutralizeMarkdownLinks turns links and images into plain text before
// Glamour renders the rest of the markdown. This preserves alt text and link
// titles, keeps destinations visible for mouse links, and avoids Glamour's
// label-plus-URL duplication that showed some links twice.
func neutralizeMarkdownLinks(s string) string {
	s = htmlAnchorSyntaxRE.ReplaceAllStringFunc(s, func(match string) string {
		parts := htmlAnchorSyntaxRE.FindStringSubmatch(match)
		return plainMarkdownLink(parts[2], parts[1], "")
	})
	s = markdownImageSyntaxRE.ReplaceAllStringFunc(s, func(match string) string {
		parts := markdownImageSyntaxRE.FindStringSubmatch(match)
		return plainMarkdownLink(parts[1], parts[2], parts[3])
	})
	s = markdownLinkSyntaxRE.ReplaceAllStringFunc(s, func(match string) string {
		parts := markdownLinkSyntaxRE.FindStringSubmatch(match)
		return plainMarkdownLink(parts[1], parts[2], parts[3])
	})
	return angleLinkSyntaxRE.ReplaceAllStringFunc(s, func(match string) string {
		parts := angleLinkSyntaxRE.FindStringSubmatch(match)
		return parts[1]
	})
}

// trimTrailingRenderedSpaces removes the padding Glamour adds to fill each
// line while keeping ANSI reset sequences intact.
func trimTrailingRenderedSpaces(line string) string {
	for {
		next := trailingSpaceRE.ReplaceAllString(line, "$1")
		if next == line {
			return line
		}
		line = next
	}
}

func isBlankRenderedLine(line string) bool {
	return strings.TrimSpace(ansiEscapeRE.ReplaceAllString(line, "")) == ""
}

func trimBlankRenderedLines(lines []string) []string {
	start := 0
	for start < len(lines) && isBlankRenderedLine(lines[start]) {
		start++
	}
	end := len(lines)
	for end > start && isBlankRenderedLine(lines[end-1]) {
		end--
	}
	return lines[start:end]
}

// renderMarkdown renders a markdown body to width columns and indents it to
// match the other overview sections. Internal blank lines are preserved; the
// blank padding Glamour adds around the document is not.
func renderMarkdown(body string, width int) string {
	if strings.TrimSpace(body) == "" {
		return ""
	}
	inner := width - 2
	if inner < 8 {
		inner = 8
	}
	plain := neutralizeMarkdownLinks(body)
	r := markdownRenderer(inner)
	var rendered string
	if r != nil {
		if out, err := r.Render(escapeBareURLs(plain)); err == nil {
			rendered = out
		}
	}
	if rendered == "" {
		return indentLines(wrapText(plain, inner), "  ", inner)
	}
	lines := trimBlankRenderedLines(strings.Split(rendered, "\n"))
	var b strings.Builder
	for _, line := range lines {
		b.WriteString("  ")
		b.WriteString(trimTrailingRenderedSpaces(line))
		b.WriteString("\n")
	}
	return b.String()
}
