package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// ghRunner is the only place that shells out. Keeping it small makes it easy
// to point the TUI at a fake `gh` binary in tests.
type ghRunner struct {
	Bin   string
	Repo  string
	Limit int
	State string // open, closed, all
}

// PR mirrors the subset of `gh pr list --json` fields the TUI needs.
type PR struct {
	Number           int             `json:"number"`
	Title            string          `json:"title"`
	Body             string          `json:"body"`
	Author           PRAuthor        `json:"author"`
	State            string          `json:"state"`
	URL              string          `json:"url"`
	IsDraft          bool            `json:"isDraft"`
	HeadRefName      string          `json:"headRefName"`
	HeadRefOid       string          `json:"headRefOid"`
	BaseRefName      string          `json:"baseRefName"`
	UpdatedAt        string          `json:"updatedAt"`
	Additions        int             `json:"additions"`
	Deletions        int             `json:"deletions"`
	ChangedFiles     int             `json:"changedFiles"`
	Commits          []PRCommit      `json:"commits"`
	Labels           []PRLabel       `json:"labels"`
	Assignees        []PRAuthor      `json:"assignees"`
	ReviewRequests   []ReviewRequest `json:"reviewRequests"`
	ReviewDecision   string          `json:"reviewDecision"`
	Mergeable        string          `json:"mergeable"`
	MergeStateStatus string          `json:"mergeStateStatus"`
}

type PRAuthor struct {
	Login string `json:"login"`
}

type PRLabel struct {
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description"`
}

type PRCommit struct {
	OID             string `json:"oid"`
	MessageHeadline string `json:"messageHeadline"`
	CommittedDate   string `json:"committedDate"`
}

type ReviewRequest struct {
	Login string `json:"login"`
	Name  string `json:"name"`
}

type Check struct {
	Name        string `json:"name"`
	State       string `json:"state"`
	Bucket      string `json:"bucket"`
	Workflow    string `json:"workflow"`
	Description string `json:"description"`
	Link        string `json:"link"`
	StartedAt   string `json:"startedAt"`
	CompletedAt string `json:"completedAt"`
}

type CommitStatus struct {
	State    string              `json:"state"`
	Statuses []CommitStatusEntry `json:"statuses"`
}

type CommitStatusEntry struct {
	Context     string `json:"context"`
	State       string `json:"state"`
	Description string `json:"description"`
	TargetURL   string `json:"target_url"`
	CreatedAt   string `json:"created_at"`
}

type CheckRun struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Status      string `json:"status"`
	Conclusion  string `json:"conclusion"`
	StartedAt   string `json:"started_at"`
	CompletedAt string `json:"completed_at"`
	HTMLURL     string `json:"html_url"`
	App         struct {
		Name string `json:"name"`
		Slug string `json:"slug"`
	} `json:"app"`
	Output struct {
		Title            string `json:"title"`
		Summary          string `json:"summary"`
		Text             string `json:"text"`
		AnnotationsCount int    `json:"annotations_count"`
	} `json:"output"`
}

type CheckAnnotation struct {
	Path    string `json:"path"`
	Line    int    `json:"line"`
	Level   string `json:"annotation_level"`
	Title   string `json:"title"`
	Message string `json:"message"`
}

type TimelineEvent struct {
	Event       string   `json:"event"`
	CreatedAt   string   `json:"created_at"`
	SubmittedAt string   `json:"submitted_at"`
	User        PRAuthor `json:"user"`
	Actor       PRAuthor `json:"actor"`
	Label       struct {
		Name string `json:"name"`
	} `json:"label"`
	Body     string `json:"body"`
	State    string `json:"state"`
	CommitID string `json:"commit_id"`
	SHA      string `json:"sha"`
	Message  string `json:"message"`
	HTMLURL  string `json:"html_url"`
}

// PostedComment is a comment already published on GitHub, fetched from the
// REST API instead of the review extension. Kind is "review" for inline diff
// comments and "issue" for PR conversation comments.
type PostedComment struct {
	Kind         string   `json:"-"`
	Author       PRAuthor `json:"user"`
	Body         string   `json:"body"`
	CreatedAt    string   `json:"created_at"`
	Path         string   `json:"path"`
	Line         *int     `json:"line"`
	OriginalLine *int     `json:"original_line"`
	Side         string   `json:"side"`
}

type ReviewReport struct {
	Reviews []ReportReview `json:"reviews"`
}

type ReportReview struct {
	ID          string          `json:"id"`
	State       string          `json:"state"`
	Body        string          `json:"body"`
	SubmittedAt string          `json:"submitted_at"`
	AuthorLogin string          `json:"author_login"`
	Comments    []ReportComment `json:"comments"`
}

