package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const fakeGH = `#!/bin/sh
printf '%s\n' "$*" >> "$GH_LOG"
case "$*" in
  "repo view --json nameWithOwner"*) printf '%s\n' '{"nameWithOwner":"acme/widgets"}' ;;
  "pr list --json"*) printf '%s\n' '[{"number":42,"title":"Fix parser","body":"Overview body from GitHub","author":{"login":"alice"},"state":"OPEN","url":"https://github.com/acme/widgets/pull/42","isDraft":false,"headRefName":"fix","baseRefName":"main","updatedAt":"2026-11-27T10:00:00Z"}]' ;;
  "pr diff 42"*) printf '%b\n' 'diff --git a/main.go b/main.go\n@@ -1 +1 @@\n-old\n+new\n' ;;
  "pr view 42 -R acme/widgets --json reviews"*) printf '%s\n' '{"reviews":[{"id":"PRR_1","state":"PENDING","author":{"login":"alice"}},{"id":"PRR_2","state":"APPROVED","author":{"login":"bob"}},{"id":"PRR_3","state":"CHANGES_REQUESTED","author":{"login":"carol"}},{"id":"PRR_4","state":"COMMENTED","author":{"login":"dave"}}]}' ;;
  "pr view 42 -R acme/widgets --json number,title,body"*) printf '%s\n' '{"number":42,"title":"Fix parser","body":"Overview body from GitHub","author":{"login":"alice"},"state":"OPEN","url":"https://github.com/acme/widgets/pull/42","isDraft":false,"headRefName":"fix","headRefOid":"abc123","baseRefName":"main","updatedAt":"2026-11-27T10:00:00Z","additions":82,"deletions":1,"changedFiles":2,"commits":[{"oid":"abc123","messageHeadline":"Fix parser","committedDate":"2026-11-27T10:00:00Z"}],"labels":[{"name":"bug","color":"d73a4a","description":"Something is broken"}],"assignees":[{"login":"alice"}],"reviewRequests":[{"login":"bob"}],"reviewDecision":"CHANGES_REQUESTED","mergeable":"MERGEABLE","mergeStateStatus":"DIRTY"}' ;;
  "pr checks 42"*) printf '%s\n' '[{"name":"build","state":"SUCCESS","bucket":"pass","workflow":"CI","description":"all jobs passed","link":"https://github.com/acme/widgets/actions/runs/1","completedAt":"2026-11-27T10:05:00Z"},{"name":"Datadog CI Visibility","state":"FAILURE","bucket":"fail","workflow":"Datadog","description":"coverage below threshold","link":"https://app.datadoghq.com/ci/pipeline/1","completedAt":"2026-11-27T10:06:00Z"}]' ;;
  "api repos/acme/widgets/issues/42/timeline"*) printf '%s\n' '[{"event":"committed","sha":"abc123def456","message":"Fix parser"},{"event":"labeled","user":{"login":"alice"},"label":{"name":"bug"},"created_at":"2026-11-27T10:02:00Z"},{"event":"reviewed","user":{"login":"bob"},"state":"CHANGES_REQUESTED","submitted_at":"2026-11-27T10:03:00Z"},{"event":"commented","user":{"login":"carol"},"body":"looks good","created_at":"2026-11-27T10:04:00Z"}]' ;;
  "api repos/acme/widgets/pulls/42/comments?per_page=100"*) printf '%s\n' '[{"user":{"login":"alice"},"body":"posted inline comment","created_at":"2026-11-27T10:04:30Z","path":"main.go","line":12,"side":"RIGHT"}]' ;;
  "api repos/acme/widgets/issues/42/comments?per_page=100"*) printf '%s\n' '[{"user":{"login":"bob"},"body":"See https://example.com/notes for details.","created_at":"2026-11-27T10:04:45Z"}]' ;;
  "api repos/acme/widgets/commits/abc123/status"*) printf '%s\n' '{"state":"failure","statuses":[{"context":"datadog/coverage","state":"failure","description":"80% below 90%","target_url":"https://app.datadoghq.com/ci/check/1","created_at":"2026-11-27T10:05:30Z"}]}' ;;
  "api repos/acme/widgets/commits/abc123/check-runs"*) printf '%s\n' '{"check_runs":[{"id":101,"name":"Datadog CI Visibility","status":"completed","conclusion":"failure","html_url":"https://app.datadoghq.com/ci/pipeline/1","app":{"name":"Datadog","slug":"datadog"},"output":{"title":"Coverage gate failed","summary":"Coverage dropped below threshold.","text":"Details in Datadog.","annotations_count":1}},{"id":102,"name":"build","status":"completed","conclusion":"success","app":{"name":"GitHub Actions","slug":"github-actions"},"output":{"title":"Build passed","summary":"All steps completed.","annotations_count":0}}]}' ;;
  "api repos/acme/widgets/check-runs/101/annotations"*) printf '%s\n' '[{"path":"lib/foo.ex","line":12,"annotation_level":"warning","title":"Coverage gap","message":"Branch not covered by tests."}]' ;;
  "pr-review review view"*) printf '%s\n' '{"reviews":[{"id":"PRR_1","state":"PENDING","author_login":"alice","comments":[{"thread_id":"PRRT_1","path":"main.go","line":12,"author_login":"alice","body":"nit","created_at":"2026-11-27T10:01:00Z","is_resolved":false,"is_outdated":false,"thread_comments":[]}]}]}' ;;
  "pr-review threads list"*) printf '%s\n' '[{"threadId":"PRRT_1","isResolved":false,"path":"main.go","line":12,"isOutdated":false}]' ;;
  "api graphql -f"*) printf '%s\n' '{"data":{"node":{"comments":{"nodes":[{"comment_node_id":"PRRC_1","author":{"login":"alice"},"body":"thread body","createdAt":"2026-11-27T10:01:00Z"}]}}}}' ;;
  "pr-review review --start"*) printf '%s\n' '{"id":"PRR_2","state":"PENDING"}' ;;
  "pr-review review --add-comment"*) printf '%s\n' '{"id":"PRRT_2","path":"main.go","is_outdated":false,"line":12}' ;;
  "pr-review review --submit"*) printf '%s\n' '{"status":"Review submitted successfully"}' ;;
  "pr-review comments reply"*) printf '%s\n' '{"comment_node_id":"PRRC_1"}' ;;
  "pr-review threads resolve"*) printf '%s\n' '{"thread_node_id":"PRRT_1","is_resolved":true}' ;;
  "pr-review threads unresolve"*) printf '%s\n' '{"thread_node_id":"PRRT_1","is_resolved":false}' ;;
  *) echo "unexpected: $*" >&2; exit 1 ;;
esac
`

func fakeRunner(t *testing.T) (ghRunner, string) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "gh")
	log := filepath.Join(dir, "gh.log")
	if err := os.WriteFile(bin, []byte(fakeGH), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GH_LOG", log)
	return ghRunner{Bin: bin, Repo: "acme/widgets", Limit: 50, State: "open"}, log
}

