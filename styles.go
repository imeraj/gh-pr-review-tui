package main

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

var (
	// Soft steel blue replaces the old hot pink/magenta accent. It keeps
	// headings and links visible without dominating diffs or comment overlays.
	accent  = lipgloss.Color("110")
	blue    = lipgloss.Color("75")
	green   = lipgloss.Color("114")
	yellow  = lipgloss.Color("214")
	red     = lipgloss.Color("203")
	white   = lipgloss.Color("15")
	muted   = lipgloss.Color("244")
	borderC = lipgloss.Color("238")

	titleStyle = lipgloss.NewStyle().Bold(true).Foreground(accent)
	subStyle   = lipgloss.NewStyle().Foreground(muted)

	headerStyle = lipgloss.NewStyle().
			Border(lipgloss.NormalBorder(), false, false, true, false).
			BorderForeground(borderC).
			Padding(0, 1)

	footerStyle = lipgloss.NewStyle().
			Border(lipgloss.NormalBorder(), true, false, false, false).
			BorderForeground(borderC).
			Padding(0, 1)

	// Tabs use the same blue as section labels (Status, Reviews, Checks…).
	tabActive = lipgloss.NewStyle().Bold(true).Foreground(blue).Background(lipgloss.Color("235")).Padding(0, 2)
	tabIdle   = lipgloss.NewStyle().Foreground(blue).Padding(0, 2)

	selectedMark = lipgloss.NewStyle().Foreground(white).Bold(true).Render("▸")
	plainMark    = " "

	// Diff gutters use icons instead of shading the whole line. The comment
	// marker is two cells wide so the gutter stays aligned for every state.
	// A text-presentation speech bubble stays monochrome; the colored emoji
	// variant can render in color or at double width depending on the terminal.
	commentGlyph     = "🗨︎"
	diffSelectedMark = lipgloss.NewStyle().Foreground(white).Bold(true).Render("▸")
	diffCommentMark  = lipgloss.NewStyle().Foreground(white).Bold(true).Render(commentGlyph + " ")

	badgeResolved   = lipgloss.NewStyle().Foreground(green).Render("resolved")
	badgeUnresolved = lipgloss.NewStyle().Foreground(yellow).Render("unresolved")
	badgeOutdated   = lipgloss.NewStyle().Foreground(muted).Render("outdated")
	badgeDraft      = lipgloss.NewStyle().Foreground(yellow).Render("draft")
	badgePending    = lipgloss.NewStyle().Foreground(yellow).Render("PENDING")

	modalStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(accent).
			Padding(1, 2)

	simpleBoxStyle = lipgloss.NewStyle().
			Border(lipgloss.NormalBorder()).
			BorderForeground(borderC).
			Padding(0, 1)

	errorStyle      = lipgloss.NewStyle().Foreground(red)
	okStyle         = lipgloss.NewStyle().Foreground(green)
	hintStyle       = lipgloss.NewStyle().Foreground(muted)
	keyStyle        = lipgloss.NewStyle().Foreground(blue).Bold(true)
	linkStyle       = lipgloss.NewStyle().Foreground(accent).Underline(true)
	syncButtonStyle = lipgloss.NewStyle().Foreground(green).Bold(true)
)

func stateBadge(state string) string {
	switch strings.ToUpper(state) {
	case "APPROVED":
		return lipgloss.NewStyle().Foreground(green).Render("APPROVED")
	case "CHANGES_REQUESTED":
		return lipgloss.NewStyle().Foreground(red).Render("CHANGES_REQUESTED")
	case "PENDING":
		return badgePending
	case "DISMISSED":
		return lipgloss.NewStyle().Foreground(muted).Render("DISMISSED")
	default:
		return lipgloss.NewStyle().Foreground(blue).Render(strings.ToUpper(state))
	}
}

func lineLabel(path string, line *int) string {
	if line == nil {
		return path
	}
	return fmt.Sprintf("%s:%d", path, *line)
}

// wrapText wraps on spaces while respecting ANSI-aware widths.
func wrapText(s string, width int) []string {
	if width < 8 {
		width = 8
	}
	var out []string
	for _, para := range strings.Split(s, "\n") {
		if para == "" {
			out = append(out, "")
			continue
		}
		var line strings.Builder
		lineWidth := 0
		for _, word := range strings.Fields(para) {
			w := lipgloss.Width(word)
			if lineWidth == 0 {
				line.WriteString(word)
				lineWidth = w
				continue
			}
			if lineWidth+1+w > width {
				out = append(out, line.String())
				line.Reset()
				line.WriteString(word)
				lineWidth = w
				continue
			}
			line.WriteString(" ")
			line.WriteString(word)
			lineWidth += 1 + w
		}
		if line.Len() > 0 {
			out = append(out, line.String())
		}
	}
	if len(out) == 0 {
		return []string{""}
	}
	return out
}

func indentLines(lines []string, indent string, width int) string {
	var b strings.Builder
	for _, line := range lines {
		b.WriteString(indent)
		b.WriteString(line)
		if lipgloss.Width(line) > width {
			b.WriteString("…")
		}
		b.WriteString("\n")
	}
	return b.String()
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
