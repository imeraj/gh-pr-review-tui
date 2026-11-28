package main

import (
	"strconv"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func wrapTestModel(t *testing.T, width int, mode diffMode) model {
	t.Helper()
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: width, Height: 24})
	m.view = viewPR
	m.tab = tabDiff
	m.diffMode = mode
	m.loading = false
	m.diffText = "diff --git a/main.go b/main.go\n@@ -1,2 +1,2 @@\n" +
		"+" + strings.Repeat("abcdefghij", 30) + "\n" +
		"-" + strings.Repeat("0123456789", 30) + "\n"
	m.parseDiff()
	m.rebuild()
	return m
}

func maxRowWidth(rows []string) int {
	widest := 0
	for _, row := range rows {
		if w := lipgloss.Width(testANSI.ReplaceAllString(row, "")); w > widest {
			widest = w
		}
	}
	return widest
}

func TestDiffWrapsToTerminalWidth(t *testing.T) {
	for _, tc := range []struct {
		width int
		limit int
	}{{160, 158}, {80, 78}} {
		t.Run(strconv.Itoa(tc.width), func(t *testing.T) {
			m := wrapTestModel(t, tc.width, diffUnified)
			content, _ := m.detailContent()
			rows := strings.Split(content, "\n")
			if maxRowWidth(rows) > tc.limit {
				t.Fatalf("row width = %d, want <= %d", maxRowWidth(rows), tc.limit)
			}
			if tc.width == 160 {
				plain := testANSI.ReplaceAllString(rows[2], "")
				if got := lipgloss.Width(plain[16:]); got != tc.limit-16 {
					t.Fatalf("code segment width = %d, want %d", got, tc.limit-16)
				}
			}
			if len(rows) <= len(m.diffLines) {
				t.Fatalf("diff did not wrap: %d rows for %d logical lines", len(rows), len(m.diffLines))
			}
		})
	}
}

func TestClickOnWrappedContinuationSelectsLogicalRow(t *testing.T) {
	m := wrapTestModel(t, 100, diffUnified)
	_, _ = m.detailContent()
	logical := 2
	screen := -1
	for i, row := range m.diffScreenRows {
		if row == logical && i > m.diffRowScreens[logical] {
			screen = i
			break
		}
	}
	if screen < 0 {
		t.Fatal("long diff row has no wrapped continuation")
	}

	next, _ := step(m, tea.MouseMsg{
		X: 20, Y: m.viewportTop() + screen,
		Action: tea.MouseActionPress, Button: tea.MouseButtonLeft,
	})
	if next.diffCursor != logical {
		t.Fatalf("click selected row %d, want %d", next.diffCursor, logical)
	}
}

func TestMouseYOffsetShiftsDiffClicksDown(t *testing.T) {
	m := wrapTestModel(t, 100, diffUnified)
	m.mouseYOffset = 1
	_, _ = m.detailContent()
	logical := 2
	first := m.diffRowScreens[logical]
	next, _ := step(m, tea.MouseMsg{
		X: 20, Y: m.viewportTop() + first - m.mouseYOffset,
		Action: tea.MouseActionPress, Button: tea.MouseButtonLeft,
	})
	if next.diffCursor != logical {
		t.Fatalf("offset click selected row %d, want %d", next.diffCursor, logical)
	}
}

func TestSplitDiffWrapsColumnsAndKeepsCommentTarget(t *testing.T) {
	m := wrapTestModel(t, 100, diffSplit)
	line := 1
	m.report = ReviewReport{Reviews: []ReportReview{{
		Comments: []ReportComment{{Path: "main.go", Line: &line, ThreadID: "PRRT_1", Body: "nice"}},
	}}}
	m.rebuild()

	content, _ := m.detailContent()
	rows := strings.Split(content, "\n")
	if maxRowWidth(rows) > m.detailViewport.Width {
		t.Fatalf("split row width = %d, want <= %d", maxRowWidth(rows), m.detailViewport.Width)
	}
	if len(rows) <= len(m.splitRows) {
		t.Fatalf("split diff did not wrap: %d rows for %d logical rows", len(rows), len(m.splitRows))
	}

	logical := 2
	first := m.diffRowScreens[logical]
	lo, _ := m.commentBubbleX(1)
	if !strings.Contains(rows[first], commentGlyph) {
		t.Fatal("commented row lost its bubble after wrapping")
	}
	plain := testANSI.ReplaceAllString(rows[first], "")
	idx := strings.LastIndex(plain, commentGlyph)
	if idx < 0 || lipgloss.Width(plain[:idx]) != lo {
		t.Fatalf("wrapped right bubble is not at clickable column %d: %q", lo, rows[first])
	}
	if !m.isCommentBubbleClick(tea.MouseMsg{X: lo, Y: m.viewportTop() + first}, logical, 1) {
		t.Fatal("wrapped split row comment bubble is not clickable")
	}
}