func readLog(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func step(m model, msg tea.Msg) (model, tea.Cmd) {
	next, cmd := m.Update(msg)
	return next.(model), cmd
}

func intPtr(n int) *int {
	return &n
}

func TestRunnerBuildsCommands(t *testing.T) {
	r, log := fakeRunner(t)

	if repo, err := r.detectRepo(); err != nil || repo != "acme/widgets" {
		t.Fatalf("detectRepo = %q, %v", repo, err)
	}

	prs, err := r.listPRs()
	if err != nil || len(prs) != 1 || prs[0].Number != 42 {
		t.Fatalf("listPRs = %+v, %v", prs, err)
	}

	if diff, err := r.prDiff(42); err != nil || !strings.Contains(diff, "+new") {
		t.Fatalf("prDiff = %q, %v", diff, err)
	}

	if id, err := r.findPendingReview(42); err != nil || id != "PRR_1" {
		t.Fatalf("findPendingReview = %q, %v", id, err)
	}
	if reviews, err := r.prReviews(42); err != nil || len(reviews) != 4 || reviews[1].State != "APPROVED" {
		t.Fatalf("prReviews = %+v, %v", reviews, err)
	}

	if overview, err := r.prOverview(42); err != nil || overview.Title != "Fix parser" || !strings.Contains(overview.Body, "Overview body") || overview.HeadRefOid != "abc123" || overview.Additions != 82 {
		t.Fatalf("prOverview = %+v, %v", overview, err)
	}
	if checks, err := r.prChecks(42); err != nil || len(checks) != 2 || checks[1].Bucket != "fail" {
		t.Fatalf("prChecks = %+v, %v", checks, err)
	}
	if events, err := r.prTimeline(42); err != nil || len(events) != 4 || events[2].Event != "reviewed" {
		t.Fatalf("prTimeline = %+v, %v", events, err)
	}
	if comments, err := r.prReviewComments(42); err != nil || len(comments) != 1 || comments[0].Kind != "review" || comments[0].Path != "main.go" {
		t.Fatalf("prReviewComments = %+v, %v", comments, err)
	}
	if comments, err := r.prIssueComments(42); err != nil || len(comments) != 1 || comments[0].Kind != "issue" || !strings.Contains(comments[0].Body, "https://example.com/notes") {
		t.Fatalf("prIssueComments = %+v, %v", comments, err)
	}
	if status, err := r.commitStatuses("abc123"); err != nil || status.State != "failure" || len(status.Statuses) != 1 {
		t.Fatalf("commitStatuses = %+v, %v", status, err)
	}
	if runs, err := r.checkRuns("abc123"); err != nil || len(runs) != 2 || runs[0].Output.AnnotationsCount != 1 {
		t.Fatalf("checkRuns = %+v, %v", runs, err)
	}
	if annotations, err := r.checkAnnotations(101); err != nil || len(annotations) != 1 || annotations[0].Path != "lib/foo.ex" {
		t.Fatalf("checkAnnotations = %+v, %v", annotations, err)
	}

	report, err := r.reviewView(ReviewViewOptions{
		PR: 42, Reviewer: "alice", States: "APPROVED,CHANGES_REQUESTED",
		Unresolved: true, NotOutdated: true, Tail: 2, IncludeIDs: true,
	})
	if err != nil || len(report.Reviews) != 1 {
		t.Fatalf("reviewView = %+v, %v", report, err)
	}

	if _, err := r.threadsList(42, true, true); err != nil {
		t.Fatal(err)
	}
	if _, err := r.reviewStart(42, "abc123"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.addComment(AddCommentOptions{PR: 42, ReviewID: "PRR_2", Path: "main.go", Line: "12", Body: "nit", Side: "RIGHT", StartLine: "10", StartSide: "RIGHT"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.submitReview(SubmitOptions{PR: 42, ReviewID: "PRR_2", Event: "APPROVE", Body: "lgtm"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.reply(ReplyOptions{PR: 42, ThreadID: "PRRT_1", ReviewID: "PRR_2", Body: "done"}); err != nil {
		t.Fatal(err)
	}
	got := readLog(t, log)
	wants := []string{
		"repo view --json nameWithOwner",
		"pr list --json number,title,body,author,state,url,isDraft,headRefName,baseRefName,updatedAt --limit 50 --state open -R acme/widgets",
		"pr diff 42 -R acme/widgets --color never",
		"pr view 42 -R acme/widgets --json reviews",
		"pr view 42 -R acme/widgets --json number,title,body,author,state,url,isDraft,headRefName,headRefOid,baseRefName,updatedAt,additions,deletions,changedFiles,commits,labels,assignees,reviewRequests,reviewDecision,mergeable,mergeStateStatus",
		"pr checks 42 -R acme/widgets --json bucket,completedAt,description,event,link,name,startedAt,state,workflow",
		"api repos/acme/widgets/issues/42/timeline?per_page=100",
		"api repos/acme/widgets/pulls/42/comments?per_page=100",
		"api repos/acme/widgets/issues/42/comments?per_page=100",
		"api repos/acme/widgets/commits/abc123/status",
		"api repos/acme/widgets/commits/abc123/check-runs?per_page=100",
		"api repos/acme/widgets/check-runs/101/annotations",
		"pr-review review view -R acme/widgets --pr 42 --reviewer alice --states APPROVED,CHANGES_REQUESTED --unresolved --not_outdated --tail 2 --include-comment-node-id",
		"pr-review threads list -R acme/widgets --pr 42 --unresolved --mine",
		"pr-review review --start -R acme/widgets --pr 42 --commit abc123",
		"pr-review review --add-comment -R acme/widgets --pr 42 --review-id PRR_2 --path main.go --line 12 --body nit --side RIGHT --start-line 10 --start-side RIGHT",
		"pr-review review --submit -R acme/widgets --pr 42 --review-id PRR_2 --event APPROVE --body lgtm",
		"pr-review comments reply -R acme/widgets --pr 42 --thread-id PRRT_1 --body done --review-id PRR_2",
	}
	for _, want := range wants {
		if !strings.Contains(got, want+"\n") {
			t.Errorf("missing command:\nwant: %s\ngot:\n%s", want, got)
		}
	}
}

func TestShortGHDetailKeepsOnlyUsefulParts(t *testing.T) {
	got := shortGHDetail(`gh: Could not approve for pull request review: failed to create review: GraphQL: Review Can not approve your own pull request (addPullRequestReview)`)
	want := "Could not approve for pull request review. Can not approve your own pull request"
	if got != want {
		t.Fatalf("shortGHDetail = %q, want %q", got, want)
	}
	if got := shortGHDetail("gh: could not comment for pull request review"); got != "Could not comment for pull request review" {
		t.Fatalf("shortGHDetail = %q", got)
	}
}

func TestHeaderShowsReviewStatuses(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 140, Height: 40})
	m.view = viewPR
	m.selectedPR = &PR{Number: 42, Title: "Fix parser"}
	m.reviews = []coreReview{
		{State: "PENDING", Author: PRAuthor{Login: "alice"}},
		{State: "APPROVED", Author: PRAuthor{Login: "bob"}},
		{State: "CHANGES_REQUESTED", Author: PRAuthor{Login: "carol"}},
		{State: "COMMENTED", Author: PRAuthor{Login: "dave"}},
	}

	view := m.View()
	for _, want := range []string{"reviews:", "APPROVED", "@bob", "CHANGES_REQUESTED", "@carol", "COMMENTED", "@dave"} {
		if !strings.Contains(view, want) {
			t.Fatalf("header missing %q: %q", want, view)
		}
	}
	if strings.Contains(view, "PENDING") {
		t.Fatalf("pending review should not be shown in header: %q", view)
	}
}

func TestOverviewShowsFullGitHubData(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 140, Height: 40})
	m.view = viewPR
	m.tab = tabOverview
	m.selectedPR = &PR{
		Number: 42, Title: "Fix parser", Body: "Overview body from GitHub",
		Author: PRAuthor{Login: "alice"}, State: "OPEN", URL: "https://github.com/acme/widgets/pull/42",
		HeadRefName: "fix", HeadRefOid: "abc123def456", Additions: 82, Deletions: 1, ChangedFiles: 2,
		Commits:        []PRCommit{{OID: "abc123def456"}},
		Labels:         []PRLabel{{Name: "bug"}},
		Assignees:      []PRAuthor{{Login: "alice"}},
		ReviewRequests: []ReviewRequest{{Login: "bob"}},
		ReviewDecision: "CHANGES_REQUESTED", Mergeable: "MERGEABLE", MergeStateStatus: "DIRTY",
	}
	m.reviews = []coreReview{{State: "APPROVED", Author: PRAuthor{Login: "bob"}}}
	m.checks = []Check{{Name: "Datadog CI Visibility", Bucket: "fail", State: "FAILURE", Description: "coverage below threshold", Link: "https://app.datadoghq.com/ci/pipeline/1"}}
	m.commitStatus = CommitStatus{State: "failure", Statuses: []CommitStatusEntry{{Context: "datadog/coverage", State: "failure", Description: "80% below 90%"}}}
	run := CheckRun{ID: 101, Name: "Datadog CI Visibility", Conclusion: "failure"}
	run.App.Slug = "datadog"
	run.Output.Title = "Coverage gate failed"
	run.Output.Summary = "Coverage dropped below threshold."
	m.checkRuns = []CheckRun{run}
	m.annotations = map[int64][]CheckAnnotation{101: {{Path: "lib/foo.ex", Line: 12, Level: "warning", Title: "Coverage gap", Message: "Branch not covered by tests."}}}
	m.timeline = []TimelineEvent{
		{Event: "reviewed", User: PRAuthor{Login: "bob"}, State: "APPROVED", SubmittedAt: "2026-11-27T10:03:00Z"},
		{Event: "commented", User: PRAuthor{Login: "carol"}, Body: "looks good", CreatedAt: "2026-11-27T10:04:00Z"},
	}
	m.reviewComments = []PostedComment{{Kind: "review", Author: PRAuthor{Login: "alice"}, Path: "main.go", Line: intPtr(12), Body: "posted inline comment", CreatedAt: "2026-11-27T10:04:30Z"}}
	m.issueComments = []PostedComment{{Kind: "issue", Author: PRAuthor{Login: "bob"}, Body: "See https://example.com/notes for details.", CreatedAt: "2026-11-27T10:04:45Z"}}
	m.rebuild()

	view := m.overviewContent()
	for _, want := range []string{
		"Description", "Overview body from GitHub", "MERGEABLE", "DIRTY", "CHANGES REQUESTED",
		"label bug", "assignee @alice", "requested @bob", "checks", "Datadog CI Visibility",
		"coverage below threshold", "Commit statuses", "datadog/coverage", "Check output",
		"Coverage gate failed", "lib/foo.ex:12", "Branch not covered by tests.",
		"Posted comments", "posted inline comment", "See https://example.com/notes",
		"Recent activity", "bob reviewed approved",
	} {
		if !strings.Contains(strings.ToLower(view), strings.ToLower(want)) {
			t.Fatalf("overview missing %q: %q", want, view)
		}
	}
	if strings.Contains(view, "looks good") {
		t.Fatalf("timeline comment duplicated in overview: %q", view)
	}
}

func TestDefaultStatesExcludePending(t *testing.T) {
	if completedStates != "APPROVED,CHANGES_REQUESTED,COMMENTED,DISMISSED" {
		t.Fatalf("default states = %q", completedStates)
	}
}

func TestPrepareReusesExistingPendingReview(t *testing.T) {
	r, log := fakeRunner(t)
	id, err := r.prepareReview(42, "")
	if err != nil {
		t.Fatal(err)
	}
	if id != "PRR_1" {
		t.Fatalf("pending review id = %q", id)
	}
	if got := readLog(t, log); strings.Contains(got, "review --start") {
		t.Fatalf("started a second pending review:\n%s", got)
	}
}

func TestModelLoadsAndNavigates(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 0)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m, _ = step(m, prsMsg{prs: []PR{{Number: 42, Title: "Fix parser", Author: PRAuthor{Login: "alice"}}}})

	if len(m.visiblePRs) != 1 {
		t.Fatalf("visiblePRs = %d", len(m.visiblePRs))
	}
	m, _ = step(m, tea.KeyMsg{Type: tea.KeyDown})
	if m.prCursor != 0 {
		t.Fatalf("cursor moved past single PR: %d", m.prCursor)
	}
	m, _ = step(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.view != viewPR || m.selectedPR == nil || m.selectedPR.Number != 42 {
		t.Fatalf("PR not opened: view=%v selected=%+v", m.view, m.selectedPR)
	}

	m, _ = step(m, detailMsg{
		report: ReviewReport{Reviews: []ReportReview{{
			ID: "PRR_1", State: "PENDING", AuthorLogin: "alice",
			Comments: []ReportComment{{ThreadID: "PRRT_1", Path: "main.go", Line: intPtr(1), Body: "nit"}},
		}}},
		threads:  []ThreadSummary{{ThreadID: "PRRT_1", Path: "main.go"}},
		diff:     "diff --git a/main.go b/main.go\n@@ -1 +1 @@\n-old\n+new\n",
		overview: PR{Number: 42, Title: "Fix parser", Body: "Overview body from GitHub"},
	})

	if m.pendingReviewID != "PRR_1" {
		t.Fatalf("pendingReviewID = %q", m.pendingReviewID)
	}
	if len(m.flat) != 1 {
		t.Fatalf("flat comments = %d", len(m.flat))
	}
	if len(m.threads) != 1 || m.threads[0].ThreadID != "PRRT_1" {
		t.Fatalf("threads = %+v", m.threads)
	}

	if m.tab != tabOverview || m.diffMode != diffSplit {
		t.Fatalf("default review view = tab %v, mode %v", m.tab, m.diffMode)
	}

	m, _ = step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("1")})
	if m.tab != tabOverview {
		t.Fatalf("tab = %v", m.tab)
	}
	overviewView := m.overviewContent()
	if !strings.Contains(overviewView, "Fix parser") || !strings.Contains(overviewView, "Overview body from GitHub") {
		t.Fatalf("overview content = %q", overviewView)
	}

	m, _ = step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
	if m.tab != tabDiff {
		t.Fatalf("tab = %v", m.tab)
	}
	splitView := m.splitContent()
	if !strings.Contains(splitView, "old") || !strings.Contains(splitView, "new") || !strings.Contains(splitView, "│") {
		t.Fatalf("split content = %q", splitView)
	}
	if !strings.Contains(splitView, "   1") {
		t.Fatalf("split gutter missing line numbers: %q", splitView)
	}
	if !strings.Contains(splitView, commentGlyph) {
		t.Fatalf("commented line missing comment emoji: %q", splitView)
	}
	m.moveSplitCursor(1)
	if target, ok := m.selectedDiffTarget(); !ok || target.side != "RIGHT" || target.line != 1 {
		t.Fatalf("default split target = %+v, %v", target, ok)
	}
	m.diffSide = 0
	if target, ok := m.selectedDiffTarget(); !ok || target.side != "LEFT" || target.line != 1 {
		t.Fatalf("left split target = %+v, %v", target, ok)
	}
	m.diffSide = 1
	m, _ = m.openForm(formAddComment)
	if got := m.form.fields[1].value(); got != "main.go" {
		t.Fatalf("prefilled path = %q", got)
	}
	if got := m.form.fields[2].value(); got != "1" {
		t.Fatalf("prefilled line = %q", got)
	}
	if got := m.form.fields[4].value(); got != "RIGHT" {
		t.Fatalf("prefilled side = %q", got)
	}
	m, _ = step(m, tea.KeyMsg{Type: tea.KeyEsc})

	m, _ = step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	if m.diffMode != diffUnified {
		t.Fatalf("diff mode = %v", m.diffMode)
	}
	diffView := m.diffContent()
	if !strings.Contains(diffView, "+new") || !strings.Contains(diffView, "-old") || !strings.Contains(diffView, commentGlyph) {
		t.Fatalf("diff content = %q", diffView)
	}
	if !strings.Contains(diffView, commentGlyph) {
		t.Fatalf("commented line missing comment emoji: %q", diffView)
	}
	if !strings.Contains(diffView, "   1") {
		t.Fatalf("diff gutter missing line numbers: %q", diffView)
	}

	if strings.Contains(m.renderTabs(), "Threads") {
		t.Fatalf("threads tab still rendered: %q", m.renderTabs())
	}
	m, _ = step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	if m.tab != tabDiff || m.confirm.kind != confirmNone {
		t.Fatalf("key 3 changed UI: tab=%v confirm=%+v", m.tab, m.confirm)
	}
}