type ReportComment struct {
	ThreadID       string        `json:"thread_id"`
	CommentNodeID  string        `json:"comment_node_id"`
	Path           string        `json:"path"`
	Line           *int          `json:"line"`
	AuthorLogin    string        `json:"author_login"`
	Body           string        `json:"body"`
	CreatedAt      string        `json:"created_at"`
	IsResolved     bool          `json:"is_resolved"`
	IsOutdated     bool          `json:"is_outdated"`
	ThreadComments []ThreadReply `json:"thread_comments"`
}

type ThreadReply struct {
	CommentNodeID string   `json:"comment_node_id"`
	AuthorLogin   string   `json:"author_login"`
	Author        PRAuthor `json:"author"`
	Body          string   `json:"body"`
	CreatedAt     string   `json:"created_at"`
}

// Login returns the GitHub handle from either the extension's flattened field
// or GraphQL's nested author object.
func (r ThreadReply) Login() string {
	if r.AuthorLogin != "" {
		return r.AuthorLogin
	}
	return r.Author.Login
}

type ThreadSummary struct {
	ThreadID   string `json:"threadId"`
	IsResolved bool   `json:"isResolved"`
	ResolvedBy string `json:"resolvedBy"`
	UpdatedAt  string `json:"updatedAt"`
	Path       string `json:"path"`
	Line       *int   `json:"line"`
	IsOutdated bool   `json:"isOutdated"`
}

type ReviewViewOptions struct {
	PR          int
	Reviewer    string
	States      string
	Unresolved  bool
	NotOutdated bool
	Tail        int
	IncludeIDs  bool
}

type AddCommentOptions struct {
	PR        int
	ReviewID  string
	Path      string
	Line      string
	Body      string
	Side      string
	StartLine string
	StartSide string
}

type SubmitOptions struct {
	PR       int
	ReviewID string
	Event    string
	Body     string
}

type ReplyOptions struct {
	PR       int
	ThreadID string
	ReviewID string
	Body     string
}

var (
	ghErrorExitRE    = regexp.MustCompile(`(?i)^exit status \d+:?$`)
	ghErrorNoiseRE   = regexp.MustCompile(`(?i)^(?:gh|error|failed to create review|graphql)$`)
	ghErrorSuffixRE  = regexp.MustCompile(`\s*\([^)]+\)$`)
	ghErrorReviewRE  = regexp.MustCompile(`(?i)^review\s+`)
	ghErrorUsageRE   = regexp.MustCompile(`(?i)^(?:usage|flags?|global flags?|examples?):`)
	ghErrorSeeHelpRE = regexp.MustCompile(`(?i)^(?:see |run '?gh)`)
)

// shortGHDetail keeps the useful tail of extension errors. GitHub CLI failures
// often include the invoked command, usage text, and GraphQL plumbing; users
// only need the operation that failed and the reason it failed.
func shortGHDetail(detail string) string {
	lines := make([]string, 0, 2)
	for _, raw := range strings.Split(strings.TrimSpace(detail), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if ghErrorUsageRE.MatchString(line) || ghErrorSeeHelpRE.MatchString(line) {
			break
		}
		if ghErrorExitRE.MatchString(line) {
			continue
		}
		if strings.HasPrefix(strings.ToLower(line), "gh ") {
			if i := strings.Index(line, ": "); i >= 0 {
				line = strings.TrimSpace(line[i+2:])
			}
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "gh:"))
		if line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return "Command failed"
	}
	if len(lines) > 2 {
		lines = lines[len(lines)-2:]
	}

	var parts []string
	for _, line := range lines {
		for _, part := range strings.Split(line, ": ") {
			part = strings.TrimSuffix(strings.TrimSpace(part), ".")
			if part == "" || ghErrorNoiseRE.MatchString(part) {
				continue
			}
			part = ghErrorSuffixRE.ReplaceAllString(part, "")
			if ghErrorReviewRE.MatchString(part) && strings.Contains(strings.ToLower(part), "own pull request") {
				part = ghErrorReviewRE.ReplaceAllString(part, "")
			}
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return "Command failed"
	}
	if len(parts) > 2 {
		parts = []string{parts[0], parts[len(parts)-1]}
	}
	out := strings.Join(parts, ". ")
	runes := []rune(out)
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

func (r ghRunner) run(args ...string) ([]byte, error) {
	cmd := exec.Command(r.Bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = strings.TrimSpace(stdout.String())
		}
		if detail == "" {
			detail = err.Error()
		}
		return stdout.Bytes(), fmt.Errorf("%s", shortGHDetail(detail))
	}
	return stdout.Bytes(), nil
}

