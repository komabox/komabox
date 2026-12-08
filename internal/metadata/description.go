// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package metadata

import (
	"regexp"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// brMarker is a private sentinel emitted for <br> elements during HTML traversal
// so adjacent source newlines can be collapsed without doubling line breaks.
const brMarker = "\x00"

var (
	reBrBeforeNL = regexp.MustCompile(`[ \t]*` + brMarker + `[ \t]*\n`)
	reNLBeforeBr = regexp.MustCompile(`\n[ \t]*` + brMarker + `[ \t]*`)
	reAnyBr      = regexp.MustCompile(`[ \t]*` + brMarker + `[ \t]*`)
	reTrailingWS = regexp.MustCompile(`[ \t]+\n`)
	reBlankLines = regexp.MustCompile(`\n{3,}`)
)

// NormalizeDescription converts AniList's mixed HTML/Markdown description
// into clean CommonMark Markdown with normalized line breaks, inline emphasis,
// and standard [label](url) links. It is idempotent and safe to call on both
// freshly fetched and cached descriptions.
func NormalizeDescription(raw string) string {
	s := strings.ReplaceAll(raw, "\x00", "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}

	bodyCtx := &html.Node{
		Type:     html.ElementNode,
		Data:     "body",
		DataAtom: atom.Body,
	}
	nodes, err := html.ParseFragment(strings.NewReader(s), bodyCtx)
	if err != nil {
		return collapseLineBreaks(s)
	}

	var b strings.Builder
	for _, n := range nodes {
		renderDescNode(&b, n)
	}
	return collapseLineBreaks(b.String())
}

func renderDescNode(b *strings.Builder, n *html.Node) {
	switch n.Type {
	case html.TextNode:
		b.WriteString(strings.ReplaceAll(n.Data, "\u00a0", " "))
	case html.ElementNode:
		tag := strings.ToLower(n.Data)
		switch tag {
		case "script", "style":
			return
		case "br":
			b.WriteString(brMarker)
		case "hr":
			b.WriteString("\n\n---\n\n")
		case "p", "div", "section", "article", "h1", "h2", "h3", "h4", "h5", "h6":
			inner := renderDescChildren(n)
			trimmed := strings.TrimSpace(inner)
			if trimmed != "" {
				b.WriteString("\n\n")
				b.WriteString(trimmed)
				b.WriteString("\n\n")
			}
		case "ul", "ol":
			inner := renderDescChildren(n)
			trimmed := strings.TrimSpace(inner)
			if trimmed != "" {
				b.WriteString("\n\n")
				b.WriteString(trimmed)
				b.WriteString("\n\n")
			}
		case "li":
			inner := collapseLineBreaks(renderDescChildren(n))
			if inner != "" {
				b.WriteString("\n- ")
				b.WriteString(strings.ReplaceAll(inner, "\n", " "))
			}
		case "blockquote":
			inner := collapseLineBreaks(renderDescChildren(n))
			if inner != "" {
				b.WriteString("\n\n")
				for i, line := range strings.Split(inner, "\n") {
					if i > 0 {
						b.WriteByte('\n')
					}
					if line == "" {
						b.WriteByte('>')
					} else {
						b.WriteString("> ")
						b.WriteString(line)
					}
				}
				b.WriteString("\n\n")
			}
		case "i", "em":
			writeWrappedInline(b, renderDescChildren(n), "*")
		case "b", "strong":
			writeWrappedInline(b, renderDescChildren(n), "**")
		case "del", "s", "strike":
			writeWrappedInline(b, renderDescChildren(n), "~~")
		case "code":
			writeWrappedInline(b, renderDescChildren(n), "`")
		case "pre":
			inner := strings.Trim(collapseLineBreaks(renderDescChildren(n)), "\n")
			if inner != "" {
				b.WriteString("\n\n```\n")
				b.WriteString(inner)
				b.WriteString("\n```\n\n")
			}
		case "a":
			renderDescAnchor(b, n)
		default:
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				renderDescNode(b, c)
			}
		}
	default:
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			renderDescNode(b, c)
		}
	}
}

func renderDescChildren(n *html.Node) string {
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		renderDescNode(&b, c)
	}
	return b.String()
}

// writeWrappedInline wraps non-empty inline text with a Markdown delimiter (e.g. "*" or "**"),
// moving outer horizontal whitespace outside the delimiter and wrapping each line separately
// if the span contains line breaks.
func writeWrappedInline(b *strings.Builder, raw, marker string) {
	collapsed := collapseInnerBreaks(raw)
	if strings.TrimSpace(collapsed) == "" {
		b.WriteString(collapsed)
		return
	}

	leadWS, core, tailWS := splitOuterHorizontalWS(collapsed)
	b.WriteString(leadWS)

	lines := strings.Split(core, "\n")
	for i, line := range lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		lws, lcore, rws := splitOuterHorizontalWS(line)
		b.WriteString(lws)
		if lcore != "" {
			b.WriteString(marker)
			b.WriteString(lcore)
			b.WriteString(marker)
		}
		b.WriteString(rws)
	}

	b.WriteString(tailWS)
}

func renderDescAnchor(b *strings.Builder, n *html.Node) {
	var href string
	for _, attr := range n.Attr {
		if strings.EqualFold(attr.Key, "href") {
			href = strings.TrimSpace(attr.Val)
			break
		}
	}
	inner := collapseInnerBreaks(renderDescChildren(n))
	safeURL := sanitizeDescURL(href)
	if safeURL == "" {
		b.WriteString(inner)
		return
	}

	leadWS, label, tailWS := splitOuterHorizontalWS(inner)
	label = strings.TrimSpace(strings.ReplaceAll(label, "\n", " "))
	if label == "" {
		label = safeURL
	} else {
		label = escapeLinkLabel(label)
	}
	escapedURL := escapeLinkURL(safeURL)

	b.WriteString(leadWS)
	b.WriteByte('[')
	b.WriteString(label)
	b.WriteString("](")
	b.WriteString(escapedURL)
	b.WriteByte(')')
	b.WriteString(tailWS)
}

func sanitizeDescURL(raw string) string {
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") {
		return "https://anilist.co" + raw
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return raw
	}
	return ""
}

func escapeLinkLabel(label string) string {
	r := strings.NewReplacer("[", `\[`, "]", `\]`)
	return r.Replace(label)
}

func escapeLinkURL(rawURL string) string {
	r := strings.NewReplacer(" ", "%20", "(", "%28", ")", "%29")
	return r.Replace(rawURL)
}

func splitOuterHorizontalWS(s string) (lead, core, tail string) {
	start := 0
	for start < len(s) && (s[start] == ' ' || s[start] == '\t') {
		start++
	}
	end := len(s)
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t') {
		end--
	}
	return s[:start], s[start:end], s[end:]
}

func collapseInnerBreaks(s string) string {
	s = reBrBeforeNL.ReplaceAllString(s, "\n")
	s = reNLBeforeBr.ReplaceAllString(s, "\n")
	s = reAnyBr.ReplaceAllString(s, "\n")
	s = reTrailingWS.ReplaceAllString(s, "\n")
	return reBlankLines.ReplaceAllString(s, "\n\n")
}

func collapseLineBreaks(s string) string {
	return strings.TrimSpace(collapseInnerBreaks(s))
}