func TestClickingCommentBubbleViewsComment(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	line := 1
	m.selectedPR = &PR{Number: 42}
	m.report = ReviewReport{Reviews: []ReportReview{{
		Comments: []ReportComment{{Path: "main.go", Line: &line, ThreadID: "PRRT_1", Body: "nice"}},
	}}}
	m.tab = tabDiff
	m.diffMode = diffSplit
	m.diffText = "diff --git a/main.go b/main.go\n@@ -1 +1 @@\n-old\n+new\n"
	m.parseDiff()
	m.rebuild()

	bubbleX := m.splitColumnWidth() + 9
	click := tea.MouseMsg{X: bubbleX, Y: m.viewportTop() + 2, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft}
	m, _ = step(m, click)
	if !m.commentView.open || !strings.Contains(m.renderCommentView(), "nice") {
		t.Fatalf("bubble click did not open comment: view=%+v status=%q", m.commentView, m.status)
	}
}

func TestMouseYOffsetShiftsCommentBubbleClicks(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	line := 1
	m.selectedPR = &PR{Number: 42}
	m.report = ReviewReport{Reviews: []ReportReview{{
		Comments: []ReportComment{{Path: "main.go", Line: &line, ThreadID: "PRRT_1", Body: "nice"}},
	}}}
	m.tab = tabDiff
	m.diffMode = diffSplit
	m.diffText = "diff --git a/main.go b/main.go\n@@ -1 +1 @@\n-old\n+new\n"
	m.parseDiff()
	m.rebuild()
	m.mouseYOffset = 1

	bubbleX := m.splitColumnWidth() + 9
	click := tea.MouseMsg{X: bubbleX, Y: m.viewportTop() + 2 - m.mouseYOffset, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft}
	m, _ = step(m, click)
	if !m.commentView.open || !strings.Contains(m.renderCommentView(), "nice") {
		t.Fatalf("offset bubble click did not open comment: view=%+v status=%q", m.commentView, m.status)
	}
}

func TestThreadOnlyBubbleFetchesComments(t *testing.T) {
	r, log := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.selectedPR = &PR{Number: 42}
	m.tab = tabDiff
	m.diffMode = diffUnified
	m.diffText = "diff --git a/main.go b/main.go\n@@ -23 +23 @@\n-old\n+new\n"
	m.threads = []ThreadSummary{{ThreadID: "PRRT_1", Path: "main.go", Line: intPtr(23)}}
	m.parseDiff()
	m.rebuild()

	bubbleClick := tea.MouseMsg{X: 11, Y: m.viewportTop() + 3, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft}
	m, cmd := step(m, bubbleClick)
	if cmd == nil || m.commentView.open {
		t.Fatalf("thread bubble did not start fetch: open=%v status=%q", m.commentView.open, m.status)
	}
	msg := cmd()
	done, ok := msg.(doneMsg)
	if !ok || done.err != nil {
		t.Fatalf("thread fetch result = %+v err=%v", msg, done.err)
	}
	m, _ = step(m, done)
	view := m.renderCommentView()
	if !m.commentView.open || !strings.Contains(view, "thread body") {
		t.Fatalf("thread comments not shown: view=%+v status=%q", m.commentView, m.status)
	}
	if !strings.Contains(view, "@alice") {
		t.Fatalf("GitHub handle not shown in comment view: %q", view)
	}
	if !strings.Contains(readLog(t, log), "api graphql") {
		t.Fatalf("GraphQL fetch missing from gh log: %s", readLog(t, log))
	}
}

func TestIDsNeverRendered(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	line := 23
	m.pendingReviewID = "PRR_SECRET"
	m.report = ReviewReport{Reviews: []ReportReview{{
		ID: "PRR_SECRET",
		Comments: []ReportComment{{
			ThreadID: "PRRT_SECRET", CommentNodeID: "PRRC_SECRET",
			Path: "main.go", Line: &line, Body: "nice", AuthorLogin: "alice",
		}},
	}}}
	m.threads = []ThreadSummary{{ThreadID: "PRRT_SECRET", Path: "main.go", Line: &line}}
	m.commentView = commentViewState{open: true, threadID: "PRRT_SECRET", comments: []ThreadReply{{Body: "nice"}}}

	views := []string{m.renderCommentView()}
	for _, kind := range []formKind{formAddComment, formReply} {
		form, _ := m.openForm(kind)
		views = append(views, form.renderForm())
	}
	for _, view := range views {
		for _, secret := range []string{"PRR_SECRET", "PRRT_SECRET", "PRRC_SECRET"} {
			if strings.Contains(view, secret) {
				t.Fatalf("%s leaked into rendered UI: %q", secret, view)
			}
		}
	}
}