func (r ghRunner) runJSON(args []string, target any) error {
	raw, err := r.run(args...)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return fmt.Errorf("decode output of `gh %s`: %w", strings.Join(args, " "), err)
	}
	return nil
}

func (r ghRunner) selector(pr int) []string {
	args := make([]string, 0, 4)
	if r.Repo != "" {
		args = append(args, "-R", r.Repo)
	}
	if pr > 0 {
		args = append(args, "--pr", strconv.Itoa(pr))
	}
	return args
}

// prDiff returns the raw patch for a PR. Core `gh pr` commands take the PR as
// a positional argument (unlike the pr-review extension, which accepts --pr).
// Color is disabled so the TUI can apply its own predictable highlighting.
func (r ghRunner) prDiff(pr int) (string, error) {
	args := []string{"pr", "diff", strconv.Itoa(pr)}
	if r.Repo != "" {
		args = append(args, "-R", r.Repo)
	}
	args = append(args, "--color", "never")
	raw, err := r.run(args...)
	return string(raw), err
}

func (r ghRunner) openPRWeb(pr int) error {
	args := []string{"pr", "view", strconv.Itoa(pr), "--web"}
	if r.Repo != "" {
		args = append(args, "-R", r.Repo)
	}
	_, err := r.run(args...)
	return err
}

func (r ghRunner) detectRepo() (string, error) {
	var out struct {
		NameWithOwner string `json:"nameWithOwner"`
	}
	if err := r.runJSON([]string{"repo", "view", "--json", "nameWithOwner"}, &out); err != nil {
		return "", err
	}
	return out.NameWithOwner, nil
}

func (r ghRunner) listPRs() ([]PR, error) {
	args := []string{
		"pr", "list",
		"--json", "number,title,body,author,state,url,isDraft,headRefName,baseRefName,updatedAt",
		"--limit", strconv.Itoa(r.Limit),
		"--state", r.State,
	}
	if r.Repo != "" {
		args = append(args, "-R", r.Repo)
	}
	var prs []PR
	if err := r.runJSON(args, &prs); err != nil {
		return nil, err
	}
	return prs, nil
}

func (r ghRunner) reviewView(o ReviewViewOptions) (ReviewReport, error) {
	args := append([]string{"pr-review", "review", "view"}, r.selector(o.PR)...)
	if o.Reviewer != "" {
		args = append(args, "--reviewer", o.Reviewer)
	}
	if o.States != "" {
		args = append(args, "--states", o.States)
	}
	if o.Unresolved {
		args = append(args, "--unresolved")
	}
	if o.NotOutdated {
		args = append(args, "--not_outdated")
	}
	if o.Tail > 0 {
		args = append(args, "--tail", strconv.Itoa(o.Tail))
	}
	if o.IncludeIDs {
		args = append(args, "--include-comment-node-id")
	}
	var report ReviewReport
	if err := r.runJSON(args, &report); err != nil {
		return report, err
	}
	return report, nil
}

func (r ghRunner) threadsList(pr int, unresolved, mine bool) ([]ThreadSummary, error) {
	args := append([]string{"pr-review", "threads", "list"}, r.selector(pr)...)
	if unresolved {
		args = append(args, "--unresolved")
	}
	if mine {
		args = append(args, "--mine")
	}
	var threads []ThreadSummary
	if err := r.runJSON(args, &threads); err != nil {
		return nil, err
	}
	return threads, nil
}

const threadCommentsQuery = `query($id: ID!){ node(id: $id) { ... on PullRequestReviewThread { comments(first: 100) { nodes { comment_node_id: id author { login } body createdAt } } } } }`

type threadCommentsResponse struct {
	Data struct {
		Node struct {
			Comments struct {
				Nodes []ThreadReply `json:"nodes"`
			} `json:"comments"`
		} `json:"node"`
	} `json:"data"`
}

// threadComments fetches the bodies for a thread. The extension's threads
// list only returns metadata, so pending review comments need GraphQL.
func (r ghRunner) threadComments(threadID string) ([]ThreadReply, error) {
	raw, err := r.run("api", "graphql", "-f", "query="+threadCommentsQuery, "-f", "id="+threadID)
	if err != nil {
		return nil, err
	}
	var resp threadCommentsResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("decode thread comments: %w", err)
	}
	return resp.Data.Node.Comments.Nodes, nil
}

