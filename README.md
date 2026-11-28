# gh-pr-review-tui

A keyboard-driven Go terminal client for the [`gh-pr-review`][ext] GitHub CLI
extension. It wraps **every command and flag** the extension exposes, so you
can browse PRs, read inline review threads, reply, resolve, and submit reviews
without leaving a full-screen terminal UI.

[ext]: https://github.com/agynio/gh-pr-review

## What it covers

| Extension command | TUI entry point |
| --- | --- |
| PR patch (`gh pr diff`) | **Diff** tab (opens in split mode by default; `s` toggles unified) |
| `review view` (all filters) | Used internally to load comment bubbles and thread data |
| `review --start` | `t` |
| `review --add-comment` | `enter` / `c` on a selected Diff line |
| `review --submit` | `q` → `1`/`2`/`3`, or `S` |
| `comments reply` | `[ Reply ]` / `r` in the comment box |
| `threads list` | Used internally for diff comment bubbles |
| `threads resolve` / `unresolve` | Available in `gh.go`, not shown in the TUI |

It also uses `gh pr list` to pick a PR, `gh repo view` to detect the current
repository, `gh pr checks` for CI status, and `gh api` for commit statuses,
check runs/annotations, review states, and PR timeline activity.

## Install / build

```sh
cd ~/Development/gh-pr-review-tui
make build      # writes ./bin/gh-pr-review-tui
make install    # copies it to ~/.local/bin
```

Requires Go 1.22+, `gh` (logged in), and the `agynio/gh-pr-review` extension.

## Run

```sh
# detect repo from the current directory, list open PRs
gh-pr-review-tui

# explicit repo / state / limit
gh-pr-review-tui -R owner/repo -state all -limit 100

# open a PR directly (number or URL)
gh-pr-review-tui -R owner/repo -pr 42
gh-pr-review-tui https://github.com/owner/repo/pull/42
```

Flags:

```
-R string      repository in owner/repo format
-pr int        open a pull request number directly
-state string  open, closed or all (default open)
-limit int     max PRs to list (default 50)
-gh string     path to gh binary (default "gh")
-version       print version
```

## Keybindings

### Global

| Key | Action |
| --- | --- |
| `ctrl+c` | quit immediately |
| `q` | quit; in PR detail, first choose a review event to submit |
| `?` | help |
| `r`, `F5` | refresh |
| `R` | change repository |
| `p`, `esc` | back to PR list |

### Pull request list

| Key | Action |
| --- | --- |
| `j`/`k`, `↑`/`↓` | move |
| `g` / `G` | first / last |
| `enter` | open PR |
| `/` | filter by title, number, author or branch |
| `s` | cycle open → closed → all |

### PR detail

| Key | Action |
| --- | --- |
| `1`, `2` | Overview / Diff tab |
| `tab` | next tab |
| `t` | start / resume pending review |
| `q` | submit a review event, then quit |
| `S` | submit a `COMMENT` review without quitting |
| `ctrl+r` | sync comments from GitHub |

**Overview tab**

Shows the full GitHub-side PR picture, refreshed whenever the PR detail loads
and on `ctrl+r`:

- title, description, author, branch, URL, state, draft flag
- diff size, changed files, commits, head commit, mergeability and review decision
- review states and handles from `gh pr view --json reviews`
- labels, assignees, and requested reviewers
- CI checks from `gh pr checks` (name, workflow, bucket, description, link, time)
- legacy commit statuses and their target URLs
- check-run output, summaries, and failing step annotations from `gh api`
- posted inline and conversation comments, with author handles and bodies
- recent PR timeline activity (commits, labels, reviews, requests); conversation
  comments are not repeated here because they appear in "Posted comments"

Check apps such as Datadog appear when they report a GitHub check, status, or
annotation. The TUI does not need Datadog credentials.

The top bar also shows a compact `reviews:` summary of completed review states.
The Overview is the default tab when opening a PR.

**Quit review choices**

Pressing `q` in PR detail opens three options that submit the pending review to
GitHub and then quit:

| Key | Event |
| --- | --- |
| `1` | Comment |
| `2` | Approve |
| `3` | Request changes |

`esc`/`q` cancels the prompt, and `ctrl+c` exits without submitting.

**Diff tab**

| Key | Action |
| --- | --- |
| `j`/`k` | next / previous commentable line |
| `enter`, `c` | inline comment on the selected line(s) |
| `s` | toggle **unified / split** view |
| `g` / `G` | first / last line |
| `ctrl+f` / `ctrl+b` | page down / up |
| `w` | open the PR in your browser |

PRs open in the Overview; press `2` to enter the Diff tab in **split mode**. The
gutter shows **old** and **new** line numbers side by side. Added and context
lines map to the RIGHT side; deleted lines map to the LEFT side. Line numbers are
continuous, including blank added/deleted lines. The gutter uses icons instead
of shading whole lines: `▸` marks the selected/clicked line and `🗨` marks a line
with existing review comments, including comments found directly through
GitHub's comment API. Click the `🗨` bubble beside a line number to open its
comments in an
overlay on the same window; click again or press `esc`/`enter` to close. Click
`[ Reply ]` or press `r` in that overlay to reply to the thread. Thread comments
are fetched from GitHub when the thread list only contains metadata, and each
comment shows the author's GitHub handle.
After you post a comment, the status bar shows `💬 Comment added` and the diff
reloads so the emoji appears on that line.

Mouse is enabled: click a tab to switch, click a PR or diff line to select,
double-click to open/expand/comment, and use the wheel to scroll. URLs in the
Overview and in comment overlays are underlined and open with a click. In the
Diff tab, click-and-drag selects a line range; shift-click extends the selection.
Press `enter`/`c` to comment on the selected line(s). The comment input is a
small overlay box in the same window — only the comment body is editable.

Pressing `enter`/`c` on a diff line reuses your existing pending review when
one exists; otherwise it starts one automatically, then opens the comment form
with file, line, and side prefilled. Write the body and press `ctrl+s` (or
`enter` from the last field) to attach it.

`gh-pr-review review view` rejects `PENDING` review states, so the TUI always
passes `--states APPROVED,CHANGES_REQUESTED,COMMENTED,DISMISSED` by default.
Pending reviews are recovered from `gh pr view --json reviews`, so you won't
get "user can only have one pending review per pull request" when commenting.
The ID is carried internally and is never displayed.

Comments from other people are **not polled automatically**. Press `ctrl+r`
anywhere in PR detail to reload review comments and threads from GitHub. The
status bar confirms with `✓ Comments synced`. In split view the side is chosen
by clicking LEFT/RIGHT; there are no `h`/`l` keys.

Forms use `tab` / `shift+tab` to move between fields, `←`/`→` to change
choices, `enter` to advance/submit, `ctrl+s` to submit from a multi-line body,
and `esc` to cancel. Mutating actions ask for confirmation.

## Design

- `gh.go` — all `gh` invocations and JSON types; no TUI concerns.
- `model.go` — Bubble Tea model, screens, forms, and key handling.
- `styles.go` — Lip Gloss styles and text wrapping.
- `gh_test.go` — tests that drive a fake `gh` binary and assert exact command
  construction plus model navigation.

## Tests

```sh
make test
go vet ./...
```