func TestCommentBoxReply(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.commentView = commentViewState{
		open:     true,
		path:     "main.go",
		line:     23,
		threadID: "PRRT_1",
		comments: []ThreadReply{{AuthorLogin: "alice", Body: "nice"}},
	}

	m, cmd := step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	if cmd == nil || m.form.kind != formReply {
		t.Fatalf("r did not open reply form: form=%v status=%q", m.form.kind, m.status)
	}
	if got := m.formValue("Thread ID"); got != "PRRT_1" {
		t.Fatalf("reply thread ID = %q", got)
	}

	m = newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.commentView = commentViewState{open: true, threadID: "PRRT_2"}
	row := m.commentReplyScreenRow()
	if row < 0 {
		t.Fatal("reply button row not found")
	}
	m, cmd = step(m, tea.MouseMsg{X: 3, Y: row, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if cmd == nil || m.form.kind != formReply || m.formValue("Thread ID") != "PRRT_2" {
		t.Fatalf("reply click failed: form=%v thread=%q", m.form.kind, m.formValue("Thread ID"))
	}

	m = newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.commentView = commentViewState{open: true, threadID: "PRRT_2"}
	row = m.commentReplyScreenRow()
	m, cmd = step(m, tea.MouseMsg{X: 50, Y: row, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if cmd != nil || m.form.kind != formNone || m.commentView.open {
		t.Fatalf("click outside reply button should close overlay: form=%v open=%v cmd=%v", m.form.kind, m.commentView.open, cmd)
	}
}

func TestSyncCommentsKey(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.selectedPR = &PR{Number: 42}
	m.view = viewPR
	m.applySize()

	m, cmd := step(m, tea.KeyMsg{Type: tea.KeyCtrlR})
	if cmd == nil || !m.syncing || !strings.Contains(m.status, "Syncing") {
		t.Fatalf("ctrl+r did not start sync: syncing=%v status=%q", m.syncing, m.status)
	}
	m, _ = step(m, detailMsg{})
	if m.syncing || !strings.Contains(m.status, "synced") {
		t.Fatalf("sync completion status = %q, syncing=%v", m.status, m.syncing)
	}
}

func TestQuitOffersReviewEvents(t *testing.T) {
	for _, tc := range []struct {
		key   string
		event string
	}{
		{"c", "COMMENT"},
		{"a", "APPROVE"},
		{"r", "REQUEST_CHANGES"},
	} {
		t.Run(tc.event, func(t *testing.T) {
			r, log := fakeRunner(t)
			m := newModel(r, 42)
			m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
			m.view = viewPR
			m.selectedPR = &PR{Number: 42, Title: "Fix parser"}
			m.pendingReviewID = "PRR_1"

			m, cmd := step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
			if cmd != nil || m.confirm.kind != confirmQuit {
				t.Fatalf("quit prompt = %+v, cmd=%v", m.confirm, cmd)
			}
			view := m.renderConfirm()
			for _, label := range []string{"Comment", "Approve", "Request changes"} {
				if !strings.Contains(view, label) {
					t.Fatalf("quit prompt missing %q: %q", label, view)
				}
			}
			if !strings.Contains(view, "c/a/r: submit") {
				t.Fatalf("quit prompt missing c/a/r hint: %q", view)
			}

			m, cmd = step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(tc.key)})
			if cmd == nil {
				t.Fatal("review event did not start a submit")
			}
			msg, ok := cmd().(doneMsg)
			if !ok || msg.err != nil || msg.label != "Submit review" {
				t.Fatalf("submit result = %+v", msg)
			}
			m, quitCmd := step(m, msg)
			if quitCmd == nil {
				t.Fatal("submitted review did not quit")
			}
			if _, ok := quitCmd().(tea.QuitMsg); !ok {
				t.Fatalf("quit cmd returned %T", quitCmd())
			}
			if got := readLog(t, log); !strings.Contains(got, "--event "+tc.event) {
				t.Fatalf("missing --event %s in: %s", tc.event, got)
			}
		})
	}
}

func TestNumericKeysDoNothingInQuitPrompt(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.view = viewPR
	m.selectedPR = &PR{Number: 42, Title: "Fix parser"}
	m.pendingReviewID = "PRR_1"

	m, _ = step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	for _, key := range []string{"1", "2", "3"} {
		next, cmd := step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
		if cmd != nil || next.confirm.kind != confirmQuit || next.quitSubmitEvent != "" {
			t.Fatalf("key %q should be a no-op in the quit prompt: confirm=%+v cmd=%v event=%q", key, next.confirm, cmd, next.quitSubmitEvent)
		}
	}
}

func TestReviewSubmitReturnsToPRListWithoutPRArgument(t *testing.T) {
	r, log := fakeRunner(t)
	m := newModel(r, 0)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.view = viewPR
	m.selectedPR = &PR{Number: 42, Title: "Fix parser"}
	m.pendingReviewID = "PRR_1"

	m, _ = step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	m, cmd := step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")})
	if cmd == nil {
		t.Fatal("review event did not start a submit")
	}
	msg, ok := cmd().(doneMsg)
	if !ok || msg.err != nil || msg.label != "Submit review" {
		t.Fatalf("submit result = %+v", msg)
	}
	m, nextCmd := step(m, msg)
	if m.view != viewPRs {
		t.Fatalf("view after submit = %v, want PR list", m.view)
	}
	if m.pendingReviewID != "" || m.quitAfterSubmit || m.quitSubmitEvent != "" {
		t.Fatalf("submit state not cleared: review=%q quit=%v event=%q", m.pendingReviewID, m.quitAfterSubmit, m.quitSubmitEvent)
	}
	if nextCmd == nil {
		t.Fatal("returning to PR list did not refresh it")
	}
	result := nextCmd()
	if _, ok := result.(tea.QuitMsg); ok {
		t.Fatal("submit without a PR argument quit the app")
	}
	prsMsg, ok := result.(prsMsg)
	if !ok || prsMsg.err != nil {
		t.Fatalf("PR list refresh result = %+v", result)
	}
	m, _ = step(m, prsMsg)
	if len(m.prs) != 1 || m.prs[0].Number != 42 {
		t.Fatalf("PR list after submit = %+v", m.prs)
	}
	if got := readLog(t, log); !strings.Contains(got, "pr list --json") {
		t.Fatalf("PR list was not reloaded: %s", got)
	}
}

func TestLKeyIgnoredInPRDetail(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 0)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.view = viewPR
	m.selectedPR = &PR{Number: 42, Title: "Fix parser"}
	m.pendingReviewID = "PRR_1"

	m, cmd := step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("l")})
	if cmd != nil {
		t.Fatalf("l from PR detail returned a command: %v", cmd)
	}
	if m.view != viewPR || m.selectedPR == nil || m.pendingReviewID != "PRR_1" {
		t.Fatalf("l changed PR detail: view=%v selected=%+v review=%q", m.view, m.selectedPR, m.pendingReviewID)
	}
}

func TestQuitPromptLReturnsToPRList(t *testing.T) {
	r, log := fakeRunner(t)
	m := newModel(r, 0)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.view = viewPR
	m.selectedPR = &PR{Number: 42, Title: "Fix parser"}
	m.pendingReviewID = "PRR_1"

	m, _ = step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	if m.confirm.kind != confirmQuit {
		t.Fatalf("q did not open quit prompt: %v", m.confirm.kind)
	}
	if rendered := m.renderConfirm(); !strings.Contains(rendered, "l: back without review") {
		t.Fatalf("quit prompt lost its l hint: %q", rendered)
	}
	m, cmd := step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("l")})
	if m.view != viewPRs || m.selectedPR != nil || m.confirm.kind != confirmNone {
		t.Fatalf("l from quit prompt = view %v selected=%+v confirm=%v, want PR list", m.view, m.selectedPR, m.confirm.kind)
	}
	if cmd == nil {
		t.Fatal("l from quit prompt did not load PR list")
	}
	if _, ok := cmd().(prsMsg); !ok {
		t.Fatal("l from quit prompt did not start a PR list refresh")
	}
	if got := readLog(t, log); strings.Contains(got, "review --submit") {
		t.Fatalf("l submitted a review: %s", got)
	}
}

func TestCtrlCQuitsFromDetailAndList(t *testing.T) {
	r, _ := fakeRunner(t)
	for _, m := range []model{
		newModel(r, 42),
		newModel(r, 0),
	} {
		m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
		if m.selectedPR != nil {
			m.view = viewPR
		}
		_, cmd := step(m, tea.KeyMsg{Type: tea.KeyCtrlC})
		if cmd == nil {
			t.Fatal("ctrl+c did not quit")
		}
		if _, ok := cmd().(tea.QuitMsg); !ok {
			t.Fatal("ctrl+c did not produce tea.QuitMsg")
		}
	}
}

func TestCtrlCCommentsInDiffTab(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.view = viewPR
	m.tab = tabDiff
	m.diffMode = diffSplit
	m.pendingReviewID = "PRR_1"
	m.diffText = "diff --git a/main.go b/main.go\n@@ -1 +1 @@\n-old\n+new\n"
	m.parseDiff()
	m.rebuild()
	m.moveSplitCursor(1)
	m.diffSide = 1

	for _, key := range []tea.KeyMsg{
		{Type: tea.KeyEnter},
		{Type: tea.KeyRunes, Runes: []rune("c")},
	} {
		next, _ := step(m, key)
		if next.form.kind != formNone {
			t.Fatalf("key %q opened form %v, want no comment form", key.String(), next.form.kind)
		}
	}

	next, _ := step(m, tea.KeyMsg{Type: tea.KeyCtrlC})
	if next.form.kind != formAddComment {
		t.Fatalf("ctrl+c opened form %v, want comment form", next.form.kind)
	}
	if got := next.form.fields[1].value(); got != "main.go" {
		t.Fatalf("prefilled path = %q, want main.go", got)
	}
	if got := next.form.fields[2].value(); got != "1" {
		t.Fatalf("prefilled line = %q, want 1", got)
	}
}

func TestArrowKeysMovePRSelection(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 0)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m, _ = step(m, prsMsg{prs: []PR{
		{Number: 101, Title: "First PR", Author: PRAuthor{Login: "alice"}},
		{Number: 102, Title: "Second PR", Author: PRAuthor{Login: "bob"}},
	}})

	selectedLine := func() string {
		plain := ansiEscapeRE.ReplaceAllString(m.prViewport.View(), "")
		for _, line := range strings.Split(plain, "\n") {
			if strings.Contains(line, "▸") {
				return line
			}
		}
		return ""
	}
	if line := selectedLine(); !strings.Contains(line, "#101") {
		t.Fatalf("initial selection = %q", line)
	}

	m, _ = step(m, tea.KeyMsg{Type: tea.KeyDown})
	if line := selectedLine(); !strings.Contains(line, "#102") {
		t.Fatalf("selection after Down = %q", line)
	}
	m, _ = step(m, tea.KeyMsg{Type: tea.KeyUp})
	if line := selectedLine(); !strings.Contains(line, "#101") {
		t.Fatalf("selection after Up = %q", line)
	}
}

