# gh-pr-review-tui

A full-screen Go terminal client for the [`gh-pr-review`][ext] GitHub CLI
extension. It uses Bubble Tea and Lip Gloss to provide a keyboard-driven UI with
mouse support: browse pull requests, inspect the complete GitHub-side PR, review
diffs, open posted comments, reply, and submit reviews.

[ext]: https://github.com/agynio/gh-pr-review

## Coverage

| Extension command | TUI entry point |
| --- | --- |
| PR patch (`gh pr diff`) | **Diff** tab (`2`); split by default, `s` toggles unified |
| `review view` | Loads completed reviews, inline comments, and thread metadata |
| `review --start` | automatic when adding a comment or submitting |
| `review --add-comment` | `enter` / `c` on a selected Diff line |
| `review --submit` | `q` → `c`/`a`/`r`, or `S` |
| `comments reply` | `[ Reply ]` or `r` in the comment overlay |
| `threads list` | Loads thread metadata for diff comment bubbles |

It also uses `gh pr list` to pick a PR, `gh repo view` to detect the current
repository, `gh pr checks` for CI status, and `gh api` for review states, commit
statuses, check runs/annotations, posted comments, and PR timeline activity.

## Install / build

```sh
git clone https://github.com/imeraj/gh-pr-review-tui.git
cd gh-pr-review-tui
make build      # writes ./bin/gh-pr-review-tui (ignored by Git)
make install    # installs to ~/.local/bin by default
```

Requires Go 1.22+, `gh` (logged in), and the `agynio/gh-pr-review` extension.
Only source code is tracked; build output under `bin/` is ignored.

## Run

Run `gh-pr-review-tui` from a directory inside a GitHub repository. The
repository is detected automatically; press `R` in the app to change it.

```sh
gh-pr-review-tui
```

There are no command-line options. On launch the PR list shows **my reviews**:
all PRs where your review is requested, regardless of state. Press `a` for all
PRs, `o` for open PRs, `m` for my reviews, `y` for my PRs (created by me), or `p`
to open a PR by number or URL. The PR link form accepts only `enter` to open and
`esc` to cancel.

## Keybindings

### Global

| Key | Action |
| --- | --- |
| `q` | quit; in PR detail, first choose a review event to submit |
| `?` | help |
| `r` | refresh |
| `R` | change repository (`enter` to apply, `esc` to cancel) |

### Help

Press `?` to open the scrollable keyboard reference. Use `↑`/`↓` or the wheel
to scroll one line, `pgup`/`pgdown` to page, and `g`/`G` to jump to the top or
bottom. Press `?`, `esc`, `enter` or `q` to close it.

### Pull request list

| Key | Action |
| --- | --- |
| `↑`/`↓` | move |
| `g` / `G` | first / last |
| `enter` | open PR |
| `/` | filter by title, number, author or branch |
| `a` | show all PRs |
| `o` | show open PRs |
| `m` | my reviews (review requested from me) |
| `y` | my PRs (created by me) |
| `p` | open a PR by number or URL |

### PR detail

| Key | Action |
| --- | --- |
| `1`, `2` | Overview / Diff tab |
| `tab` | switch to the other tab |
| `S` | submit a `COMMENT` review without quitting |
| `ctrl+r` | reload PR data and comments from GitHub |
| `w` | open the PR in a browser |
| `q` | submit a review event, then quit or return to the PR list |

The `q` modal uses `c` for COMMENT, `a` for APPROVE and `r` for
REQUEST CHANGES; `l` there returns to the PR list without submitting, and `q`
cancels. `3` is intentionally unused; there is no Threads tab.

### Overview tab

Overview is the default tab when opening a PR. The selected PR is shown
immediately with a loading indicator while GitHub data is fetched concurrently;
`ctrl+r` repeats that refresh on demand. It shows the full GitHub-side picture:

- title, description, author, branch, URL, state, draft flag
- diff size, changed files, commits, head commit, mergeability, review decision
- completed review states and handles; `PENDING` is excluded from the top-bar summary
- labels, assignees, and requested reviewers
- CI checks from `gh pr checks` (name, workflow, bucket, description, link, time)
- legacy commit statuses and their target URLs
- check-run output, summaries, and failing step annotations from `gh api`
- posted inline and conversation comments, with author handles and bodies
- screenshots and videos linked from the description or comments get a
  clickable `[ Open image ]` / `[ Play video ]` action that opens the original
  in the browser while the raw URL stays hidden