// prOverview fetches the PR title, description, and metadata shown on the
// Overview tab.
func (r ghRunner) prOverview(pr int) (PR, error) {
	args := []string{"pr", "view", strconv.Itoa(pr)}
	if r.Repo != "" {
		args = append(args, "-R", r.Repo)
	}
	args = append(args, "--json", "number,title,body,author,state,url,isDraft,headRefName,headRefOid,baseRefName,updatedAt,additions,deletions,changedFiles,commits,labels,assignees,reviewRequests,reviewDecision,mergeable,mergeStateStatus")
	var out PR
	if err := r.runJSON(args, &out); err != nil {
		return out, err
	}
	return out, nil
}

func (r ghRunner) repoAPI() (string, error) {
	if strings.TrimSpace(r.Repo) == "" {
		return "", fmt.Errorf("no repository selected")
	}
	return "repos/" + strings.TrimSpace(r.Repo), nil
}

// prChecks uses gh's built-in check summary. gh exits 8 while checks are
// pending, but still prints JSON, so a valid payload is accepted in that case.
func (r ghRunner) prChecks(pr int) ([]Check, error) {
	args := []string{"pr", "checks", strconv.Itoa(pr)}
	if r.Repo != "" {
		args = append(args, "-R", r.Repo)
	}
	args = append(args, "--json", "bucket,completedAt,description,event,link,name,startedAt,state,workflow")
	raw, runErr := r.run(args...)
	var checks []Check
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &checks); err == nil {
			return checks, nil
		}
	}
	if runErr != nil {
		detail := strings.ToLower(runErr.Error())
		if strings.Contains(detail, "no checks reported") || strings.Contains(detail, "checks pending") {
			return []Check{}, nil
		}
		return nil, runErr
	}
	return checks, nil
}

func (r ghRunner) prTimeline(pr int) ([]TimelineEvent, error) {
	repo, err := r.repoAPI()
	if err != nil {
		return nil, err
	}
	var out []TimelineEvent
	args := []string{"api", fmt.Sprintf("%s/issues/%d/timeline?per_page=100", repo, pr)}
	if err := r.runJSON(args, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// prReviewComments returns posted inline comments, including comments that the
// review extension's completed-state filter does not report.
func (r ghRunner) prReviewComments(pr int) ([]PostedComment, error) {
	repo, err := r.repoAPI()
	if err != nil {
		return nil, err
	}
	var out []PostedComment
	args := []string{"api", fmt.Sprintf("%s/pulls/%d/comments?per_page=100", repo, pr)}
	if err := r.runJSON(args, &out); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Kind = "review"
	}
	return out, nil
}

// prIssueComments returns comments posted in the PR conversation rather than
// on a diff line.
func (r ghRunner) prIssueComments(pr int) ([]PostedComment, error) {
	repo, err := r.repoAPI()
	if err != nil {
		return nil, err
	}
	var out []PostedComment
	args := []string{"api", fmt.Sprintf("%s/issues/%d/comments?per_page=100", repo, pr)}
	if err := r.runJSON(args, &out); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Kind = "issue"
	}
	return out, nil
}

// openURL hands an HTTP(S) URL to the desktop opener.
func (r ghRunner) openURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("invalid link %q", raw)
	}
	var lastErr error
	for _, candidate := range []struct {
		bin  string
		args []string
	}{
		{"xdg-open", []string{u.String()}},
		{"gio", []string{"open", u.String()}},
	} {
		if _, err := exec.LookPath(candidate.bin); err != nil {
			continue
		}
		cmd := exec.Command(candidate.bin, candidate.args...)
		if err := cmd.Run(); err == nil {
			return nil
		} else {
			lastErr = err
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no URL opener found")
	}
	return lastErr
}

func (r ghRunner) commitStatuses(ref string) (CommitStatus, error) {
	repo, err := r.repoAPI()
	if err != nil {
		return CommitStatus{}, err
	}
	var out CommitStatus
	args := []string{"api", fmt.Sprintf("%s/commits/%s/status", repo, url.PathEscape(ref))}
	if err := r.runJSON(args, &out); err != nil {
		return out, err
	}
	return out, nil
}

func (r ghRunner) checkRuns(ref string) ([]CheckRun, error) {
	repo, err := r.repoAPI()
	if err != nil {
		return nil, err
	}
	var out struct {
		CheckRuns []CheckRun `json:"check_runs"`
	}
	args := []string{"api", fmt.Sprintf("%s/commits/%s/check-runs?per_page=100", repo, url.PathEscape(ref))}
	if err := r.runJSON(args, &out); err != nil {
		return nil, err
	}
	return out.CheckRuns, nil
}

