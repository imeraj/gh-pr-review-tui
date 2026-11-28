package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

const version = "0.1.0"

func main() {
	// Fixed ANSI-256 output avoids terminal background-color queries, which
	// makes the TUI start reliably from tmux, script(1) and test ptys.
	lipgloss.SetColorProfile(termenv.ANSI256)
	lipgloss.SetHasDarkBackground(true)

	var (
		repo    string
		pr      int
		state   string
		limit   int
		ghBin   string
		showVer bool
	)

	flag.StringVar(&repo, "R", "", "repository in owner/repo format (default: detect from current directory)")
	flag.IntVar(&pr, "pr", 0, "open a specific pull request number directly")
	flag.StringVar(&state, "state", "open", "pull request list state: open, closed, all")
	flag.IntVar(&limit, "limit", 50, "maximum pull requests to list")
	flag.StringVar(&ghBin, "gh", "gh", "path to the gh binary (useful for testing)")
	flag.BoolVar(&showVer, "version", false, "print version and exit")
	flag.Parse()

	if showVer {
		fmt.Println("gh-pr-review-tui", version)
		return
	}

	state = strings.ToLower(state)
	if state != "open" && state != "closed" && state != "all" {
		fmt.Fprintln(os.Stderr, "invalid -state: use open, closed or all")
		os.Exit(2)
	}

	r := ghRunner{Bin: ghBin, Repo: repo, Limit: limit, State: state}
	initialPR := pr

	if flag.NArg() > 0 {
		argRepo, argPR, ok := parsePRArg(flag.Arg(0))
		if !ok {
			fmt.Fprintf(os.Stderr, "cannot parse pull request argument %q (use a number or a GitHub PR URL)\n", flag.Arg(0))
			os.Exit(2)
		}
		if argRepo != "" {
			r.Repo = argRepo
		}
		initialPR = argPR
	}

	warning := ""
	if r.Repo == "" {
		detected, err := r.detectRepo()
		if err != nil {
			warning = "No repo detected — press R to set owner/repo"
		} else {
			r.Repo = detected
		}
	}

	m := newModel(r, initialPR)
	if warning != "" {
		m.status = warning
	}

	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	if _, err := p.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