func TestOpeningPRFromListShowsLoadingPlaceholder(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 0)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m, _ = step(m, prsMsg{prs: []PR{{Number: 42, Title: "Fix parser", Author: PRAuthor{Login: "alice"}}}})

	m, _ = step(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.view != viewPR || m.selectedPR == nil || m.selectedPR.Number != 42 {
		t.Fatalf("PR not opened: view=%v selected=%+v", m.view, m.selectedPR)
	}
	view := m.renderBase()
	if strings.Contains(view, "No pull request selected.") {
		t.Fatalf("stale empty selection rendered after opening PR: %q", view)
	}
	if !strings.Contains(view, "#42  Fix parser") {
		t.Fatalf("selected PR skeleton missing after opening PR: %q", view)
	}

	direct := newModel(r, 42)
	direct, _ = step(direct, tea.WindowSizeMsg{Width: 100, Height: 30})
	directView := direct.renderBase()
	if !strings.Contains(directView, "Loading PR #42…") {
		t.Fatalf("loading placeholder missing on direct PR launch: %q", directView)
	}
}

func TestNoReviewCommentSubmitIsIgnoredAndReturnsToPRList(t *testing.T) {
	r, log := fakeRunner(t)
	script := filepath.Join(t.TempDir(), "gh-no-comment")
	body := `#!/bin/sh
printf '%s\n' "$*" >> "$GH_LOG"
case "$*" in
  "pr-review review --submit"*) echo "gh: could not comment for pull request review" >&2; exit 1 ;;
  "pr list --json"*) printf '%s\n' '[{"number":42,"title":"Fix parser","author":{"login":"alice"}}]' ;;
  *) echo "unexpected: $*" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	r.Bin = script

	m := newModel(r, 0)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.view = viewPR
	m.selectedPR = &PR{Number: 42, Title: "Fix parser"}
	m.pendingReviewID = "PRR_1"

	m, _ = step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	m, cmd := step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("c")})
	if cmd == nil {
		t.Fatal("review event did not start a submit")
	}
	msg, ok := cmd().(doneMsg)
	if !ok || msg.err == nil {
		t.Fatalf("submit result = %+v, want no-comment error", msg)
	}

	m, nextCmd := step(m, msg)
	if m.err != nil {
		t.Fatalf("no-comment submit treated as failure: %v", m.err)
	}
	if m.status != "No comment to submit" {
		t.Fatalf("status = %q", m.status)
	}
	if m.view != viewPRs || m.selectedPR != nil {
		t.Fatalf("view after no-comment submit = %v selected=%+v, want PR list", m.view, m.selectedPR)
	}
	if nextCmd == nil {
		t.Fatal("returning to PR list did not refresh it")
	}
	result := nextCmd()
	if _, ok := result.(tea.QuitMsg); ok {
		t.Fatal("no-comment submit quit the app")
	}
	prsMsg, ok := result.(prsMsg)
	if !ok || prsMsg.err != nil {
		t.Fatalf("PR list refresh result = %+v", result)
	}
	got := readLog(t, log)
	if !strings.Contains(got, "--event COMMENT") {
		t.Fatalf("COMMENT submit not attempted: %s", got)
	}
}

func TestDiffHasNoSideKeys(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.tab = tabDiff
	m.diffMode = diffSplit
	m.diffSide = 1
	m.selSide = 1
	m, _ = step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("h")})
	if m.diffSide != 1 || m.selSide != 1 {
		t.Fatalf("h changed side: diffSide=%d selSide=%d", m.diffSide, m.selSide)
	}
}

func TestFormTabWrapsOverHiddenField(t *testing.T) {
	fields := []formField{
		hiddenField("Pending review ID", "PRR_1"),
		textField("File path", "", "main.go"),
		choiceField("Diff side", []string{"RIGHT", "LEFT"}, "RIGHT"),
	}
	if got := nextVisibleField(fields, len(fields)-1, 1); got != 1 {
		t.Fatalf("nextVisibleField wrapped to %d, want field 1", got)
	}
}

func TestCtrlVPasteReachesFocusedFormField(t *testing.T) {
	for _, tc := range []struct {
		name  string
		kind  formKind
		focus int
	}{
		{"repo", formRepo, 0},
		{"PR link", formPRLink, 0},
		{"comment body", formAddComment, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, _ := fakeRunner(t)
			m := newModel(r, 42)
			m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
			m, _ = m.openForm(tc.kind)
			if m.form.focus != tc.focus {
				t.Fatalf("focus = %d, want %d", m.form.focus, tc.focus)
			}
			_, cmd := step(m, tea.KeyMsg{Type: tea.KeyCtrlV})
			if cmd == nil {
				t.Fatal("ctrl+v did not start a clipboard paste")
			}
		})
	}
}

func TestBracketedPasteInsertsTextIntoForm(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m, _ = m.openForm(formRepo)
	m.form.fields[0].text.SetValue("")

	text := "owner/other"
	m, _ = step(m, tea.KeyMsg{Type: tea.KeyRunes, Paste: true, Runes: []rune(text)})
	if got := m.form.fields[0].value(); got != text {
		t.Fatalf("pasted repo = %q, want %q", got, text)
	}
	if m.form.kind != formRepo {
		t.Fatalf("paste closed the form: %v", m.form.kind)
	}
}

func TestPastedCommandWordIsTextInForm(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m, _ = m.openForm(formRepo)
	m.form.fields[0].text.SetValue("")

	// Some terminals inject pasted text without Bubble Tea's Paste flag.
	m, _ = step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("enter")})
	if m.form.kind != formRepo {
		t.Fatalf("pasted word closed the form: %v", m.form.kind)
	}
	if got := m.form.fields[0].value(); got != "enter" {
		t.Fatalf("pasted word = %q, want %q", got, "enter")
	}
}

func TestCommentBoxIsSimpleOverlay(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.selectedPR = &PR{Number: 42}
	m.tab = tabDiff
	m.diffMode = diffUnified
	m.diffText = "diff --git a/main.go b/main.go\n@@ -1 +1 @@\n-old\n+new\n"
	m.parseDiff()
	m.diffCursor = 3
	m, _ = m.openForm(formAddComment)
	view := m.View()
	if !strings.Contains(view, "gh-pr-review-tui") {
		t.Fatalf("base view hidden behind overlay: %q", view)
	}
	if !strings.Contains(view, "main.go:1") {
		t.Fatalf("comment location missing: %q", view)
	}
	if strings.Contains(view, "Pending review ID") || strings.Contains(view, "Start side") {
		t.Fatalf("comment box is not simple: %q", view)
	}
	if m.form.focus != 3 {
		t.Fatalf("comment focus = %d", m.form.focus)
	}
}

func TestMouseDragSelectsLineRange(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.selectedPR = &PR{Number: 42}
	m.tab = tabDiff
	m.diffText = "diff --git a/main.go b/main.go\n@@ -1,2 +1,3 @@\n context\n+new1\n+new2\n"
	m.parseDiff()
	m.rebuild()
	top := m.viewportTop()
	press := tea.MouseMsg{X: 60, Y: top + 3, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft}
	m, _ = step(m, press)
	motion := tea.MouseMsg{X: 60, Y: top + 4, Action: tea.MouseActionMotion, Button: tea.MouseButtonLeft}
	m, _ = step(m, motion)
	release := tea.MouseMsg{Action: tea.MouseActionRelease, Button: tea.MouseButtonNone}
	m, _ = step(m, release)
	if !m.inSelectedRange(3) || !m.inSelectedRange(4) {
		t.Fatalf("selected range = %d..%d", m.selAnchor, m.selHead)
	}
	m, _ = m.openForm(formAddComment)
	if got := m.form.fields[2].value(); got != "3" {
		t.Fatalf("line = %q", got)
	}
	if got := m.form.fields[5].value(); got != "2" {
		t.Fatalf("start line = %q", got)
	}
	if got := m.form.fields[4].value(); got != "RIGHT" {
		t.Fatalf("side = %q", got)
	}
}

func TestViewportHeightMatchesClickMapping(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	m.view = viewPR
	m.applySize()
	if m.detailViewport.Height != 24 {
		t.Fatalf("detail viewport height = %d, want 24", m.detailViewport.Height)
	}
	if got := m.viewportBottom(); got != 27 {
		t.Fatalf("detail viewport bottom = %d, want 27", got)
	}

	m.view = viewPRs
	m.applySize()
	if m.prViewport.Height != 25 {
		t.Fatalf("PR viewport height = %d, want 25", m.prViewport.Height)
	}
	if got := m.viewportBottom(); got != 27 {
		t.Fatalf("PR viewport bottom = %d, want 27", got)
	}

	m.filtering = true
	m.applySize()
	if m.prViewport.Height != 24 {
		t.Fatalf("filtered PR viewport height = %d, want 24", m.prViewport.Height)
	}
	if got := m.viewportBottom(); got != 27 {
		t.Fatalf("filtered PR viewport bottom = %d, want 27", got)
	}
}

func TestDiffFilenameFilter(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.view = viewPR
	m.tab = tabDiff
	m.diffMode = diffUnified
	m.diffText = strings.Join([]string{
		"diff --git a/internal/parser.go b/internal/parser.go",
		"@@ -1 +1 @@",
		"-old",
		"+new",
		"diff --git a/README.md b/README.md",
		"@@ -1 +1 @@",
		"-before",
		"+after",
		"diff --git a/docs/README.md b/docs/README.md",
		"@@ -1 +1 @@",
		"-oldnote",
		"+guide",
		"diff --git a/notes.md b/notes.md",
		"@@ -1 +1 @@",
		"-oldnote2",
		"+memo",
	}, "\n") + "\n"

	typeKeys := func(keys string) {
		t.Helper()
		for _, ch := range keys {
			m, _ = step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(string(ch))})
		}
	}

	m, _ = step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	if !m.diffFiltering || m.viewportTop() != 5 {
		t.Fatalf("diff filter did not open: filtering=%v top=%d", m.diffFiltering, m.viewportTop())
	}
	typeKeys("README")
	view := m.diffContent()
	if !strings.Contains(view, "after") || !strings.Contains(view, "guide") ||
		strings.Contains(view, "+new") || strings.Contains(view, "+memo") {
		t.Fatalf("live filter did not isolate README files: %q", view)
	}
	if !strings.Contains(m.renderBase(), "tab → README.md") || strings.Contains(m.renderBase(), "(+1 more)") {
		t.Fatalf("filter preview should show the only matching name: %q", m.renderBase())
	}

	m, _ = step(m, tea.KeyMsg{Type: tea.KeyTab})
	if got := m.diffFilter.Value(); got != "README.md" {
		t.Fatalf("tab completion = %q, want README.md", got)
	}
	m, _ = step(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.diffFiltering || m.viewportTop() != 3 {
		t.Fatalf("diff filter did not close: filtering=%v top=%d", m.diffFiltering, m.viewportTop())
	}
	view = m.diffContent()
	if !strings.Contains(view, "after") || !strings.Contains(view, "guide") ||
		strings.Contains(view, "+new") || strings.Contains(view, "+memo") {
		t.Fatalf("applied filter did not show every README.md file: %q", view)
	}
	if !strings.Contains(m.renderFooter(), "file: README.md") {
		t.Fatalf("footer does not show active filter: %q", m.renderFooter())
	}

	m, _ = step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	m, _ = step(m, tea.KeyMsg{Type: tea.KeyEsc})
	view = m.diffContent()
	if !strings.Contains(view, "+new") || !strings.Contains(view, "+after") ||
		!strings.Contains(view, "+guide") || !strings.Contains(view, "+memo") {
		t.Fatalf("esc did not clear filter: %q", view)
	}
	if strings.Contains(m.renderFooter(), "file:") {
		t.Fatalf("footer still shows filter after clear: %q", m.renderFooter())
	}

	m, _ = step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	typeKeys("m")
	if !strings.Contains(m.renderBase(), "tab → README.md (+1 more)") {
		t.Fatalf("preview did not count other names: %q", m.renderBase())
	}
	m, _ = step(m, tea.KeyMsg{Type: tea.KeyTab})
	if got := m.diffFilter.Value(); got != "README.md" {
		t.Fatalf("first tab completion = %q, want README.md", got)
	}
	m, _ = step(m, tea.KeyMsg{Type: tea.KeyTab})
	if got := m.diffFilter.Value(); got != "notes.md" {
		t.Fatalf("second tab completion = %q, want notes.md", got)
	}
	m, _ = step(m, tea.KeyMsg{Type: tea.KeyShiftTab})
	if got := m.diffFilter.Value(); got != "README.md" {
		t.Fatalf("shift+tab completion = %q, want README.md", got)
	}
	m, _ = step(m, tea.KeyMsg{Type: tea.KeyEsc})
}

func TestDiffFilenameFilterNoMatch(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m.diffText = "diff --git a/main.go b/main.go\n@@ -1 +1 @@\n-old\n+new\n"
	m.diffFilter.SetValue("missing.rs")
	lines := m.parseDiff()
	if len(lines) != 0 {
		t.Fatalf("filtered diff has %d lines: %q", len(lines), lines)
	}
	if got := m.noDiffMessage(); !strings.Contains(got, "No files match filter: missing.rs") {
		t.Fatalf("no-match message = %q", got)
	}
}

func TestDiffFilterMatchesFileNameOnly(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m.diffText = "diff --git a/docs/README.md b/docs/README.md\n@@ -1 +1 @@\n-old\n+guide\n"

	m.diffFilter.SetValue("docs")
	if lines := m.parseDiff(); len(lines) != 0 {
		t.Fatalf("directory component matched: %q", lines)
	}
	m.diffFilter.SetValue("README")
	if lines := m.parseDiff(); len(lines) == 0 {
		t.Fatal("file name did not match")
	}
}

func TestSplitDiffNumbersBlankLines(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.diffText = "diff --git a/main.go b/main.go\n@@ -1,2 +1,3 @@\n+first\n+\n+last\n"
	m.parseDiff()
	rows := strings.Split(m.splitContent(), "\n")
	if len(rows) < 4 {
		t.Fatalf("split rows = %q", rows)
	}
	if !strings.Contains(rows[3], "   2    ") {
		t.Fatalf("blank added line lost its number: %q", rows[3])
	}
}

func TestGutterMarkerStates(t *testing.T) {
	cases := []struct {
		hasComment bool
		active     bool
		want       string
	}{
		{false, false, "   "},
		{false, true, diffSelectedMark + "  "},
		{true, false, " " + diffCommentMark},
		{true, true, diffSelectedMark + diffCommentMark},
	}
	for _, tc := range cases {
		if got := gutterMarker(tc.hasComment, tc.active); got != tc.want {
			t.Fatalf("gutterMarker(%v, %v) = %q, want %q", tc.hasComment, tc.active, got, tc.want)
		}
	}
}

func TestDiffGutterIconsReplaceLineHighlight(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	commentLine := 1
	m.selectedPR = &PR{Number: 42}
	m.report = ReviewReport{Reviews: []ReportReview{{
		Comments: []ReportComment{{Path: "main.go", Line: &commentLine, ThreadID: "PRRT_1", Body: "nice"}},
	}}}
	m.diffText = "diff --git a/main.go b/main.go\n@@ -1,2 +1,2 @@\n-old1\n+new1\n context\n"

	m.diffMode = diffUnified
	m.parseDiff()
	m.rebuild()
	m.diffCursor = 3
	unified := m.diffContent()
	if !strings.Contains(unified, commentGlyph) || !strings.Contains(unified, "▸") {
		t.Fatalf("unified gutter missing selected/comment icons: %q", unified)
	}
	if strings.Contains(unified, "\x1b[48") {
		t.Fatalf("unified diff still paints a line background: %q", unified)
	}

	m.diffMode = diffSplit
	m.parseDiff()
	m.rebuild()
	m.splitCursor = 2
	m.diffSide = 1
	split := m.splitContent()
	if !strings.Contains(split, commentGlyph) || !strings.Contains(split, "▸") {
		t.Fatalf("split gutter missing selected/comment icons: %q", split)
	}
	if strings.Contains(split, "\x1b[48") {
		t.Fatalf("split diff still paints a line background: %q", split)
	}
}

func TestFormSubmitBuildsReply(t *testing.T) {
	r, log := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.selectedPR = &PR{Number: 42}

	m, cmd := m.openForm(formReply)
	if cmd == nil {
		t.Fatal("expected focus command")
	}
	m.form.fields[0].text.SetValue("PRRT_1")
	m.form.fields[1].area.SetValue("done")
	m, cmd = m.submitForm()
	if m.form.kind != formNone || cmd == nil {
		t.Fatal("form did not submit")
	}
	msg := cmd()
	done, ok := msg.(doneMsg)
	if !ok || done.err != nil {
		t.Fatalf("reply result = %+v", msg)
	}
	if got := readLog(t, log); !strings.Contains(got, "pr-review comments reply -R acme/widgets --pr 42 --thread-id PRRT_1 --body done") {
		t.Fatalf("reply command missing: %s", got)
	}
}

func TestPostedInlineCommentAppearsInBubble(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 120, Height: 35})
	m.selectedPR = &PR{Number: 42}
	m.tab = tabDiff
	m.diffMode = diffSplit
	m.diffText = "diff --git a/main.go b/main.go\n@@ -1 +1 @@\n-old\n+new\n"
	m.reviewComments = []PostedComment{{
		Kind: "review", Author: PRAuthor{Login: "alice"}, Path: "main.go",
		Line: intPtr(1), Body: "posted-only body", CreatedAt: "2026-11-27T10:04:30Z",
	}}
	m.parseDiff()
	m.rebuild()

	row := -1
	for i, sr := range m.splitRows {
		if sr.right.path == "main.go" && sr.right.line == 1 {
			row = i
			break
		}
	}
	if row < 0 {
		t.Fatalf("no right-side diff row for main.go:1: %+v", m.splitRows)
	}
	m.splitCursor = row
	m.diffSide = 1
	next, _ := m.openDiffComments()
	m = next.(model)
	view := m.renderCommentView()
	if !m.commentView.open || !strings.Contains(view, "posted-only body") || !strings.Contains(view, "@alice") {
		t.Fatalf("posted comment not shown: open=%v view=%q status=%q", m.commentView.open, view, m.status)
	}
}

func TestOverviewRendersMarkdownDescription(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 0)
	m, _ = step(m, tea.WindowSizeMsg{Width: 120, Height: 30})
	m.view = viewPR
	m.tab = tabOverview
	m.selectedPR = &PR{
		Number: 42,
		Title:  "Fix parser",
		Body: "## Summary\n\n" +
			"| Before | After |\n| --- | --- |\n| old | new |\n\n" +
			"- first\n- second\n",
	}
	m.rebuild()

	plain := ansiEscapeRE.ReplaceAllString(m.overviewContent(), "")
	for _, want := range []string{"Summary", "Before", "After", "old", "new", "• first", "• second", "│"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("rendered description missing %q:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "| --- |") {
		t.Fatalf("markdown table syntax was not rendered:\n%s", plain)
	}
}

func TestOverviewKeepsMediaActionAndLinkTitle(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 0)
	m, _ = step(m, tea.WindowSizeMsg{Width: 120, Height: 30})
	m.view = viewPR
	m.tab = tabOverview
	mediaURL := "https://example.com/cat.jpg"
	linkURL := "https://www.google.com/search?q=cat"
	m.selectedPR = &PR{
		Number: 42,
		Title:  "Cat",
		Body:   `[![cat](` + mediaURL + ` "View Image")](` + linkURL + ` "cat")`,
	}
	m.media = []mediaItem{{URL: mediaURL, Kind: "image"}}

	plain := ansiEscapeRE.ReplaceAllString(m.overviewContent(), "")
	if !strings.Contains(plain, "View Image") {
		t.Fatalf("image link title was dropped:\n%s", plain)
	}
	if got := strings.Count(plain, linkURL); got != 1 {
		t.Fatalf("link URL appears %d times, want once:\n%s", got, plain)
	}
	if !strings.Contains(plain, mediaActionLabel("image")) {
		t.Fatalf("media action was dropped:\n%s", plain)
	}
	if strings.Contains(plain, mediaURL) {
		t.Fatalf("raw media URL still shown:\n%s", plain)
	}
}

func TestMarkdownSelfLabeledLinkAppearsOnce(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 0)
	m, _ = step(m, tea.WindowSizeMsg{Width: 120, Height: 30})
	m.view = viewPR
	m.tab = tabOverview
	m.selectedPR = &PR{Number: 42, Title: "Link", Body: "[www.google.com](https://www.google.com)"}

	plain := ansiEscapeRE.ReplaceAllString(m.overviewContent(), "")
	if got := strings.Count(plain, "https://www.google.com"); got != 1 {
		t.Fatalf("self-labelled URL appears %d times, want once:\n%s", got, plain)
	}
}

func TestOverviewKeepsBareWWWOnceAndMediaActions(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 0)
	m, _ = step(m, tea.WindowSizeMsg{Width: 120, Height: 30})
	m.view = viewPR
	m.tab = tabOverview
	imageURL := "https://github.com/user-attachments/assets/3d33cd9b-0bd9-46ef-98dd-8273f3502c22"
	videoURL := "https://github.com/user-attachments/assets/21c95e5c-0e7d-45d9-89eb-868ae881dafc"
	m.selectedPR = &PR{
		Number: 2,
		Title:  "Dedupe channel tests",
		Body: "web: www.google.com\r\n" +
			`<img width="678" height="452" alt="image" src="` + imageURL + `" />` + "\r\n\r\n" +
			videoURL + "\r\n",
	}
	m.media = []mediaItem{
		{URL: imageURL, Kind: "image"},
		{URL: videoURL, Kind: "video"},
	}

	plain := ansiEscapeRE.ReplaceAllString(m.overviewContent(), "")
	if got := strings.Count(plain, "www.google.com"); got != 1 {
		t.Fatalf("bare www link appears %d times, want once:\n%s", got, plain)
	}
	if strings.Contains(plain, "http://www.google.com") {
		t.Fatalf("bare www link was expanded by GFM autolinking:\n%s", plain)
	}
	for _, label := range []string{mediaActionLabel("image"), mediaActionLabel("video")} {
		if !strings.Contains(plain, label) {
			t.Fatalf("media action %q was dropped:\n%s", label, plain)
		}
	}
	lines := strings.Split(plain, "\n")
	for i, line := range lines {
		if strings.Contains(line, "web: www.google.com") {
			if i+1 >= len(lines) || strings.TrimSpace(lines[i+1]) != mediaActionLabel("image") {
				t.Fatalf("media action is not on its own line after the text:\n%s", plain)
			}
			break
		}
	}
}

func TestFixedWidthLineTruncatesEveryContentLine(t *testing.T) {
	out := fixedWidthLine(footerStyle, "short\n"+strings.Repeat("x", 80), 24)
	lines := strings.Split(out, "\n")
	if len(lines) != 3 {
		t.Fatalf("rendered %d lines, want 2 content rows plus border:\n%s", len(lines), out)
	}
	for i, line := range lines {
		if w := lipgloss.Width(line); w != 24 {
			t.Fatalf("line %d width = %d, want 24: %q", i, w, line)
		}
	}
	if !strings.Contains(out, "…") {
		t.Fatalf("long line was not truncated: %q", out)
	}
}

func TestOverviewLinksAreClickable(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 140, Height: 20})
	m.view = viewPR
	m.tab = tabOverview
	m.selectedPR = &PR{Number: 42, Title: "Fix parser", Body: "Spec: https://example.com/spec."}
	for i := 0; i < 30; i++ {
		m.timeline = append(m.timeline, TimelineEvent{Event: "committed", SHA: "abc123", Message: "commit"})
	}
	m.rebuild()

	content, _ := m.detailContent()
	regions := findLinks(content)
	if len(regions) != 1 || regions[0].url != "https://example.com/spec" {
		t.Fatalf("link regions = %+v", regions)
	}
	region := regions[0]
	m.detailViewport.SetYOffset(2)
	y := m.viewportTop() + region.line - m.detailViewport.YOffset
	if got := m.linkAtOverview(region.start, y); got != region.url {
		t.Fatalf("linkAtOverview = %q, want %q", got, region.url)
	}
	if got := m.linkAtOverview(region.start, y+1); got != "" {
		t.Fatalf("link hitbox leaked to next row: %q", got)
	}
	m.detailViewport.SetYOffset(region.line + 2)
	if got := m.linkAtOverview(region.start, m.viewportTop()+region.line-m.detailViewport.YOffset); got != "" {
		t.Fatalf("scrolled-off link still clickable: %q (line=%d offset=%d y=%d)", got, region.line, m.detailViewport.YOffset, m.viewportTop()+region.line-m.detailViewport.YOffset)
	}
	m.detailViewport.SetYOffset(2)
	_, cmd := m.Update(tea.MouseMsg{X: region.start, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if cmd == nil {
		t.Fatal("clicking an overview link did not return an open command")
	}
}

func TestCommentLinksAreClickable(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 140, Height: 40})
	m.view = viewPR
	m.tab = tabDiff
	m.commentView = commentViewState{
		open: true, path: "main.go", line: 1,
		comments: []ThreadReply{{AuthorLogin: "alice", Body: "Docs at https://example.com/docs.", CreatedAt: "2026-11-27T10:04:00Z"}},
	}
	m.rebuild()

	box := m.renderCommentView()
	regions := findLinks(box)
	if len(regions) != 1 || regions[0].url != "https://example.com/docs" {
		t.Fatalf("link regions = %+v", regions)
	}
	region := regions[0]
	top := m.overlayY(len(strings.Split(box, "\n")), len(strings.Split(m.renderBase(), "\n")))
	y := top + region.line
	if got := m.linkAtComment(region.start, y); got != region.url {
		t.Fatalf("linkAtComment = %q, want %q", got, region.url)
	}
	next, cmd := m.Update(tea.MouseMsg{X: region.start, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if cmd == nil {
		t.Fatal("clicking a comment link did not return an open command")
	}
	if !next.(model).commentView.open {
		t.Fatal("link click should leave the comment overlay open")
	}
}

func TestRepeatedDiffClickKeepsClickedLine(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 120, Height: 35})
	m.view = viewPR
	m.tab = tabDiff
	m.diffMode = diffSplit
	var diff strings.Builder
	diff.WriteString("diff --git a/main.go b/main.go\n@@ -1,30 +1,30 @@\n")
	for i := 1; i <= 30; i++ {
		diff.WriteString("+line " + strconv.Itoa(i) + "\n")
	}
	m.diffText = diff.String()
	m.parseDiff()
	m.rebuild()

	row := m.viewportBottom() - m.viewportTop() - 1
	if row >= len(m.splitRows) {
		t.Fatalf("not enough diff rows: row=%d rows=%d", row, len(m.splitRows))
	}
	click := tea.MouseMsg{X: m.splitColumnWidth() + 12, Y: m.viewportTop() + row, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft}
	m, _ = step(m, click)
	offset := m.detailViewport.YOffset
	if m.splitCursor != row {
		t.Fatalf("first click selected row %d, want %d", m.splitCursor, row)
	}
	m.lastClickRow = -1 // avoid the intentional double-click-to-comment path
	m, _ = step(m, click)
	if m.splitCursor != row {
		t.Fatalf("second click selected row %d, want %d", m.splitCursor, row)
	}
	if m.detailViewport.YOffset != offset {
		t.Fatalf("second click scrolled from %d to %d", offset, m.detailViewport.YOffset)
	}
}

func TestLaunchListsReviewRequestedPRs(t *testing.T) {
	r, log := fakeRunner(t)
	r.State = "all"
	r.Search = reviewRequestedSearch
	m := newModel(r, 0)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	cmd := m.loadPRs()
	if cmd == nil {
		t.Fatal("launch did not queue a PR list load")
	}
	if _, ok := cmd().(prsMsg); !ok {
		t.Fatal("PR list load returned an unexpected message")
	}

	want := "pr list --json number,title,body,author,state,url,isDraft,headRefName,baseRefName,updatedAt --limit 50 --state all --search review-requested:@me -R acme/widgets\n"
	if got := readLog(t, log); !strings.Contains(got, want) {
		t.Fatalf("review-requested list command missing:\nwant: %s\ngot:\n%s", want, got)
	}
}

func TestPRListFooterNamesScopes(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 0)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	footer := m.renderFooter()
	for _, want := range []string{"a all PRs", "o open PRs"} {
		if !strings.Contains(footer, want) {
			t.Fatalf("footer missing %q: %q", want, footer)
		}
	}
}

func TestPRDetailFooterOrder(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 0)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.view = viewPR
	m.selectedPR = &PR{Number: 42}
	for _, tab := range []tabKind{tabOverview, tabDiff} {
		m.tab = tab
		footer := ansiEscapeRE.ReplaceAllString(m.renderFooter(), "")
		for _, unwanted := range []string{"l list", "t start"} {
			if strings.Contains(footer, unwanted) {
				t.Fatalf("tab %d footer still shows %q: %q", tab, unwanted, footer)
			}
		}
		want := "w browser • q " + m.quitHint()
		if !strings.Contains(footer, want) || !strings.HasSuffix(footer, "q "+m.quitHint()) {
			t.Fatalf("tab %d footer should end with %q: %q", tab, want, footer)
		}
	}
}

func TestHelpScrollsAndAligns(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 0)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 12})
	m, _ = step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("?")})
	if !m.help {
		t.Fatal("? did not open help")
	}
	before := m.renderHelp()
	m, _ = step(m, tea.KeyMsg{Type: tea.KeyDown})
	if m.helpScroll <= 0 {
		t.Fatalf("down did not scroll help: scroll=%d max=%d", m.helpScroll, m.helpMaxScroll())
	}
	if m.renderHelp() == before {
		t.Fatal("scrolling help did not change the rendered window")
	}

	quitCol, refreshCol := -1, -1
	for _, line := range m.helpLines() {
		plain := ansiEscapeRE.ReplaceAllString(line, "")
		if strings.Contains(plain, "quit (PR detail") {
			quitCol = strings.Index(plain, "quit")
		}
		if strings.Contains(plain, "refresh") {
			refreshCol = strings.Index(plain, "refresh")
		}
	}
	if quitCol < 0 || quitCol != refreshCol {
		t.Fatalf("help columns are not aligned: quit=%d refresh=%d", quitCol, refreshCol)
	}
}

func TestHelpOmitsRemovedShortcuts(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 0)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 60})
	m, _ = step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("?")})
	view := ansiEscapeRE.ReplaceAllString(m.renderHelp(), "")
	for _, unwanted := range []string{"F5", "start / resume pending review", "back to PR list without reviewing"} {
		if strings.Contains(view, unwanted) {
			t.Fatalf("help still shows %q: %q", unwanted, view)
		}
	}
	if !strings.Contains(view, "q modal: c/a/r submit • l back without review • q cancel") {
		t.Fatalf("help should explain the q modal: %q", view)
	}
	if strings.Contains(view, "REQUEST_CHANGES") || !strings.Contains(view, "REQUEST CHANGES") {
		t.Fatalf("help should spell out REQUEST CHANGES: %q", view)
	}
}

func TestTKeyIgnoredInPRDetail(t *testing.T) {
	r, log := fakeRunner(t)
	m := newModel(r, 0)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.view = viewPR
	m.selectedPR = &PR{Number: 42}

	m, cmd := step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("t")})
	if cmd != nil {
		t.Fatalf("t from PR detail returned a command: %v", cmd)
	}
	if _, err := os.Stat(log); err == nil {
		if got := readLog(t, log); strings.Contains(got, "review --start") {
			t.Fatalf("t started a pending review: %s", got)
		}
	}
}

func TestCommentViewHintOmitsLinkPrompt(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.commentView = commentViewState{
		open:     true,
		path:     "main.go",
		line:     12,
		threadID: "PRRT_1",
		comments: []ThreadReply{{AuthorLogin: "alice", Body: "see https://example.com"}},
	}
	view := ansiEscapeRE.ReplaceAllString(m.renderCommentView(), "")
	if strings.Contains(view, "click links to open") {
		t.Fatalf("comment view bottom still prompts for links: %q", view)
	}
	if !strings.Contains(view, "click or esc/enter to close") {
		t.Fatalf("comment view lost its close hint: %q", view)
	}
}

func TestPRListScopeKeys(t *testing.T) {
	cases := []struct {
		key    string
		state  string
		search string
		status string
	}{
		{"a", "all", "", "Listing all PRs…"},
		{"o", "open", "", "Listing open PRs…"},
		{"m", "all", reviewRequestedSearch, "Listing my reviews…"},
		{"y", "open", myPRsSearch, "Listing my open PRs…"},
	}
	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			r, log := fakeRunner(t)
			r.Search = reviewRequestedSearch
			m := newModel(r, 0)
			m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})

			m, cmd := step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(tc.key)})
			if cmd == nil {
				t.Fatalf("key %q did not reload the PR list", tc.key)
			}
			if m.r.State != tc.state || m.r.Search != tc.search {
				t.Fatalf("scope after %q = state %q search %q", tc.key, m.r.State, m.r.Search)
			}
			if m.status != tc.status {
				t.Fatalf("status after %q = %q, want %q", tc.key, m.status, tc.status)
			}
			if _, ok := cmd().(prsMsg); !ok {
				t.Fatal("scope change returned an unexpected message")
			}
			if tc.search != "" {
				if got := readLog(t, log); !strings.Contains(got, "--search "+tc.search) {
					t.Fatalf("search filter missing from command:\n%s", got)
				}
			}
		})
	}
}

func TestOpenPRLinkForm(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 0)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	m, _ = step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("p")})
	if m.form.kind != formPRLink {
		t.Fatalf("p did not open the PR link form: %+v", m.form)
	}
	view := m.renderForm()
	if !strings.Contains(view, "enter: open • esc: cancel") || strings.Contains(view, "ctrl+s") {
		t.Fatalf("PR link form should only offer enter and esc: %q", view)
	}

	ctrlSModel, cmd := m.handleFormKey(tea.KeyMsg{Type: tea.KeyCtrlS})
	ctrlS := ctrlSModel.(model)
	if ctrlS.form.kind != formPRLink || cmd != nil {
		t.Fatalf("ctrl+s should not submit the PR link form: form=%v cmd=%v", ctrlS.form.kind, cmd)
	}

	m.form.fields[0].text.SetValue("https://github.com/owner/other/pull/7")
	next, cmd := m.submitForm()
	if next.form.kind != formNone || next.view != viewPR || next.selectedPR == nil {
		t.Fatalf("PR link not opened: form=%v view=%v selected=%+v", next.form.kind, next.view, next.selectedPR)
	}
	if next.selectedPR.Number != 7 || next.r.Repo != "owner/other" {
		t.Fatalf("PR link parsed as repo=%q pr=%d", next.r.Repo, next.selectedPR.Number)
	}
	if cmd == nil {
		t.Fatal("opening a PR link did not queue a detail load")
	}

	m.form.fields[0].text.SetValue("nope")
	invalid, _ := m.submitForm()
	if invalid.form.kind != formPRLink {
		t.Fatalf("invalid PR input closed the form: %+v", invalid.form)
	}
}

func TestRepoFormOnlyEnterAndEsc(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 0)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	m, _ = step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("R")})
	if m.form.kind != formRepo {
		t.Fatalf("R did not open the repo form: %+v", m.form)
	}
	view := m.renderForm()
	if !strings.Contains(view, "enter: apply • esc: cancel") || strings.Contains(view, "ctrl+s") {
		t.Fatalf("repo form should only offer enter and esc: %q", view)
	}

	ctrlSModel, cmd := m.handleFormKey(tea.KeyMsg{Type: tea.KeyCtrlS})
	ctrlS := ctrlSModel.(model)
	if ctrlS.form.kind != formRepo || cmd != nil {
		t.Fatalf("ctrl+s should not submit the repo form: form=%v cmd=%v", ctrlS.form.kind, cmd)
	}
	tabModel, cmd := m.handleFormKey(tea.KeyMsg{Type: tea.KeyTab})
	tab := tabModel.(model)
	if tab.form.focus != m.form.focus || cmd != nil {
		t.Fatalf("tab should not move focus in the repo form: focus=%d cmd=%v", tab.form.focus, cmd)
	}

	m.form.fields[0].text.SetValue("owner/newrepo")
	next, cmd := m.submitForm()
	if next.form.kind != formNone || next.r.Repo != "owner/newrepo" || cmd == nil {
		t.Fatalf("repo not applied: form=%v repo=%q cmd=%v", next.form.kind, next.r.Repo, cmd)
	}

	m, _ = step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("R")})
	m, _ = step(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.form.kind != formNone {
		t.Fatalf("esc did not cancel the repo form: %+v", m.form)
	}
}

func TestJKKeysAreNotCommands(t *testing.T) {
	r, _ := fakeRunner(t)
	m := newModel(r, 0)
	m, _ = step(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m, _ = step(m, prsMsg{prs: []PR{
		{Number: 41, Title: "First", Author: PRAuthor{Login: "alice"}},
		{Number: 42, Title: "Second", Author: PRAuthor{Login: "alice"}},
	}})

	for _, key := range []string{"j", "k"} {
		m, _ = step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
		if m.prCursor != 0 {
			t.Fatalf("key %q moved the PR cursor to %d", key, m.prCursor)
		}
	}

	m, _ = step(m, tea.KeyMsg{Type: tea.KeyEnter})
	m, _ = step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
	m.tab = tabDiff
	m.diffLines = []diffLineMeta{
		{path: "main.go", line: 1, side: "RIGHT", comment: true},
		{path: "main.go", line: 2, side: "RIGHT", comment: true},
	}
	for _, key := range []string{"j", "k"} {
		m, _ = step(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
		if m.diffCursor != 0 {
			t.Fatalf("key %q moved the diff cursor to %d", key, m.diffCursor)
		}
	}
}