- recent timeline activity (commits, labels, reviews, requests); conversation
  comments are not repeated here because they appear under **Posted comments**

Check apps such as Datadog appear only when they report a GitHub check, status,
or annotation. The TUI does not need Datadog credentials.

Media links get a clickable `[ Open image ]` / `[ Play video ]` card instead of
inline terminal graphics; clicking the label, hint text, or preview opens the
original in the browser. The raw URL is hidden so the body stays readable.
Media is detected from the linked bytes, so extensionless GitHub attachments
work too. For an opt-in experiment, set `GH_PR_REVIEW_TUI_IMAGE_PROTOCOL=kitty`
to render Kitty graphics in Ghostty, Kitty, WezTerm and rio.

### Review submission

Pressing `q` in PR detail opens three options that submit the pending review to
GitHub:

| Key | Event |
| --- | --- |
| `c` | Comment |
| `a` | Approve |
| `r` | Request changes |

After submission the app returns to the PR list and refreshes it. To leave
without reviewing, press `q` and then `l` in the review modal. Press `S` to
submit a `COMMENT` review without leaving PR detail.

### Diff tab

Press `2` to enter the Diff tab in **split mode**.

| Key | Action |
| --- | --- |
| `↑`/`↓` | next / previous commentable line |
| `enter`, `c` | inline comment on the selected line(s) |
| `s` | toggle **unified / split** view |
| `g` / `G` | first / last line |
| `ctrl+f` / `ctrl+b` | page down / up |
| `w` | open the PR in your browser |

The gutter shows **old** and **new** line numbers side by side. Added and
context lines target the RIGHT side; deleted lines target the LEFT side. Line
numbers stay continuous, including blank added/deleted lines. There are no
`h`/`l` keys; the side is chosen by clicking LEFT or RIGHT.

Long diff lines wrap to the full terminal width instead of being clipped.
Wrapped segments keep the same line number and comment targets, and
side-by-side cells wrap independently.

The gutter uses icons instead of line backgrounds: `▸` marks the selected line
and `🗨` marks a line with existing comments, including comments found through
GitHub's comment API. Click `🗨` to open that line's comments in an overlay on
the same window; click outside the overlay, or press `esc`/`enter`, to close.
Click `[ Reply ]` or press `r` to reply. Handles are shown for every author, and
thread/review/comment IDs are never displayed.

Pressing `enter`/`c` reuses an existing pending review when one exists;
otherwise it starts one automatically and opens a small form with file, line,
and side prefilled. Write the body and press `ctrl+s` (or `enter` from the last
field) to attach it. The status bar confirms with `💬 Comment added`.

`gh-pr-review review view` rejects `PENDING` review states, so the TUI passes
`--states APPROVED,CHANGES_REQUESTED,COMMENTED,DISMISSED` by default. Pending
reviews are recovered from `gh pr view --json reviews`, avoiding "user can only
have one pending review per pull request" errors.

## Mouse

Mouse is enabled throughout:

- click a tab to switch; click a PR or diff line to select
- double-click to open/comment; drag or shift-click to select a range
- use the wheel to scroll
- click `🗨` to view comments for that line
- click underlined URLs in Overview or comment overlays to open them
- click `[ Reply ]` in the comment overlay to start a reply

Comments from other people are **not polled automatically**. Press `ctrl+r`
anywhere in PR detail to reload PR data, review comments, and threads. The
status bar confirms with `✓ Comments synced`.

Most forms use `tab` / `shift+tab` to move between fields, `←`/`→` to change
choices, `enter` to advance/submit, `ctrl+s` to submit from a multi-line body,
and `esc` to cancel. The repository and PR link forms accept only `enter` and
`esc`. Submitting a review asks for confirmation.

## Design

- `gh.go` — all `gh` invocations and JSON types; no TUI concerns.
- `model.go` — Bubble Tea model, screens, forms, and rendering.
- `styles.go` — Lip Gloss styles and text wrapping.
- `gh_test.go` — tests that drive a fake `gh` binary and assert exact command
  construction plus model navigation.
- `diff_align_test.go` — regression tests for bubble and gutter alignment.

## Tests

```sh
make test
make vet
```