func (r ghRunner) checkAnnotations(id int64) ([]CheckAnnotation, error) {
	repo, err := r.repoAPI()
	if err != nil {
		return nil, err
	}
	var out []CheckAnnotation
	args := []string{"api", fmt.Sprintf("%s/check-runs/%d/annotations", repo, id)}
	if err := r.runJSON(args, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r ghRunner) reviewStart(pr int, commit string) (string, error) {
	args := append([]string{"pr-review", "review", "--start"}, r.selector(pr)...)
	if commit != "" {
		args = append(args, "--commit", commit)
	}
	raw, err := r.run(args...)
	return string(raw), err
}

// coreReview mirrors the fields from `gh pr view --json reviews` needed to
// recover a pending review. The pr-review extension's `review view` command
// rejects PENDING states, so this core command fills that gap.
type coreReview struct {
	ID     string   `json:"id"`
	State  string   `json:"state"`
	Author PRAuthor `json:"author"`
}

// prReviews returns the review states shown in the header. PENDING reviews are
// included so they can also be reused when starting a new review.
func (r ghRunner) prReviews(pr int) ([]coreReview, error) {
	args := []string{"pr", "view", strconv.Itoa(pr)}
	if r.Repo != "" {
		args = append(args, "-R", r.Repo)
	}
	args = append(args, "--json", "reviews")
	var out struct {
		Reviews []coreReview `json:"reviews"`
	}
	if err := r.runJSON(args, &out); err != nil {
		return nil, err
	}
	return out.Reviews, nil
}

func (r ghRunner) findPendingReview(pr int) (string, error) {
	reviews, err := r.prReviews(pr)
	if err != nil {
		return "", err
	}
	for _, rev := range reviews {
		if strings.EqualFold(rev.State, "PENDING") && rev.ID != "" {
			return rev.ID, nil
		}
	}
	return "", nil
}

func reviewIDFromOutput(raw string) string {
	var state struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(raw), &state); err == nil && state.ID != "" {
		return state.ID
	}
	return strings.TrimSpace(raw)
}

// prepareReview reuses an existing pending review instead of starting a second
// one. GitHub only allows one pending review per user per pull request.
func (r ghRunner) prepareReview(pr int, commit string) (string, error) {
	id, err := r.findPendingReview(pr)
	if err != nil {
		return "", err
	}
	if id != "" {
		return id, nil
	}
	raw, err := r.reviewStart(pr, commit)
	if err != nil {
		return "", err
	}
	return reviewIDFromOutput(raw), nil
}

func (r ghRunner) addComment(o AddCommentOptions) (string, error) {
	args := append([]string{"pr-review", "review", "--add-comment"}, r.selector(o.PR)...)
	args = append(args,
		"--review-id", o.ReviewID,
		"--path", o.Path,
		"--line", o.Line,
		"--body", o.Body,
	)
	if o.Side != "" {
		args = append(args, "--side", o.Side)
	}
	if o.StartLine != "" {
		args = append(args, "--start-line", o.StartLine, "--start-side", o.StartSide)
	}
	raw, err := r.run(args...)
	return string(raw), err
}

func (r ghRunner) submitReview(o SubmitOptions) (string, error) {
	args := append([]string{"pr-review", "review", "--submit"}, r.selector(o.PR)...)
	args = append(args, "--review-id", o.ReviewID, "--event", o.Event)
	if o.Body != "" {
		args = append(args, "--body", o.Body)
	}
	raw, err := r.run(args...)
	return string(raw), err
}

func (r ghRunner) reply(o ReplyOptions) (string, error) {
	args := append([]string{"pr-review", "comments", "reply"}, r.selector(o.PR)...)
	args = append(args, "--thread-id", o.ThreadID, "--body", o.Body)
	if o.ReviewID != "" {
		args = append(args, "--review-id", o.ReviewID)
	}
	raw, err := r.run(args...)
	return string(raw), err
}

func (r ghRunner) resolveThread(pr int, threadID string, resolve bool) (string, error) {
	verb := "unresolve"
	if resolve {
		verb = "resolve"
	}
	args := append([]string{"pr-review", "threads", verb}, r.selector(pr)...)
	args = append(args, "--thread-id", threadID)
	raw, err := r.run(args...)
	return string(raw), err
}

// parsePRArg accepts a bare number or a GitHub PR URL.
func parsePRArg(arg string) (repo string, pr int, ok bool) {
	if n, err := strconv.Atoi(strings.TrimSpace(arg)); err == nil && n > 0 {
		return "", n, true
	}
	u, err := url.Parse(strings.TrimSpace(arg))
	if err != nil || u.Host == "" {
		return "", 0, false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) >= 4 && parts[2] == "pull" {
		n, err := strconv.Atoi(parts[3])
		if err == nil && n > 0 {
			return parts[0] + "/" + parts[1], n, true
		}
	}
	return "", 0, false
}
