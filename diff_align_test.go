package main

import (
	"regexp"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

var testANSI = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

func testDisplayColumn(s, needle string) int {
	plain := testANSI.ReplaceAllString(s, "")
	if i := strings.Index(plain, needle); i >= 0 {
		return lipgloss.Width(plain[:i])
	}
	return -1
}

func TestCommentBubbleMatchesRenderedPosition(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	line := 1
	m.selectedPR = &PR{Number: 42}
	m.report = ReviewReport{Reviews: []ReportReview{{
		Comments: []ReportComment{{Path: "main.go", Line: &line, ThreadID: "PRRT_1", Body: "nice"}},
	}}}
	m.diffText = "diff --git a/main.go b/main.go\n@@ -1 +1 @@\n-old\n+new\n"

	m.diffMode = diffUnified
	m.parseDiff()
	m.rebuild()
	lo, _ := m.commentBubbleX(1)
	found := false
	for _, row := range strings.Split(m.diffContent(), "\n") {
		plain := testANSI.ReplaceAllString(row, "")
		if strings.Contains(plain, commentGlyph+" │") {
			t.Fatalf("unified bubble still followed by a separator: %q", plain)
		}
		if testDisplayColumn(row, commentGlyph) == lo {
			found = true
		}
	}
	if !found {
		t.Fatalf("unified bubble not rendered at clickable column %d", lo)
	}

	m.diffMode = diffSplit
	m.parseDiff()
	m.rebuild()
	lo, _ = m.commentBubbleX(1)
	found = false
	for _, row := range strings.Split(m.splitContent(), "\n") {
		plain := testANSI.ReplaceAllString(row, "")
		if strings.Contains(plain, commentGlyph+" │") {
			t.Fatalf("split bubble still followed by a separator: %q", plain)
		}
		if idx := strings.LastIndex(plain, commentGlyph); idx >= 0 && lipgloss.Width(plain[:idx]) == lo {
			found = true
		}
	}
	if !found {
		t.Fatalf("split right bubble not rendered at clickable column %d", lo)
	}
}
