package main

import (
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

func main() {
	// Fixed ANSI-256 output avoids terminal background-color queries, which
	// makes the TUI start reliably from tmux, script(1) and test ptys.
	lipgloss.SetColorProfile(termenv.ANSI256)
	lipgloss.SetHasDarkBackground(true)

	r := ghRunner{Bin: "gh", Limit: 50, State: "all", Search: reviewRequestedSearch}
	warning := ""
	if detected, err := r.detectRepo(); err != nil {
		warning = "No repo detected — press R to set owner/repo"
	} else {
		r.Repo = detected
	}

	m := newModel(r, 0)
	m.mouseYOffset = platformMouseYOffset()
	if warning != "" {
		m.status = warning
	}

	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	if _, err := p.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
