package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type viewKind int

const (
	viewPRs viewKind = iota
	viewPR
)

type tabKind int

const (
	tabOverview tabKind = iota
	tabDiff
	tabThreads
)

type formKind int

const (
	formNone formKind = iota
	formRepo
	formFilter
	formStart
	formAddComment
	formSubmit
	formReply
	formReviewID
	formCommit
	formThreadID
)

type confirmKind int

const (
	confirmNone confirmKind = iota
	confirmSubmit
	confirmQuit
	confirmResolve
	confirmUnresolve
)

type viewFilters struct {
	Reviewer    string
	States      string
	Tail        int
	Unresolved  bool
	NotOutdated bool
	IncludeIDs  bool
}

const completedStates = "APPROVED,CHANGES_REQUESTED,COMMENTED,DISMISSED"

func (f viewFilters) effectiveStates() string {
	if strings.TrimSpace(f.States) == "" {
		return completedStates
	}
	return f.States
}

func (f viewFilters) options(pr int) ReviewViewOptions {
	return ReviewViewOptions{
		PR:          pr,
		Reviewer:    f.Reviewer,
		States:      f.effectiveStates(),
		Unresolved:  f.Unresolved,
		NotOutdated: f.NotOutdated,
		Tail:        f.Tail,
		IncludeIDs:  f.IncludeIDs,
	}
}

func (f viewFilters) summary() string {
	var parts []string
	if f.Reviewer != "" {
		parts = append(parts, "reviewer="+f.Reviewer)
	}
	if f.States != "" {
		parts = append(parts, "states="+f.States)
	}
	if f.Unresolved {
		parts = append(parts, "unresolved")
	}
	if f.NotOutdated {
		parts = append(parts, "not_outdated")
	}
	if f.Tail > 0 {
		parts = append(parts, "tail="+strconv.Itoa(f.Tail))
	}
	if f.IncludeIDs {
		parts = append(parts, "comment_ids")
	}
	if len(parts) == 0 {
		return "completed reviews"
	}
	return strings.Join(parts, " ")
}

type fieldKind int

const (
	fieldText fieldKind = iota
	fieldChoice
	fieldArea
	fieldHidden
)

type formField struct {
	label   string
	kind    fieldKind
	text    textinput.Model
	area    textarea.Model
	choices []string
	idx     int
}

func (f formField) value() string {
	switch f.kind {
	case fieldChoice:
		if len(f.choices) == 0 {
			return ""
		}
		return f.choices[f.idx]
	case fieldArea:
		return f.area.Value()
	default:
		return f.text.Value()
	}
}

type formState struct {
	kind   formKind
	title  string
	fields []formField
	focus  int
}

type confirmState struct {
	kind    confirmKind
	title   string
	message string
	payload map[string]string
}

type commentViewState struct {
	open     bool
	path     string
	line     int
	threadID string
	comments []ThreadReply
}

type flatComment struct {
	review  ReportReview
	comment ReportComment
}

type diffMode int

const (
	diffUnified diffMode = iota
	diffSplit
)

type diffLineMeta struct {
	path       string
	line       int // comment target line (new side for RIGHT, old side for LEFT)
	oldLine    int
	newLine    int
	side       string
	comment    bool
	hasComment bool
}

type diffCell struct {
	path       string
	text       string
	sign       string
	line       int
	side       string
	comment    bool
	hasComment bool
}

type splitRow struct {
	header string
	left   diffCell
	right  diffCell
}

var diffHunkRE = regexp.MustCompile(`@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@`)

type model struct {
	r ghRunner

	width  int
	height int
	ready  bool
	view   viewKind
	tab    tabKind

	loading bool
	status  string
	err     error
	spinner spinner.Model

	prs        []PR
	visiblePRs []int
	prCursor   int
	prFilter   textinput.Model
	filtering  bool
	prStateIdx int
	prViewport viewport.Model
	prLines    []int

	selectedPR     *PR
	report         ReviewReport
	diffText       string
	diffLines      []diffLineMeta
	diffRows       []int
	diffCursor     int
	diffMode       diffMode
	diffScreenRows []int // screen line -> logical diff row
	diffRowScreens []int // logical diff row -> first screen line
	splitRows      []splitRow
	splitRowNums   []int
	splitCursor    int
	diffSide       int // 0 = LEFT, 1 = RIGHT in split mode
	flat           []flatComment
	expanded       map[string]bool
	commentCursor  int
	threads        []ThreadSummary
	reviews        []coreReview
	checks         []Check
	commitStatus   CommitStatus
	checkRuns      []CheckRun
	annotations    map[int64][]CheckAnnotation
	timeline       []TimelineEvent
	reviewComments []PostedComment
	issueComments  []PostedComment
	media          []mediaItem
	threadCursor   int
	threadsMine    bool
	detailViewport viewport.Model
	detailLines    []int
	filters        viewFilters

	pendingReviewID string
	commit          string
	quitSubmitEvent string
	quitAfterSubmit bool
	launchedWithPR  bool

	form    formState
	confirm confirmState
	help    bool

	lastClickRow int
	lastClickAt  time.Time

	selecting bool
	selAnchor int
	selHead   int
	selSide   int

	syncing bool

	commentView        commentViewState
	threadCommentCache map[string][]ThreadReply
	pendingThreadID    string
}

var prStates = []string{"open", "closed", "all"}

var (
	ansiEscapeRE = regexp.MustCompile(`\x1b(?:\[[0-9;?]*[A-Za-z]|_[^\x1b]*(?:\x1b\\)?|\][^\x07\x1b]*(?:\x07|\x1b\\))`)
	urlRE        = regexp.MustCompile(`https?://[^\s<>"']+`)
)

type linkRegion struct {
	line  int
	start int
	end   int
	url   string
}

func newModel(r ghRunner, initialPR int) model {
	stateIdx := 0
	for i, s := range prStates {
		if s == r.State {
			stateIdx = i
		}
	}
	m := model{
		r:                  r,
		view:               viewPRs,
		tab:                tabOverview,
		loading:            true,
		status:             "Starting…",
		launchedWithPR:     initialPR > 0,
		prStateIdx:         stateIdx,
		expanded:           make(map[string]bool),
		threadCommentCache: make(map[string][]ThreadReply),
		spinner:            spinner.New(),
		pendingReviewID:    "",
		diffMode:           diffSplit,
		selAnchor:          -1,
		selHead:            -1,
	}
	m.spinner.Spinner = spinner.Dot
	m.prFilter = textinput.New()
	m.prFilter.Placeholder = "filter by title, number, author, branch"
	m.prFilter.Prompt = "/ "
	m.prViewport = viewport.New(80, 20)
	m.detailViewport = viewport.New(80, 20)
	m.diffSide = 1
	m.selSide = 1
	if initialPR > 0 {
		m.selectedPR = &PR{Number: initialPR}
		m.view = viewPR
		m.tab = tabOverview
		m.status = fmt.Sprintf("Opening PR #%d…", initialPR)
	}
	return m
}

func (m model) Init() tea.Cmd {
	if m.selectedPR != nil {
		return tea.Batch(m.loadDetail(), m.spinner.Tick)
	}
	return tea.Batch(m.loadPRs(), m.spinner.Tick)
}

// ---------- async loads ----------

type prsMsg struct {
	prs []PR
	err error
}

type detailMsg struct {
	report         ReviewReport
	threads        []ThreadSummary
	reviews        []coreReview
	checks         []Check
	commitStatus   CommitStatus
	checkRuns      []CheckRun
	annotations    map[int64][]CheckAnnotation
	timeline       []TimelineEvent
	reviewComments []PostedComment
	issueComments  []PostedComment
	diff           string
	overview       PR
	reviewErr      error
	threadErr      error
	diffErr        error
	overviewErr    error
	reviewsErr     error
	checksErr      error
	statusErr      error
	checkRunsErr   error
	timelineErr    error
	commentsErr    error
}

type doneMsg struct {
	label  string
	result string
	err    error
}

func (m model) loadPRs() tea.Cmd {
	r := m.r
	return func() tea.Msg {
		prs, err := r.listPRs()
		return prsMsg{prs: prs, err: err}
	}
}

func (m model) loadDetail() tea.Cmd {
	if m.selectedPR == nil {
		return nil
	}
	r := m.r
	pr := m.selectedPR.Number
	opts := m.filters.options(pr)
	mine := m.threadsMine
	return func() tea.Msg {
		var (
			overview       PR
			oerr           error
			report         ReviewReport
			rerr           error
			threads        []ThreadSummary
			terr           error
			reviews        []coreReview
			verr           error
			checks         []Check
			cerr           error
			timeline       []TimelineEvent
			terr2          error
			reviewComments []PostedComment
			rcommentErr    error
			issueComments  []PostedComment
			icommentErr    error
			diff           string
			derr           error
		)

		// These calls are independent, and several of them are the slow part of
		// opening a PR. Run them together so Overview and Diff appear as soon as
		// the slowest source responds instead of after their summed latency.
		var wg sync.WaitGroup
		load := func(fn func()) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				fn()
			}()
		}
		load(func() { overview, oerr = r.prOverview(pr) })
		load(func() { report, rerr = r.reviewView(opts) })
		load(func() { threads, terr = r.threadsList(pr, opts.Unresolved, mine) })
		load(func() { reviews, verr = r.prReviews(pr) })
		load(func() { checks, cerr = r.prChecks(pr) })
		load(func() { timeline, terr2 = r.prTimeline(pr) })
		load(func() { reviewComments, rcommentErr = r.prReviewComments(pr) })
		load(func() { issueComments, icommentErr = r.prIssueComments(pr) })
		load(func() { diff, derr = r.prDiff(pr) })
		wg.Wait()

		var (
			status CommitStatus
			serr   error
			runs   []CheckRun
			crerr  error
		)
		annotations := make(map[int64][]CheckAnnotation)
		if ref := overview.HeadRefOid; ref != "" {
			var dep sync.WaitGroup
			loadDep := func(fn func()) {
				dep.Add(1)
				go func() {
					defer dep.Done()
					fn()
				}()
			}
			loadDep(func() { status, serr = r.commitStatuses(ref) })
			loadDep(func() { runs, crerr = r.checkRuns(ref) })
			dep.Wait()

			var candidates []CheckRun
			for _, run := range runs {
				if len(candidates) >= 8 {
					break
				}
				if run.Output.AnnotationsCount == 0 && !strings.EqualFold(run.Conclusion, "failure") {
					continue
				}
				candidates = append(candidates, run)
			}
			var mu sync.Mutex
			var annotationsWG sync.WaitGroup
			for _, run := range candidates {
				run := run
				annotationsWG.Add(1)
				go func() {
					defer annotationsWG.Done()
					found, err := r.checkAnnotations(run.ID)
					if err == nil && len(found) > 0 {
						mu.Lock()
						annotations[run.ID] = found
						mu.Unlock()
					}
				}()
			}
			annotationsWG.Wait()
		}

		return detailMsg{
			report: report, threads: threads, reviews: reviews, checks: checks,
			commitStatus: status, checkRuns: runs, annotations: annotations,
			timeline: timeline, reviewComments: reviewComments, issueComments: issueComments,
			diff: diff, overview: overview,
			reviewErr: rerr, threadErr: terr, diffErr: derr, overviewErr: oerr,
			reviewsErr: verr, checksErr: cerr, statusErr: serr,
			checkRunsErr: crerr, timelineErr: terr2,
			commentsErr: joinErr(rcommentErr, icommentErr),
		}
	}
}

func joinErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func (m model) runAction(label string, fn func() (string, error)) tea.Cmd {
	return func() tea.Msg {
		out, err := fn()
		return doneMsg{label: label, result: out, err: err}
	}
}

func (m model) openLinkCmd(raw string) tea.Cmd {
	r := m.r
	return m.runAction("Open link", func() (string, error) {
		return "", r.openURL(raw)
	})
}

// ---------- update ----------

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.ready = true
		m.applySize()
		m.rebuild()
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		if m.loading {
			return m, cmd
		}
		return m, nil

	case prsMsg:
		m.loading = false
		if msg.err != nil {
			m.err = msg.err
			m.status = "Failed to list pull requests"
		} else {
			m.err = nil
			m.prs = msg.prs
			m.prCursor = 0
			if m.r.Repo == "" {
				m.status = "No repo detected — press R to set owner/repo"
			} else {
				m.status = fmt.Sprintf("%d pull request(s) loaded", len(m.prs))
			}
		}
		m.rebuild()
		return m, nil

	case detailMsg:
		m.loading = false
		wasSyncing := m.syncing
		m.syncing = false
		if msg.reviewErr != nil {
			m.err = msg.reviewErr
			m.status = "Review view failed"
		} else {
			m.report = msg.report
			for _, rev := range m.report.Reviews {
				if rev.State == "PENDING" && m.pendingReviewID == "" {
					m.pendingReviewID = rev.ID
					break
				}
			}
		}
		if msg.threadErr != nil {
			if m.err == nil {
				m.err = msg.threadErr
				m.status = "Thread list failed"
			}
		} else {
			m.threads = msg.threads
		}
		if msg.reviewsErr != nil {
			if m.err == nil {
				m.err = msg.reviewsErr
				m.status = "Review states failed"
			}
		} else {
			m.reviews = msg.reviews
			for _, rev := range m.reviews {
				if strings.EqualFold(rev.State, "PENDING") && m.pendingReviewID == "" {
					m.pendingReviewID = rev.ID
					break
				}
			}
		}
		if msg.checksErr != nil {
			if m.err == nil {
				m.err = msg.checksErr
				m.status = "Checks sync failed"
			}
		} else {
			m.checks = msg.checks
		}
		if msg.statusErr != nil {
			if m.err == nil {
				m.err = msg.statusErr
				m.status = "Commit status sync failed"
			}
		} else {
			m.commitStatus = msg.commitStatus
		}
		if msg.checkRunsErr != nil {
			if m.err == nil {
				m.err = msg.checkRunsErr
				m.status = "Check runs sync failed"
			}
		} else {
			m.checkRuns = msg.checkRuns
			if msg.annotations != nil {
				m.annotations = msg.annotations
			}
		}
		if msg.timelineErr != nil {
			if m.err == nil {
				m.err = msg.timelineErr
				m.status = "Activity sync failed"
			}
		} else {
			m.timeline = msg.timeline
		}
		if msg.commentsErr != nil {
			if m.err == nil {
				m.err = msg.commentsErr
				m.status = "Posted comments sync failed"
			}
		} else {
			m.reviewComments = msg.reviewComments
			m.issueComments = msg.issueComments
		}
		if msg.diffErr != nil {
			if m.err == nil {
				m.err = msg.diffErr
				m.status = "PR diff failed"
			}
		} else {
			m.diffText = msg.diff
		}
		if msg.overviewErr != nil {
			if m.err == nil {
				m.err = msg.overviewErr
				m.status = "PR overview failed"
			}
		} else if m.selectedPR != nil && msg.overview.Number > 0 {
			number := m.selectedPR.Number
			overview := msg.overview
			overview.Number = number
			m.selectedPR = &overview
		}
		m.media = m.mergeMediaForDetail()
		if wasSyncing && m.err == nil {
			m.status = "✓ Comments synced"
		} else if m.err == nil && m.selectedPR != nil {
			m.status = fmt.Sprintf("PR #%d loaded • %s", m.selectedPR.Number, m.filters.summary())
		}
		m.rebuild()
		if urls := m.mediaCandidatesToLoad(); len(urls) > 0 {
			return m, m.loadMedia(urls)
		}
		return m, nil

	case mediaMsg:
		inBody := make(map[string]bool)
		for _, u := range extractMediaCandidates(m.mediaBodies()...) {
			inBody[u] = true
		}
		width := mediaPreviewWidth(m.detailViewport.Width)
		m.media = nil
		for _, item := range msg.items {
			if !inBody[item.URL] {
				continue
			}
			// loadMedia only returns items whose bytes were identified as
			// media, so keep them even when native rendering is disabled and
			// only a clickable card is available.
			item.Width = width
			m.media = append(m.media, item)
		}
		m.rebuild()
		return m, nil

	case doneMsg:
		m.loading = false
		if msg.label == "Prepare review for submit" {
			if msg.err != nil {
				m.quitAfterSubmit = false
				m.err = msg.err
				m.status = "Prepare review failed"
				m.rebuild()
				return m, nil
			}
			m.pendingReviewID = reviewIDFromOutput(msg.result)
			if m.pendingReviewID == "" {
				m.quitAfterSubmit = false
				m.status = "Could not find a pending review"
				m.rebuild()
				return m, nil
			}
			m.err = nil
			m.status = "Pending review ready"
			if m.quitSubmitEvent != "" {
				return m.submitReviewNow(m.quitSubmitEvent)
			}
			m.rebuild()
			return m, nil
		}
		if msg.label == "Prepare review for comment" {
			if msg.err != nil {
				m.err = msg.err
				m.status = "Prepare review failed"
				m.rebuild()
				return m, nil
			}
			m.pendingReviewID = reviewIDFromOutput(msg.result)
			m.err = nil
			m.status = "Ready to comment"
			next, cmd := m.openForm(formAddComment)
			return next, cmd
		}
		if msg.label == "Prepare review" {
			if msg.err != nil {
				m.err = msg.err
				m.status = "Prepare review failed"
				m.rebuild()
				return m, nil
			}
			m.pendingReviewID = reviewIDFromOutput(msg.result)
			m.err = nil
			m.status = "Pending review ready"
			m.rebuild()
			return m, nil
		}
		if msg.label == "Thread comments" {
			if msg.err != nil {
				m.err = msg.err
				m.status = "Could not load comments"
				m.rebuild()
				return m, nil
			}
			var replies []ThreadReply
			if err := json.Unmarshal([]byte(msg.result), &replies); err != nil {
				m.err = err
				m.status = "Could not read comments"
				m.rebuild()
				return m, nil
			}
			m.threadCommentCache[m.pendingThreadID] = replies
			m.commentView.comments = replies
			m.commentView.open = true
			m.err = nil
			m.status = fmt.Sprintf("💬 %d comments", len(replies))
			m.media = m.mergeMediaForDetail()
			if urls := m.mediaCandidatesToLoad(); len(urls) > 0 {
				return m, m.loadMedia(urls)
			}
			return m, nil
		}
		if msg.label == "Submit review" {
			noComment := isNoReviewCommentError(msg.err)
			if noComment {
				msg.err = nil
			}
			if msg.err != nil {
				m.err = msg.err
				m.status = "Submit review failed"
				m.quitAfterSubmit = false
				m.quitSubmitEvent = ""
				m.rebuild()
				return m, nil
			}
			m.err = nil
			m.pendingReviewID = ""
			if noComment {
				m.status = "No comment to submit"
			} else {
				m.status = "Review submitted"
				detail := strings.TrimSpace(msg.result)
				if i := strings.Index(detail, "\n"); i >= 0 {
					detail = detail[:i]
				}
				if len(detail) > 110 {
					detail = detail[:107] + "…"
				}
				if detail != "" {
					m.status += " • " + detail
				}
			}
			if m.quitAfterSubmit {
				return m.finishSubmit()
			}
			if m.view == viewPR {
				m.loading = true
				return m, m.loadDetail()
			}
			m.rebuild()
			return m, nil
		}
		if msg.err != nil {
			m.err = msg.err
			m.status = msg.label + " failed"
		} else {
			m.err = nil
			detail := strings.TrimSpace(msg.result)
			if i := strings.Index(detail, "\n"); i >= 0 {
				detail = detail[:i]
			}
			if len(detail) > 110 {
				detail = detail[:107] + "…"
			}
			switch msg.label {
			case "Add comment":
				m.status = "💬 Comment added"
			case "Open link":
				m.status = "Link opened"
			default:
				m.status = msg.label + " ok"
			}
			if detail != "" {
				m.status += " • " + detail
			}
		}
		if m.view == viewPR && (msg.label == "Add comment" || strings.Contains(msg.label, "thread") || strings.Contains(msg.label, "review") || strings.Contains(msg.label, "Reply")) {
			m.loading = true
			return m, m.loadDetail()
		}
		m.rebuild()
		return m, nil
	}

	switch msg := msg.(type) {
	case tea.KeyMsg:
		return m.handleKey(msg)
	case tea.MouseMsg:
		return m.handleMouse(msg)
	}
	return m, nil
}

func (m model) handleKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	s := k.String()

	if s == "ctrl+c" {
		return m, tea.Quit
	}

	if m.commentView.open {
		if s == "r" {
			next, cmd := m.openReplyFormForThread(m.commentView.threadID)
			if nextModel, ok := next.(model); ok && nextModel.form.kind == formReply {
				nextModel.commentView.open = false
				return nextModel, cmd
			}
			return next, cmd
		}
		if s == "esc" || s == "enter" || s == "q" || s == " " {
			m.commentView.open = false
		}
		return m, nil
	}

	if m.help {
		if s == "esc" || s == "?" || s == "q" || s == "enter" {
			m.help = false
		}
		return m, nil
	}

	if m.confirm.kind != confirmNone {
		return m.handleConfirmKey(k)
	}
	if m.form.kind != formNone {
		return m.handleFormKey(k)
	}
	if m.filtering {
		return m.handleFilterKey(k)
	}

	switch s {
	case "q":
		if m.view == viewPR && m.selectedPR != nil {
			title := "Sync review before leaving?"
			if m.launchedWithPR {
				title = "Sync review before quitting?"
			}
			m.confirm = confirmState{
				kind:    confirmQuit,
				title:   title,
				message: "Choose the review event to submit to GitHub.",
			}
			return m, nil
		}
		return m, tea.Quit
	case "?":
		m.help = true
		return m, nil
	case "R":
		return m.openForm(formRepo)
	case "ctrl+r":
		return m.syncComments()
	case "l":
		if m.view == viewPR {
			return m.backToPRList()
		}
		return m, nil
	case "r", "f5":
		return m.refresh()
	}

	if m.view == viewPRs {
		return m.handlePRListKey(k)
	}
	return m.handleDetailKey(k)
}

// ---------- mouse ----------

func (m model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if m.commentView.open {
		if msg.Action == tea.MouseActionPress {
			if url := m.linkAtComment(msg.X, msg.Y); url != "" {
				return m, m.openLinkCmd(url)
			}
			if row, lo, hi := m.commentReplyBounds(); msg.Y == row && msg.X >= lo && msg.X <= hi {
				next, cmd := m.openReplyFormForThread(m.commentView.threadID)
				if nextModel, ok := next.(model); ok && nextModel.form.kind == formReply {
					nextModel.commentView.open = false
					return nextModel, cmd
				}
				return next, cmd
			}
			m.commentView.open = false
		}
		return m, nil
	}
	if m.help || m.form.kind != formNone || m.confirm.kind != confirmNone {
		return m, nil
	}

	if msg.Button == tea.MouseButtonWheelUp || msg.Button == tea.MouseButtonWheelDown {
		vp := &m.prViewport
		if m.view == viewPR {
			vp = &m.detailViewport
		}
		if msg.Button == tea.MouseButtonWheelUp {
			vp.LineUp(3)
		} else {
			vp.LineDown(3)
		}
		return m, nil
	}

	if msg.Action == tea.MouseActionRelease && m.selecting {
		m.selecting = false
		m.rebuild()
		return m, nil
	}
	if msg.Action == tea.MouseActionMotion && m.selecting {
		if m.view != viewPR || m.tab != tabDiff {
			return m, nil
		}
		row, side, ok := m.diffRowFromMouse(msg)
		if !ok {
			return m, nil
		}
		m.selHead = row
		if m.diffMode == diffSplit {
			m.diffSide = side
			m.selSide = side
		}
		m.ensureVisible()
		m.rebuild()
		return m, nil
	}
	if msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft {
		return m, nil
	}
	if url := m.linkAtOverview(msg.X, msg.Y); url != "" {
		return m, m.openLinkCmd(url)
	}

	if m.view == viewPR && msg.Y == 2 {
		if tab := m.tabAtX(msg.X); tab >= 0 {
			m.tab = tabKind(tab)
			m.clearSelection()
			m.rebuild()
			return m, nil
		}
	}

	top := m.viewportTop()
	bottom := m.viewportBottom()
	if msg.Y < top || msg.Y >= bottom {
		return m, nil
	}

	if m.view == viewPRs {
		m.clearRange()
		line := msg.Y - top + m.prViewport.YOffset
		idx := line / 2
		if idx < 0 || idx >= len(m.visiblePRs) {
			return m, nil
		}
		double := m.registerClick(idx)
		if m.prCursor != idx {
			m.prCursor = idx
			m.ensureVisible()
		}
		if double {
			return m.openPRAt(idx)
		}
		return m, nil
	}

	line := msg.Y - top + m.detailViewport.YOffset
	switch m.tab {
	case tabDiff:
		row, side, ok := m.diffRowFromMouse(msg)
		if !ok {
			return m, nil
		}
		if m.isCommentBubbleClick(msg, row, side) {
			if m.diffMode == diffSplit {
				m.splitCursor = row
				m.diffSide = side
				m.selSide = side
			} else {
				m.diffCursor = row
			}
			m.clearSelection()
			return m.openDiffComments()
		}
		doubleKey := 300000 + row
		if m.diffMode == diffSplit {
			m.splitCursor = row
			m.diffSide = side
			m.selSide = side
			doubleKey = 400000 + row*2 + side
		} else {
			m.diffCursor = row
		}
		double := m.registerClick(doubleKey)
		if msg.Shift {
			if _, _, has := m.selectedRange(); has {
				m.selHead = row
				m.selSide = side
				m.selecting = true
				m.ensureVisible()
				m.rebuild()
				return m, nil
			}
		}
		m.selAnchor = row
		m.selHead = row
		m.selSide = side
		m.selecting = true
		m.ensureVisible()
		m.rebuild()
		if double {
			nextModel, cmd := m.commentOnDiffLine()
			if next, ok := nextModel.(model); ok {
				next.clearSelection()
				return next, cmd
			}
			return nextModel, cmd
		}
		return m, nil
	case tabThreads:
		m.clearRange()
		idx := line
		if idx < 0 || idx >= len(m.threads) {
			return m, nil
		}
		double := m.registerClick(200000 + idx)
		if m.threadCursor != idx {
			m.threadCursor = idx
			m.ensureVisible()
		}
		if double {
			return m.openForm(formReply)
		}
	}
	return m, nil
}

func (m *model) registerClick(key int) bool {
	now := time.Now()
	hit := m.lastClickRow == key && now.Sub(m.lastClickAt) < 600*time.Millisecond
	m.lastClickRow = key
	m.lastClickAt = now
	return hit
}

func (m model) diffRowFromMouse(msg tea.MouseMsg) (int, int, bool) {
	top := m.viewportTop()
	bottom := m.viewportBottom()
	if msg.Y < top || msg.Y >= bottom {
		return 0, 0, false
	}
	screenLine := msg.Y - top + m.detailViewport.YOffset
	if screenLine < 0 || screenLine >= len(m.diffScreenRows) {
		return 0, 0, false
	}
	row := m.diffScreenRows[screenLine]
	if m.diffMode == diffSplit {
		if row < 0 || row >= len(m.splitRows) {
			return 0, 0, false
		}
		side := 0
		if msg.X >= max(1, m.width/2) {
			side = 1
		}
		return row, side, true
	}
	if row < 0 || row >= len(m.diffLines) {
		return 0, 0, false
	}
	return row, 1, true
}

// diffCodeWidth uses the full terminal width. Long lines wrap instead of
// being clipped, including in very small windows.
func (m model) diffCodeWidth() int {
	return max(1, m.detailViewport.Width-16)
}

func (m model) diffWrapWidth() int {
	return m.detailViewport.Width
}

// splitColumnWidth is derived from the rendered width so both cells and the
// separator fit without spilling onto another screen row.
func (m model) splitColumnWidth() int {
	return max(7, (m.detailViewport.Width-5)/2)
}

func (m model) splitTextWidth() int {
	return max(0, m.splitColumnWidth()-7)
}

func (m model) commentBubbleX(side int) (int, int) {
	if m.diffMode == diffUnified {
		return 11, 12 // old/new numbers + marker selection column
	}
	if side == 0 {
		return 5, 6 // number + marker selection column
	}
	start := m.splitColumnWidth() + 9 // left cell + separator + right number
	return start, start + 1
}

func (m model) lineHasComment(row, side int) bool {
	if m.diffMode == diffSplit {
		if row < 0 || row >= len(m.splitRows) {
			return false
		}
		if side == 0 {
			return m.splitRows[row].left.hasComment
		}
		return m.splitRows[row].right.hasComment
	}
	return row >= 0 && row < len(m.diffLines) && m.diffLines[row].hasComment
}

func (m model) isCommentBubbleClick(msg tea.MouseMsg, row, side int) bool {
	if !m.lineHasComment(row, side) {
		return false
	}
	lo, hi := m.commentBubbleX(side)
	return msg.X >= lo && msg.X <= hi
}

func (m *model) clearRange() {
	m.selecting = false
	m.selAnchor = -1
	m.selHead = -1
}

func (m *model) clearSelection() {
	m.clearRange()
	m.lastClickRow = -1
}

func (m model) selectedRange() (int, int, bool) {
	if m.selAnchor < 0 || m.selHead < 0 {
		return 0, 0, false
	}
	lo, hi := m.selAnchor, m.selHead
	if lo > hi {
		lo, hi = hi, lo
	}
	return lo, hi, true
}

func (m model) inSelectedRange(row int) bool {
	lo, hi, ok := m.selectedRange()
	return ok && row >= lo && row <= hi && lo != hi
}

func (m model) viewportTop() int {
	if m.view == viewPRs {
		if m.filtering {
			return 3
		}
		return 2
	}
	return 3
}

// viewportBottom is the first screen row after the visible viewport. Using
// the viewport height (instead of the footer position) keeps click-to-line
// mapping exact even when the terminal is very short.
func (m model) viewportBottom() int {
	top := m.viewportTop()
	if m.view == viewPRs {
		return min(top+m.prViewport.Height, m.height)
	}
	return min(top+m.detailViewport.Height, m.height)
}

func (m model) linkAtOverview(x, y int) string {
	if m.view != viewPR || m.tab != tabOverview {
		return ""
	}
	content, mediaRegions := m.overviewContentWithRegions()
	rowOffset := m.viewportTop() - m.detailViewport.YOffset
	if url := regionAt(mediaRegions, x, y, rowOffset, 0); url != "" {
		return url
	}
	for _, region := range findLinks(content) {
		screenY := rowOffset + region.line
		if screenY < m.viewportTop() || screenY >= m.viewportBottom() {
			continue
		}
		if y == screenY && x >= region.start && x <= region.end {
			return region.url
		}
	}
	return ""
}

func (m model) linkAtComment(x, y int) string {
	if !m.commentView.open {
		return ""
	}
	box, mediaRegions := m.renderCommentViewWithRegions()
	base := m.renderBase()
	top := m.overlayY(len(strings.Split(box, "\n")), len(strings.Split(base, "\n")))
	if url := regionAt(mediaRegions, x, y, top, 0); url != "" {
		return url
	}
	for _, region := range findLinks(box) {
		if y == top+region.line && x >= region.start && x <= region.end {
			return region.url
		}
	}
	return ""
}

func (m model) tabAtX(x int) int {
	labels := []string{"1 Overview", "2 Diff"}
	start := 0
	for i, label := range labels {
		width := lipgloss.Width(tabIdle.Render(label))
		if x >= start && x < start+width {
			return i
		}
		start += width
	}
	return -1
}

func (m model) itemAtLine(line int) int {
	found := -1
	for i, start := range m.detailLines {
		if start <= line {
			found = i
			continue
		}
		break
	}
	return found
}

func (m model) openPRAt(pos int) (tea.Model, tea.Cmd) {
	if pos < 0 || pos >= len(m.visiblePRs) {
		return m, nil
	}
	pr := m.prs[m.visiblePRs[pos]]
	selected := pr
	m.selectedPR = &selected
	m.media = nil
	m.view = viewPR
	m.tab = tabOverview
	m.commentCursor = 0
	m.threadCursor = 0
	m.clearSelection()
	m.lastClickRow = -1
	m.applySize()
	m.rebuild()
	m.loading = true
	m.err = nil
	m.status = fmt.Sprintf("Opening PR #%d…", pr.Number)
	return m, m.loadDetail()
}

func (m model) refresh() (tea.Model, tea.Cmd) {
	m.loading = true
	m.err = nil
	if m.view == viewPR {
		m.status = "Reloading PR…"
		return m, m.loadDetail()
	}
	m.status = "Reloading pull requests…"
	return m, m.loadPRs()
}

func (m model) syncComments() (tea.Model, tea.Cmd) {
	if m.view != viewPR {
		return m.refresh()
	}
	m.loading = true
	m.err = nil
	m.syncing = true
	m.status = "Syncing comments…"
	return m, m.loadDetail()
}

func (m model) handlePRListKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "j", "down":
		if m.prCursor < len(m.visiblePRs)-1 {
			m.prCursor++
			m.rebuild()
		}
	case "k", "up":
		if m.prCursor > 0 {
			m.prCursor--
			m.rebuild()
		}
	case "g", "home":
		m.prCursor = 0
		m.rebuild()
	case "G", "end":
		m.prCursor = len(m.visiblePRs) - 1
		m.rebuild()
	case "/":
		m.filtering = true
		m.prFilter.Focus()
		m.applySize()
		return m, nil
	case "enter":
		if len(m.visiblePRs) == 0 {
			return m, nil
		}
		pr := m.prs[m.visiblePRs[m.prCursor]]
		selected := pr
		m.selectedPR = &selected
		m.media = nil
		m.view = viewPR
		m.tab = tabOverview
		m.commentCursor = 0
		m.threadCursor = 0
		m.clearRange()
		m.applySize()
		m.rebuild()
		m.loading = true
		m.err = nil
		m.status = fmt.Sprintf("Opening PR #%d…", pr.Number)
		return m, m.loadDetail()
	case "s":
		m.prStateIdx = (m.prStateIdx + 1) % len(prStates)
		m.r.State = prStates[m.prStateIdx]
		m.loading = true
		m.status = "Listing " + m.r.State + " pull requests…"
		return m, m.loadPRs()
	}
	return m, nil
}

func (m model) handleDetailKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	s := k.String()
	switch s {
	case "1":
		m.tab = tabOverview
		m.clearRange()
		m.rebuild()
		return m, nil
	case "2":
		m.tab = tabDiff
		m.clearRange()
		m.rebuild()
		return m, nil
	case "tab":
		m.tab = tabKind((int(m.tab) + 1) % 2)
		m.clearRange()
		m.rebuild()
		return m, nil
	case "t":
		return m.startPendingReview()
	case "S":
		return m.submitPendingReview()
	}

	switch m.tab {
	case tabDiff:
		return m.handleDiffKey(k)
	}
	return m, nil
}

func (m model) handleDiffKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "s":
		if m.diffMode == diffUnified {
			m.diffMode = diffSplit
		} else {
			m.diffMode = diffUnified
		}
		m.clearRange()
		m.rebuild()
		return m, nil
	case "j", "down":
		if m.diffMode == diffSplit {
			m.moveSplitCursor(1)
		} else {
			m.moveDiffCursor(1)
		}
	case "k", "up":
		if m.diffMode == diffSplit {
			m.moveSplitCursor(-1)
		} else {
			m.moveDiffCursor(-1)
		}
	case "g", "home":
		if m.diffMode == diffSplit {
			m.splitCursor = 0
		} else {
			m.diffCursor = 0
		}
		m.ensureVisible()
	case "G", "end":
		if m.diffMode == diffSplit {
			m.splitCursor = len(m.splitRows) - 1
		} else {
			m.diffCursor = len(m.diffLines) - 1
		}
		m.ensureVisible()
	case "ctrl+f", " ":
		m.detailViewport.PageDown()
	case "ctrl+b":
		m.detailViewport.PageUp()
	case "enter", "c":
		return m.commentOnDiffLine()
	case "w":
		pr := m.prNumber()
		if pr == 0 {
			return m, nil
		}
		return m, m.runAction("Open in browser", func() (string, error) {
			return "", m.r.openPRWeb(pr)
		})
	}
	return m, nil
}

func (m *model) moveDiffCursor(delta int) {
	if len(m.diffLines) == 0 {
		return
	}
	for i := m.diffCursor + delta; i >= 0 && i < len(m.diffLines); i += delta {
		if m.diffLines[i].comment {
			m.diffCursor = i
			m.ensureVisible()
			return
		}
	}
}

func (m *model) moveSplitCursor(delta int) {
	if len(m.splitRows) == 0 {
		return
	}
	for i := m.splitCursor + delta; i >= 0 && i < len(m.splitRows); i += delta {
		row := m.splitRows[i]
		if row.left.comment || row.right.comment {
			m.splitCursor = i
			m.ensureVisible()
			return
		}
	}
}

func (m model) selectedDiffTarget() (diffLineMeta, bool) {
	if m.diffMode == diffSplit {
		if m.splitCursor < 0 || m.splitCursor >= len(m.splitRows) {
			return diffLineMeta{}, false
		}
		row := m.splitRows[m.splitCursor]
		toMeta := func(c diffCell) diffLineMeta {
			return diffLineMeta{path: c.path, line: c.line, side: c.side, comment: true}
		}
		if m.diffSide == 0 && row.left.comment {
			return toMeta(row.left), true
		}
		if m.diffSide == 1 && row.right.comment {
			return toMeta(row.right), true
		}
		if row.right.comment {
			return toMeta(row.right), true
		}
		if row.left.comment {
			return toMeta(row.left), true
		}
		return diffLineMeta{}, false
	}
	if m.diffCursor >= 0 && m.diffCursor < len(m.diffLines) && m.diffLines[m.diffCursor].comment {
		return m.diffLines[m.diffCursor], true
	}
	return diffLineMeta{}, false
}

// selectedDiffRange returns the first and last commentable lines covered by a
// mouse selection. When there is no multi-line selection, both are the cursor.
func (m model) selectedDiffRange() (diffLineMeta, diffLineMeta, bool) {
	target, ok := m.selectedDiffTarget()
	if !ok {
		return diffLineMeta{}, diffLineMeta{}, false
	}
	lo, hi, has := m.selectedRange()
	if !has || lo == hi {
		return target, target, true
	}
	side := target.side
	var cells []diffLineMeta
	if m.diffMode == diffSplit {
		for i := lo; i <= hi && i < len(m.splitRows); i++ {
			cell := m.splitRows[i].right
			if side == "LEFT" {
				cell = m.splitRows[i].left
			}
			if cell.comment && cell.path == target.path && cell.side == side && cell.line > 0 {
				cells = append(cells, diffLineMeta{path: cell.path, line: cell.line, side: cell.side, comment: true})
			}
		}
	} else {
		for i := lo; i <= hi && i < len(m.diffLines); i++ {
			meta := m.diffLines[i]
			if meta.comment && meta.path == target.path && meta.side == side && meta.line > 0 {
				cells = append(cells, meta)
			}
		}
	}
	if len(cells) == 0 {
		return target, target, true
	}
	start, end := cells[0], cells[len(cells)-1]
	if start.line > end.line {
		start, end = end, start
	}
	return start, end, true
}

func commentMatchesTarget(path string, line *int, target diffLineMeta) bool {
	if path != target.path || line == nil {
		return false
	}
	return *line == target.line || (target.oldLine > 0 && *line == target.oldLine)
}

// openDiffComments shows comments for the selected line in an overlay. Thread
// summaries from `threads list` have no bodies, so those are fetched with
// GraphQL and cached for later clicks.
func (m model) openDiffComments() (tea.Model, tea.Cmd) {
	target, ok := m.selectedDiffTarget()
	if !ok {
		m.status = "Select a changed or context line to view comments"
		return m, nil
	}

	threadID := ""
	var comments []ThreadReply
	seen := make(map[string]bool)
	add := func(reply ThreadReply) {
		key := reply.Login() + "\x00" + reply.CreatedAt + "\x00" + reply.Body
		if seen[key] {
			return
		}
		seen[key] = true
		comments = append(comments, reply)
	}
	for _, item := range m.flat {
		c := item.comment
		if !commentMatchesTarget(c.Path, c.Line, target) {
			continue
		}
		threadID = c.ThreadID
		add(ThreadReply{
			CommentNodeID: c.CommentNodeID,
			AuthorLogin:   c.AuthorLogin,
			Body:          c.Body,
			CreatedAt:     c.CreatedAt,
		})
		for _, reply := range c.ThreadComments {
			add(reply)
		}
	}
	if threadID == "" {
		for _, t := range m.threads {
			if commentMatchesTarget(t.Path, t.Line, target) {
				threadID = t.ThreadID
				break
			}
		}
	}
	for _, posted := range m.reviewComments {
		if !commentMatchesTarget(posted.Path, postedCommentLine(posted), target) {
			continue
		}
		add(ThreadReply{
			AuthorLogin: posted.Author.Login,
			Author:      posted.Author,
			Body:        posted.Body,
			CreatedAt:   posted.CreatedAt,
		})
	}
	if len(comments) == 0 && threadID != "" {
		comments = m.threadCommentCache[threadID]
	}
	if len(comments) > 0 {
		m.commentView = commentViewState{open: true, path: target.path, line: target.line, threadID: threadID, comments: comments}
		m.status = fmt.Sprintf("💬 %d comments", len(comments))
		return m, nil
	}

	for _, t := range m.threads {
		if !commentMatchesTarget(t.Path, t.Line, target) {
			continue
		}
		threadID = t.ThreadID
		if cached := m.threadCommentCache[threadID]; len(cached) > 0 {
			m.commentView = commentViewState{open: true, path: target.path, line: target.line, threadID: threadID, comments: cached}
			m.status = fmt.Sprintf("💬 %d comments", len(cached))
			return m, nil
		}
		m.commentView = commentViewState{path: target.path, line: target.line, threadID: threadID}
		m.pendingThreadID = threadID
		m.loading = true
		m.status = "Loading comments…"
		r := m.r
		return m, m.runAction("Thread comments", func() (string, error) {
			replies, err := r.threadComments(threadID)
			if err != nil {
				return "", err
			}
			raw, err := json.Marshal(replies)
			return string(raw), err
		})
	}

	m.status = "No existing comment on this line"
	return m, nil
}

func (m model) openReplyFormForThread(threadID string) (tea.Model, tea.Cmd) {
	if threadID == "" {
		m.status = "No thread to reply to"
		return m, nil
	}
	next, _ := m.openForm(formReply)
	for i := range next.form.fields {
		if next.form.fields[i].label == "Thread ID" {
			next.form.fields[i].text.SetValue(threadID)
		}
	}
	var cmd tea.Cmd
	for i, f := range next.form.fields {
		if f.kind == fieldArea {
			cmd = next.focusField(i)
			break
		}
	}
	return next, cmd
}

func (m model) commentOnDiffLine() (tea.Model, tea.Cmd) {
	if _, ok := m.selectedDiffTarget(); !ok {
		m.status = "Select a changed or context line to comment on"
		return m, nil
	}
	if m.pendingReviewID == "" {
		m.loading = true
		m.status = "Finding pending review for comment…"
		r := m.r
		pr := m.prNumber()
		commit := m.commit
		return m, m.runAction("Prepare review for comment", func() (string, error) {
			return r.prepareReview(pr, commit)
		})
	}
	return m.openForm(formAddComment)
}

func (m model) handleReviewKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "j", "down":
		if m.commentCursor < len(m.flat)-1 {
			m.commentCursor++
			m.ensureVisible()
		}
	case "k", "up":
		if m.commentCursor > 0 {
			m.commentCursor--
			m.ensureVisible()
		}
	case "g", "home":
		m.commentCursor = 0
		m.ensureVisible()
	case "G", "end":
		m.commentCursor = len(m.flat) - 1
		m.ensureVisible()
	case "enter":
		if len(m.flat) > 0 {
			id := m.flat[m.commentCursor].comment.ThreadID
			m.expanded[id] = !m.expanded[id]
			m.rebuild()
		}
	case "c":
		return m.openForm(formAddComment)
	case "e":
		id := m.selectedThreadID()
		if id == "" {
			m.status = "No thread under cursor"
			return m, nil
		}
		return m.openForm(formReply)
	case "v", "u":
		id := m.selectedThreadID()
		if id == "" {
			m.status = "No thread under cursor"
			return m, nil
		}
		resolve := k.String() == "v"
		verb := "resolve"
		kind := confirmResolve
		if !resolve {
			verb = "unresolve"
			kind = confirmUnresolve
		}
		m.confirm = confirmState{
			kind:    kind,
			title:   strings.ToUpper(verb) + " thread?",
			message: id + "\n" + m.selectedThreadLabel(),
			payload: map[string]string{"threadID": id, "verb": verb},
		}
		return m, nil
	}
	return m, nil
}

func (m model) handleThreadsKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "j", "down":
		if m.threadCursor < len(m.threads)-1 {
			m.threadCursor++
			m.ensureVisible()
		}
	case "k", "up":
		if m.threadCursor > 0 {
			m.threadCursor--
			m.ensureVisible()
		}
	case "g", "home":
		m.threadCursor = 0
		m.ensureVisible()
	case "G", "end":
		m.threadCursor = len(m.threads) - 1
		m.ensureVisible()
	case "m":
		m.threadsMine = !m.threadsMine
		m.loading = true
		return m, m.loadDetail()
	case "e":
		if m.selectedThreadID() == "" {
			m.status = "No thread under cursor"
			return m, nil
		}
		return m.openForm(formReply)
	case "v", "u":
		id := m.selectedThreadID()
		if id == "" {
			m.status = "No thread under cursor"
			return m, nil
		}
		resolve := k.String() == "v"
		verb := "resolve"
		kind := confirmResolve
		if !resolve {
			verb = "unresolve"
			kind = confirmUnresolve
		}
		m.confirm = confirmState{
			kind:    kind,
			title:   strings.ToUpper(verb) + " thread?",
			message: id + "\n" + m.selectedThreadLabel(),
			payload: map[string]string{"threadID": id, "verb": verb},
		}
		return m, nil
	}
	return m, nil
}

func (m model) startPendingReview() (tea.Model, tea.Cmd) {
	r := m.r
	pr := 0
	if m.selectedPR != nil {
		pr = m.selectedPR.Number
	}
	commit := m.commit
	m.loading = true
	m.status = "Finding pending review…"
	return m, m.runAction("Prepare review", func() (string, error) { return r.prepareReview(pr, commit) })
}

func (m model) submitPendingReview() (tea.Model, tea.Cmd) {
	if m.pendingReviewID == "" {
		m.status = "No pending review — press t to start one"
		return m, nil
	}
	m.confirm = confirmState{
		kind:    confirmSubmit,
		title:   "Submit review?",
		message: "This posts the review to GitHub.",
		payload: map[string]string{"reviewID": m.pendingReviewID},
	}
	return m, nil
}

func (m model) beginQuitSubmit(event string) (tea.Model, tea.Cmd) {
	m.confirm = confirmState{kind: confirmNone}
	m.quitSubmitEvent = event
	m.quitAfterSubmit = true
	if m.pendingReviewID == "" {
		m.loading = true
		m.status = "Finding pending review…"
		commit := m.commit
		pr := m.prNumber()
		return m, m.runAction("Prepare review for submit", func() (string, error) {
			return m.r.prepareReview(pr, commit)
		})
	}
	return m.submitReviewNow(event)
}

func (m model) submitReviewNow(event string) (tea.Model, tea.Cmd) {
	if m.pendingReviewID == "" {
		m.quitAfterSubmit = false
		m.status = "No pending review — press t to start one"
		return m, nil
	}
	pr := m.prNumber()
	reviewID := m.pendingReviewID
	m.loading = true
	m.status = "Submitting " + strings.ToLower(event) + " review…"
	return m, m.runAction("Submit review", func() (string, error) {
		return m.r.submitReview(SubmitOptions{PR: pr, ReviewID: reviewID, Event: event})
	})
}

// isNoReviewCommentError matches gh-pr-review's response when a COMMENT review
// is submitted without any actual comments. That is a no-op, not a failure.
func isNoReviewCommentError(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "could not comment") && strings.Contains(s, "pull request review")
}

func (m model) backToPRList() (tea.Model, tea.Cmd) {
	m.confirm = confirmState{kind: confirmNone}
	m.view = viewPRs
	m.selectedPR = nil
	m.media = nil
	m.commentView.open = false
	m.loading = false
	m.applySize()
	m.rebuild()
	if len(m.prs) == 0 {
		m.loading = true
		m.status = "Loading pull requests…"
		return m, m.loadPRs()
	}
	m.status = "Back to PR list"
	return m, nil
}

func (m model) finishSubmit() (tea.Model, tea.Cmd) {
	m.quitAfterSubmit = false
	m.quitSubmitEvent = ""
	m.pendingReviewID = ""
	if m.launchedWithPR {
		return m, tea.Quit
	}
	m.view = viewPRs
	m.selectedPR = nil
	m.loading = true
	m.applySize()
	m.rebuild()
	return m, m.loadPRs()
}

func (m model) selectedThreadID() string {
	if m.tab == tabThreads && m.threadCursor < len(m.threads) {
		return m.threads[m.threadCursor].ThreadID
	}
	if m.commentView.threadID != "" {
		return m.commentView.threadID
	}
	return ""
}

func (m model) selectedThreadLabel() string {
	if m.tab == tabThreads && m.threadCursor < len(m.threads) {
		t := m.threads[m.threadCursor]
		return lineLabel(t.Path, t.Line)
	}
	if m.commentView.path != "" {
		return lineLabel(m.commentView.path, &m.commentView.line)
	}
	return ""
}

// ---------- confirmations ----------

func (m model) handleConfirmKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.confirm.kind == confirmQuit {
		switch k.String() {
		case "1":
			return m.beginQuitSubmit("COMMENT")
		case "2":
			return m.beginQuitSubmit("APPROVE")
		case "3":
			return m.beginQuitSubmit("REQUEST_CHANGES")
		case "l":
			return m.backToPRList()
		case "n", "esc", "q":
			m.confirm = confirmState{kind: confirmNone}
			m.status = "Cancelled"
		}
		return m, nil
	}

	switch k.String() {
	case "y", "enter":
		kind := m.confirm.kind
		payload := m.confirm.payload
		m.confirm = confirmState{kind: confirmNone}
		pr := 0
		if m.selectedPR != nil {
			pr = m.selectedPR.Number
		}
		r := m.r
		switch kind {
		case confirmSubmit:
			m.loading = true
			m.status = "Submitting review…"
			reviewID := payload["reviewID"]
			event := payload["event"]
			if event == "" {
				event = "COMMENT"
			}
			body := payload["body"]
			return m, m.runAction("Submit review", func() (string, error) {
				return r.submitReview(SubmitOptions{PR: pr, ReviewID: reviewID, Event: event, Body: body})
			})
		case confirmResolve, confirmUnresolve:
			m.loading = true
			verb := payload["verb"]
			m.status = strings.Title(verb) + " thread…"
			id := payload["threadID"]
			return m, m.runAction(strings.Title(verb)+" thread", func() (string, error) {
				return r.resolveThread(pr, id, kind == confirmResolve)
			})
		}
	case "n", "esc", "q":
		m.confirm = confirmState{kind: confirmNone}
		m.status = "Cancelled"
	}
	return m, nil
}

// ---------- filter input ----------

func (m model) handleFilterKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "enter":
		m.filtering = false
		m.prFilter.Blur()
		m.prCursor = 0
		m.applySize()
		m.rebuild()
		return m, nil
	case "esc":
		m.filtering = false
		m.prFilter.Blur()
		m.prFilter.SetValue("")
		m.prCursor = 0
		m.applySize()
		m.rebuild()
		return m, nil
	}
	var cmd tea.Cmd
	m.prFilter, cmd = m.prFilter.Update(k)
	m.prCursor = 0
	m.rebuild()
	return m, cmd
}

// ---------- forms ----------

func textField(label, value, placeholder string) formField {
	t := textinput.New()
	t.SetValue(value)
	t.Placeholder = placeholder
	t.Prompt = ""
	return formField{label: label, kind: fieldText, text: t}
}

// hiddenField carries IDs needed by the CLI without displaying them.
func hiddenField(label, value string) formField {
	t := textinput.New()
	t.SetValue(value)
	t.Prompt = ""
	return formField{label: label, kind: fieldHidden, text: t}
}

func choiceField(label string, choices []string, current string) formField {
	idx := 0
	for i, c := range choices {
		if c == current {
			idx = i
		}
	}
	return formField{label: label, kind: fieldChoice, choices: choices, idx: idx}
}

func areaField(label, value, placeholder string, width int) formField {
	a := textarea.New()
	a.SetValue(value)
	a.Placeholder = placeholder
	a.SetWidth(width)
	a.SetHeight(4)
	a.ShowLineNumbers = false
	return formField{label: label, kind: fieldArea, area: a}
}

func (m model) newForm(kind formKind, title string, fields []formField) (model, tea.Cmd) {
	m.form = formState{kind: kind, title: title, fields: fields, focus: 0}
	m.applySize()
	for i, f := range fields {
		if f.kind != fieldHidden {
			return m, m.focusField(i)
		}
	}
	return m, nil
}

func nextVisibleField(fields []formField, from, delta int) int {
	if len(fields) == 0 {
		return -1
	}
	i := from
	for n := 0; n < len(fields); n++ {
		i = (i + delta + len(fields)) % len(fields)
		if fields[i].kind != fieldHidden {
			return i
		}
	}
	return from
}

func (m *model) focusField(i int) tea.Cmd {
	for j := range m.form.fields {
		switch m.form.fields[j].kind {
		case fieldArea:
			m.form.fields[j].area.Blur()
		case fieldText:
			m.form.fields[j].text.Blur()
		}
	}
	if i < 0 || i >= len(m.form.fields) {
		return nil
	}
	m.form.focus = i
	switch m.form.fields[i].kind {
	case fieldArea:
		return m.form.fields[i].area.Focus()
	case fieldText:
		return m.form.fields[i].text.Focus()
	default:
		return nil
	}
}

func (m model) openForm(kind formKind) (model, tea.Cmd) {
	w := 56
	if m.width > 30 {
		w = m.width - 16
	}
	fields := []formField{}
	switch kind {
	case formRepo:
		fields = []formField{textField("Repository (owner/repo)", m.r.Repo, "owner/repo")}
	case formFilter:
		fields = []formField{
			textField("Reviewer login", m.filters.Reviewer, "octocat"),
			textField("States (comma list)", m.filters.effectiveStates(), completedStates),
			textField("Tail replies (0 = all)", strconv.Itoa(m.filters.Tail), "0"),
		}
	case formStart:
		fields = []formField{textField("Commit SHA (optional)", m.commit, "leave blank for PR head")}
	case formAddComment:
		path, lineText, side, startText := "", "", "RIGHT", ""
		if m.tab == tabDiff {
			if start, end, ok := m.selectedDiffRange(); ok {
				path = end.path
				if end.line > 0 {
					lineText = strconv.Itoa(end.line)
				}
				if end.side != "" {
					side = end.side
				}
				if start.line > 0 && start.line != end.line {
					startText = strconv.Itoa(start.line)
				}
			}
		}
		fields = []formField{
			hiddenField("Pending review ID", m.pendingReviewID),
			textField("File path", path, "internal/service.go"),
			textField("Line", lineText, "42"),
			areaField("Comment body", "", "nit: prefer helper", w),
			choiceField("Diff side", []string{"RIGHT", "LEFT"}, side),
			textField("Start line (optional)", startText, ""),
			choiceField("Start side", []string{"RIGHT", "LEFT"}, side),
		}
	case formSubmit:
		fields = []formField{
			hiddenField("Pending review ID", m.pendingReviewID),
			choiceField("Event", []string{"COMMENT", "APPROVE", "REQUEST_CHANGES"}, "COMMENT"),
			areaField("Review body", "", "Summary of the review", w),
		}
	case formReply:
		fields = []formField{
			hiddenField("Thread ID", m.selectedThreadID()),
			areaField("Reply body", "", "Addressed in commit abc123", w),
			hiddenField("Pending review ID", m.pendingReviewID),
		}
	case formReviewID:
		fields = []formField{hiddenField("Pending review ID", m.pendingReviewID)}
	case formCommit:
		fields = []formField{textField("Commit SHA", m.commit, "abc123")}
	case formThreadID:
		fields = []formField{hiddenField("Thread ID", m.selectedThreadID())}
	}
	next, cmd := m.newForm(kind, formTitle(kind), fields)
	if kind == formAddComment {
		for i, f := range next.form.fields {
			if f.kind == fieldArea {
				cmd = next.focusField(i)
				break
			}
		}
	}
	return next, cmd
}

func formTitle(kind formKind) string {
	switch kind {
	case formRepo:
		return "Change repository"
	case formFilter:
		return "Review view filters"
	case formStart:
		return "Start pending review"
	case formAddComment:
		return "Add inline comment"
	case formSubmit:
		return "Submit review"
	case formReply:
		return "Reply to thread"
	case formReviewID:
		return "Set pending review"
	case formCommit:
		return "Set review commit"
	case formThreadID:
		return "Set thread"
	}
	return ""
}

func (m model) handleFormKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	s := k.String()
	switch s {
	case "esc":
		m.form = formState{kind: formNone}
		m.status = "Cancelled"
		return m, nil
	case "tab", "shift+tab":
		if m.form.kind == formAddComment {
			return m, nil // simple comment box: only the body is editable
		}
		delta := 1
		if s == "shift+tab" {
			delta = -1
		}
		return m, m.focusField(nextVisibleField(m.form.fields, m.form.focus, delta))
	case "ctrl+s":
		return m.submitForm()
	case "enter":
		f := &m.form.fields[m.form.focus]
		if f.kind == fieldArea {
			var cmd tea.Cmd
			f.area, cmd = f.area.Update(k)
			return m, cmd
		}
		next := nextVisibleField(m.form.fields, m.form.focus, 1)
		if next != m.form.focus {
			return m, m.focusField(next)
		}
		return m.submitForm()
	case "left":
		f := &m.form.fields[m.form.focus]
		if f.kind == fieldChoice && f.idx > 0 {
			f.idx--
		}
	case "right":
		f := &m.form.fields[m.form.focus]
		if f.kind == fieldChoice && f.idx < len(f.choices)-1 {
			f.idx++
		}
	}

	f := &m.form.fields[m.form.focus]
	var cmd tea.Cmd
	switch f.kind {
	case fieldArea:
		f.area, cmd = f.area.Update(k)
	default:
		f.text, cmd = f.text.Update(k)
	}
	return m, cmd
}

func (m model) submitForm() (model, tea.Cmd) {
	vals := make(map[string]string)
	for i, f := range m.form.fields {
		vals[strconv.Itoa(i)] = f.value()
	}
	kind := m.form.kind

	switch kind {
	case formRepo:
		repo := strings.TrimSpace(vals["0"])
		if repo == "" {
			m.status = "Repository cannot be empty"
			m.form = formState{kind: formNone}
			return m, nil
		}
		m.r.Repo = repo
		m.form = formState{kind: formNone}
		m.loading = true
		m.status = "Using " + repo
		return m, m.loadPRs()

	case formFilter:
		m.filters.Reviewer = strings.TrimSpace(vals["0"])
		m.filters.States = strings.TrimSpace(vals["1"])
		if n, err := strconv.Atoi(strings.TrimSpace(vals["2"])); err == nil && n >= 0 {
			m.filters.Tail = n
		}
		m.form = formState{kind: formNone}
		m.loading = true
		m.status = "Applying filters: " + m.filters.summary()
		return m, m.loadDetail()

	case formStart:
		m.commit = strings.TrimSpace(vals["0"])
		commit := m.commit
		m.form = formState{kind: formNone}
		m.loading = true
		return m, m.runAction("Prepare review", func() (string, error) {
			return m.r.prepareReview(m.prNumber(), commit)
		})

	case formAddComment:
		m.pendingReviewID = strings.TrimSpace(vals["0"])
		opts := AddCommentOptions{
			PR:        m.prNumber(),
			ReviewID:  m.pendingReviewID,
			Path:      strings.TrimSpace(vals["1"]),
			Line:      strings.TrimSpace(vals["2"]),
			Body:      vals["3"],
			Side:      vals["4"],
			StartLine: strings.TrimSpace(vals["5"]),
			StartSide: vals["6"],
		}
		m.form = formState{kind: formNone}
		if opts.ReviewID == "" || opts.Path == "" || opts.Line == "" || opts.Body == "" {
			m.status = "Review ID, path, line and body are required"
			return m, nil
		}
		m.loading = true
		return m, m.runAction("Add comment", func() (string, error) { return m.r.addComment(opts) })

	case formSubmit:
		m.pendingReviewID = strings.TrimSpace(vals["0"])
		opts := SubmitOptions{PR: m.prNumber(), ReviewID: m.pendingReviewID, Event: vals["1"], Body: vals["2"]}
		m.form = formState{kind: formNone}
		if opts.ReviewID == "" {
			m.status = "A pending review is required"
			return m, nil
		}
		m.confirm = confirmState{
			kind:    confirmSubmit,
			title:   "Submit review?",
			message: "This posts the review to GitHub.\nEvent: " + opts.Event,
			payload: map[string]string{"reviewID": opts.ReviewID, "event": opts.Event, "body": opts.Body},
		}
		return m, nil

	case formReply:
		opts := ReplyOptions{
			PR:       m.prNumber(),
			ThreadID: strings.TrimSpace(vals["0"]),
			Body:     vals["1"],
			ReviewID: strings.TrimSpace(vals["2"]),
		}
		m.form = formState{kind: formNone}
		if opts.ThreadID == "" || opts.Body == "" {
			m.status = "A thread and reply body are required"
			return m, nil
		}
		m.loading = true
		return m, m.runAction("Reply", func() (string, error) { return m.r.reply(opts) })

	case formReviewID:
		m.pendingReviewID = strings.TrimSpace(vals["0"])
		m.form = formState{kind: formNone}
		m.status = "Pending review updated"

	case formCommit:
		m.commit = strings.TrimSpace(vals["0"])
		m.form = formState{kind: formNone}
		m.status = "Commit: " + m.commit

	case formThreadID:
		m.form = formState{kind: formNone}
		m.status = "Thread selected"
	}
	return m, nil
}

func (m model) prNumber() int {
	if m.selectedPR == nil {
		return 0
	}
	return m.selectedPR.Number
}

// ---------- layout ----------

func (m *model) applySize() {
	// Header is 2 lines and footer is 3. The PR detail view adds one tab line;
	// the filter input adds one line when active.
	reserved := 5
	if m.view == viewPR {
		reserved++
	}
	if m.view == viewPRs && m.filtering {
		reserved++
	}
	h := m.height - reserved
	if h < 3 {
		h = 3
	}
	w := m.width - 2
	if w < 20 {
		w = 20
	}
	m.prViewport.Width = w
	m.prViewport.Height = h
	m.detailViewport.Width = w
	m.detailViewport.Height = h
	m.prFilter.Width = 40
	for i := range m.form.fields {
		switch m.form.fields[i].kind {
		case fieldArea:
			aw := m.width - 18
			if aw < 24 {
				aw = 24
			}
			m.form.fields[i].area.SetWidth(aw)
		case fieldText:
			m.form.fields[i].text.Width = m.width - 22
		}
	}
}

func (m *model) rebuild() {
	m.computeVisiblePRs()
	prContent, prLines := m.prListContent()
	m.prViewport.SetContent(prContent)
	m.prLines = prLines

	detailContent, detailLines := m.detailContent()
	m.detailViewport.SetContent(detailContent)
	m.detailLines = detailLines

	m.prCursor = clamp(m.prCursor, 0, max(0, len(m.visiblePRs)-1))
	m.commentCursor = clamp(m.commentCursor, 0, max(0, len(m.flat)-1))
	m.threadCursor = clamp(m.threadCursor, 0, max(0, len(m.threads)-1))
	m.ensureVisible()
}

func (m *model) computeVisiblePRs() {
	q := strings.ToLower(strings.TrimSpace(m.prFilter.Value()))
	m.visiblePRs = nil
	for i, pr := range m.prs {
		if q == "" {
			m.visiblePRs = append(m.visiblePRs, i)
			continue
		}
		hay := strings.ToLower(fmt.Sprintf("#%d %s %s %s %s", pr.Number, pr.Title, pr.Author.Login, pr.HeadRefName, pr.BaseRefName))
		if strings.Contains(hay, q) {
			m.visiblePRs = append(m.visiblePRs, i)
		}
	}
}

func (m *model) ensureVisible() {
	if m.view == viewPRs {
		m.scrollTo(&m.prViewport, m.prLines, m.prCursor)
		return
	}
	switch m.tab {
	case tabDiff:
		m.scrollTo(&m.detailViewport, m.diffRowScreens, m.diffCursorOrSplitCursor())
	case tabThreads:
		m.scrollTo(&m.detailViewport, m.detailLines, m.threadCursor)
	}
}

func (m model) diffCursorOrSplitCursor() int {
	if m.diffMode == diffSplit {
		return m.splitCursor
	}
	return m.diffCursor
}

func (m *model) scrollTo(vp *viewport.Model, lines []int, cursor int) {
	if cursor < 0 || cursor >= len(lines) || vp.Height <= 0 {
		return
	}
	line := lines[cursor]
	top := vp.YOffset
	bottom := top + vp.Height - 1
	if line < top {
		vp.SetYOffset(line)
	} else if line > bottom {
		vp.SetYOffset(line - vp.Height + 2)
	}
}

func (m *model) prListContent() (string, []int) {
	var b strings.Builder
	var lines []int
	if len(m.visiblePRs) == 0 {
		if m.loading && len(m.prs) == 0 {
			b.WriteString(hintStyle.Render("Loading pull requests…"))
		} else {
			b.WriteString(hintStyle.Render("No pull requests found. Press R to change repository or s to change state."))
		}
		return b.String(), lines
	}
	for pos, idx := range m.visiblePRs {
		pr := m.prs[idx]
		lines = append(lines, strings.Count(b.String(), "\n"))
		mark := plainMark
		if pos == m.prCursor {
			mark = selectedMark
		}
		title := pr.Title
		if pr.IsDraft {
			title += " " + badgeDraft
		}
		b.WriteString(fmt.Sprintf("%s %s %s\n", mark, keyStyle.Render(fmt.Sprintf("#%-5d", pr.Number)), title))
		meta := fmt.Sprintf("      %s • %s → %s • updated %s", pr.Author.Login, pr.HeadRefName, pr.BaseRefName, shortTime(pr.UpdatedAt))
		b.WriteString(subStyle.Render(meta) + "\n")
	}
	return b.String(), lines
}

func (m *model) detailContent() (string, []int) {
	m.flat = nil
	for ri, rev := range m.report.Reviews {
		for ci := range rev.Comments {
			m.flat = append(m.flat, flatComment{review: rev, comment: rev.Comments[ci]})
			_ = ri
			_ = ci
		}
	}
	switch m.tab {
	case tabOverview:
		content, _ := decorateLinks(m.overviewContent())
		return content, nil
	case tabDiff:
		return m.wrappedDiffContent(), nil
	case tabThreads:
		return m.threadsContent()
	}
	return "", nil
}

// parseDiff maps each patch row to the file/line/side an inline comment can
// target. Context and added lines live on the RIGHT side; deleted lines live
// on the LEFT side.
// commentedLines returns file:line keys for every line with an existing
// review comment, so the diff can highlight lines that were already discussed.
func (m *model) commentedLines() map[string]bool {
	set := make(map[string]bool)
	add := func(path string, line *int) {
		if path == "" || line == nil {
			return
		}
		set[path+":"+strconv.Itoa(*line)] = true
	}
	for _, rev := range m.report.Reviews {
		for i := range rev.Comments {
			add(rev.Comments[i].Path, rev.Comments[i].Line)
		}
	}
	for i := range m.threads {
		add(m.threads[i].Path, m.threads[i].Line)
	}
	for i := range m.reviewComments {
		add(m.reviewComments[i].Path, postedCommentLine(m.reviewComments[i]))
	}
	return set
}

func postedCommentLine(c PostedComment) *int {
	if c.Line != nil {
		return c.Line
	}
	return c.OriginalLine
}

func (m *model) parseDiff() []string {
	raw := strings.TrimRight(m.diffText, "\n")
	if strings.TrimSpace(raw) == "" {
		m.diffLines = nil
		m.diffRows = nil
		return nil
	}
	lines := strings.Split(raw, "\n")
	m.diffLines = make([]diffLineMeta, len(lines))
	m.diffRows = make([]int, len(lines))
	commented := m.commentedLines()

	path := ""
	oldNo, newNo := 0, 0
	for i, line := range lines {
		m.diffRows[i] = i
		switch {
		case strings.HasPrefix(line, "diff --git "):
			fields := strings.Fields(line)
			if len(fields) >= 4 {
				path = strings.TrimPrefix(fields[3], "b/")
			}
		case strings.HasPrefix(line, "+++ "):
			fields := strings.Fields(strings.TrimPrefix(line, "+++ "))
			if len(fields) > 0 {
				p := strings.TrimPrefix(fields[0], "b/")
				if p != "" && p != "/dev/null" {
					path = p
				}
			}
		case strings.HasPrefix(line, "--- "):
			if path == "" {
				fields := strings.Fields(strings.TrimPrefix(line, "--- "))
				if len(fields) > 0 {
					p := strings.TrimPrefix(fields[0], "a/")
					if p != "" && p != "/dev/null" {
						path = p
					}
				}
			}
		case strings.HasPrefix(line, "@@ "):
			if match := diffHunkRE.FindStringSubmatch(line); match != nil {
				oldNo, _ = strconv.Atoi(match[1])
				newNo, _ = strconv.Atoi(match[2])
			}
		case strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++"):
			if path != "" && newNo > 0 {
				m.diffLines[i] = diffLineMeta{
					path: path, line: newNo, newLine: newNo, side: "RIGHT", comment: true,
					hasComment: commented[path+":"+strconv.Itoa(newNo)],
				}
			}
			newNo++
		case strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---"):
			if path != "" && oldNo > 0 {
				m.diffLines[i] = diffLineMeta{
					path: path, line: oldNo, oldLine: oldNo, side: "LEFT", comment: true,
					hasComment: commented[path+":"+strconv.Itoa(oldNo)],
				}
			}
			oldNo++
		case strings.HasPrefix(line, " "):
			if path != "" && newNo > 0 {
				m.diffLines[i] = diffLineMeta{
					path: path, line: newNo, oldLine: oldNo, newLine: newNo, side: "RIGHT", comment: true,
					hasComment: commented[path+":"+strconv.Itoa(oldNo)] || commented[path+":"+strconv.Itoa(newNo)],
				}
			}
			oldNo++
			newNo++
		}
	}
	m.diffCursor = clamp(m.diffCursor, 0, max(0, len(m.diffLines)-1))
	m.buildSplitRows(lines)
	return lines
}

// buildSplitRows pairs consecutive deletions and additions into side-by-side
// rows. Context lines appear on both sides; file/hunk headers span the width.
func (m *model) buildSplitRows(lines []string) {
	rows := make([]splitRow, 0, len(lines))
	for i := 0; i < len(lines); {
		line := lines[i]
		meta := m.diffLines[i]
		if !meta.comment {
			rows = append(rows, splitRow{header: line})
			i++
			continue
		}
		if strings.HasPrefix(line, " ") {
			text := strings.TrimPrefix(line, " ")
			rows = append(rows, splitRow{
				left: diffCell{
					path: meta.path, text: text, sign: " ", line: meta.oldLine,
					side: "LEFT", comment: true, hasComment: meta.hasComment,
				},
				right: diffCell{
					path: meta.path, text: text, sign: " ", line: meta.newLine,
					side: "RIGHT", comment: true, hasComment: meta.hasComment,
				},
			})
			i++
			continue
		}

		var deletions, additions []diffCell
		for i < len(lines) {
			current := lines[i]
			if strings.HasPrefix(current, "-") && !strings.HasPrefix(current, "---") {
				deletions = append(deletions, diffCell{
					path: m.diffLines[i].path, text: strings.TrimPrefix(current, "-"), sign: "-",
					line: m.diffLines[i].oldLine, side: "LEFT", comment: true,
					hasComment: m.diffLines[i].hasComment,
				})
				i++
				continue
			}
			if strings.HasPrefix(current, "+") && !strings.HasPrefix(current, "+++") {
				additions = append(additions, diffCell{
					path: m.diffLines[i].path, text: strings.TrimPrefix(current, "+"), sign: "+",
					line: m.diffLines[i].newLine, side: "RIGHT", comment: true,
					hasComment: m.diffLines[i].hasComment,
				})
				i++
				continue
			}
			break
		}
		for j := 0; j < max(len(deletions), len(additions)); j++ {
			row := splitRow{}
			if j < len(deletions) {
				row.left = deletions[j]
			}
			if j < len(additions) {
				row.right = additions[j]
			}
			rows = append(rows, row)
		}
	}
	m.splitRows = rows
	m.splitRowNums = make([]int, len(rows))
	for i := range rows {
		m.splitRowNums[i] = i
	}
	m.splitCursor = clamp(m.splitCursor, 0, max(0, len(rows)-1))
}

func (m *model) diffContent() string {
	if m.loading && strings.TrimSpace(m.diffText) == "" {
		return hintStyle.Render("Loading diff…")
	}
	lines := m.parseDiff()
	if len(lines) == 0 {
		return hintStyle.Render("No diff for this PR. Press w to open it in the browser.")
	}
	var b strings.Builder
	for i, line := range lines {
		meta := m.diffLines[i]
		active := m.inSelectedRange(i) || i == m.diffCursor
		marker := gutterMarker(meta.hasComment, active)
		row := fmt.Sprintf("%4s %4s %s   %s", gutterNum(meta.oldLine), gutterNum(meta.newLine), marker, diffLineStyle(line))
		b.WriteString(row)
		if i < len(lines)-1 {
			b.WriteString("\n")
		}
	}
	return b.String()
}

func gutterNum(n int) string {
	if n <= 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// gutterMarker keeps selection and existing comments in the gutter so no
// background is painted across the whole diff line. It is always three cells
// wide: one cell for selection and two for the comment emoji.
func gutterMarker(hasComment, active bool) string {
	selected := " "
	if active {
		selected = diffSelectedMark
	}
	comment := "  "
	if hasComment {
		comment = diffCommentMark
	}
	return selected + comment
}

func (m *model) splitContent() string {
	if m.loading && strings.TrimSpace(m.diffText) == "" {
		return hintStyle.Render("Loading diff…")
	}
	m.parseDiff()
	if len(m.splitRows) == 0 {
		return hintStyle.Render("No diff for this PR. Press w to open it in the browser.")
	}
	textWidth := m.splitTextWidth() // number (4) + gutter marker (3) + cell space (1)

	var b strings.Builder
	activeSide := m.diffSide
	if m.selAnchor >= 0 {
		activeSide = m.selSide
	}
	for i, row := range m.splitRows {
		var rendered string
		if row.header != "" {
			rendered = titleStyle.Render(row.header)
		} else {
			selected := m.inSelectedRange(i)
			cursor := i == m.splitCursor
			leftActive := (selected && activeSide == 0) || (cursor && m.diffSide == 0)
			rightActive := (selected && activeSide == 1) || (cursor && m.diffSide == 1)
			left := splitCellView(row.left, textWidth, leftActive)
			right := splitCellView(row.right, textWidth, rightActive)
			rendered = left + lipgloss.NewStyle().Foreground(borderC).Render(" │ ") + right
		}
		b.WriteString(rendered)
		if i < len(m.splitRows)-1 {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// wrappedDiffContent renders diff rows with long lines wrapped to at most
// diffLineLimit columns. It also records the mapping used by mouse clicks so
// every wrapped segment still selects the same logical diff row.
func (m *model) wrappedDiffContent() string {
	if m.loading && strings.TrimSpace(m.diffText) == "" {
		m.diffScreenRows = nil
		m.diffRowScreens = nil
		return m.diffContent()
	}
	lines := m.parseDiff()
	if len(lines) == 0 {
		m.diffScreenRows = nil
		m.diffRowScreens = nil
		return m.diffContent()
	}
	if m.diffMode == diffSplit {
		return m.wrappedSplitContent()
	}
	return m.wrappedUnifiedContent(lines)
}

func (m *model) wrappedUnifiedContent(lines []string) string {
	codeWidth := m.diffCodeWidth()
	out := make([]string, 0, len(lines)*2)
	m.diffScreenRows = make([]int, 0, len(lines)*2)
	m.diffRowScreens = make([]int, len(lines))
	blankPrefix := strings.Repeat(" ", 16)
	for i, line := range lines {
		meta := m.diffLines[i]
		active := m.inSelectedRange(i) || i == m.diffCursor
		marker := gutterMarker(meta.hasComment, active)
		prefix := fmt.Sprintf("%4s %4s %s   ", gutterNum(meta.oldLine), gutterNum(meta.newLine), marker)
		segments := wrapPlainText(line, codeWidth)
		m.diffRowScreens[i] = len(out)
		for j, segment := range segments {
			gutter := prefix
			if j > 0 {
				gutter = blankPrefix
			}
			out = append(out, padDisplayWidth(gutter+diffTextStyle(segment, line), m.diffWrapWidth()))
			m.diffScreenRows = append(m.diffScreenRows, i)
		}
	}
	return strings.Join(out, "\n")
}

func (m *model) wrappedSplitContent() string {
	m.parseDiff()
	textWidth := m.splitTextWidth()
	totalWidth := m.diffWrapWidth()
	separator := lipgloss.NewStyle().Foreground(borderC).Render(" │ ")
	blankPrefix := strings.Repeat(" ", 8)
	out := make([]string, 0, len(m.splitRows)*2)
	m.diffScreenRows = make([]int, 0, len(m.splitRows)*2)
	m.diffRowScreens = make([]int, len(m.splitRows))
	activeSide := m.diffSide
	if m.selAnchor >= 0 {
		activeSide = m.selSide
	}
	for i, row := range m.splitRows {
		m.diffRowScreens[i] = len(out)
		if row.header != "" {
			for _, segment := range wrapPlainText(row.header, totalWidth) {
				out = append(out, padDisplayWidth(titleStyle.Render(segment), totalWidth))
				m.diffScreenRows = append(m.diffScreenRows, i)
			}
			continue
		}
		selected := m.inSelectedRange(i)
		cursor := i == m.splitCursor
		leftActive := (selected && activeSide == 0) || (cursor && m.diffSide == 0)
		rightActive := (selected && activeSide == 1) || (cursor && m.diffSide == 1)
		leftSegments := wrapPlainText(row.left.text, textWidth)
		rightSegments := wrapPlainText(row.right.text, textWidth)
		for j := 0; j < max(len(leftSegments), len(rightSegments)); j++ {
			leftPrefix, rightPrefix := blankPrefix, blankPrefix
			if j == 0 {
				leftMark := gutterMarker(row.left.hasComment, leftActive && row.left.line > 0)
				rightMark := gutterMarker(row.right.hasComment, rightActive && row.right.line > 0)
				leftPrefix = fmt.Sprintf("%4s%s ", gutterNum(row.left.line), leftMark)
				rightPrefix = fmt.Sprintf("%4s%s ", gutterNum(row.right.line), rightMark)
			}
			left := ""
			if j < len(leftSegments) {
				left = signTextStyle(leftSegments[j], row.left.sign)
			}
			right := ""
			if j < len(rightSegments) {
				right = signTextStyle(rightSegments[j], row.right.sign)
			}
			rowText := leftPrefix + padDisplayWidth(left, textWidth) + separator +
				rightPrefix + padDisplayWidth(right, textWidth)
			out = append(out, padDisplayWidth(rowText, totalWidth))
			m.diffScreenRows = append(m.diffScreenRows, i)
		}
	}
	return strings.Join(out, "\n")
}

func splitCellView(cell diffCell, textWidth int, active bool) string {
	marker := gutterMarker(cell.hasComment, active && cell.line > 0)
	body := truncateToWidth(cell.text, textWidth)
	switch cell.sign {
	case "+":
		body = lipgloss.NewStyle().Foreground(green).Render(body)
	case "-":
		body = lipgloss.NewStyle().Foreground(red).Render(body)
	}
	pad := strings.Repeat(" ", max(0, textWidth-lipgloss.Width(body)))
	return fmt.Sprintf("%4s%s ", gutterNum(cell.line), marker) + body + pad
}

func padDisplayWidth(s string, width int) string {
	if w := lipgloss.Width(s); w < width {
		return s + strings.Repeat(" ", width-w)
	}
	return s
}

// wrapPlainText wraps plain diff text by terminal columns. It breaks long
// words rather than clipping them, and always returns at least one segment.
func wrapPlainText(s string, width int) []string {
	if width <= 0 {
		return []string{""}
	}
	if s == "" {
		return []string{""}
	}
	var (
		out []string
		b   strings.Builder
		col int
	)
	for _, r := range s {
		w := lipgloss.Width(string(r))
		if w <= 0 {
			w = 1
		}
		if col+w > width && col > 0 {
			out = append(out, b.String())
			b.Reset()
			col = 0
		}
		b.WriteRune(r)
		col += w
	}
	return append(out, b.String())
}

func truncateToWidth(s string, width int) string {
	if width <= 1 {
		return ""
	}
	if lipgloss.Width(s) <= width {
		return s
	}
	runes := []rune(s)
	if len(runes) >= width {
		return string(runes[:width-1]) + "…"
	}
	return s
}

func findLinks(content string) []linkRegion {
	var regions []linkRegion
	for lineNo, rawLine := range strings.Split(content, "\n") {
		plain := ansiEscapeRE.ReplaceAllString(rawLine, "")
		for _, loc := range urlRE.FindAllStringIndex(plain, -1) {
			matched := strings.TrimRight(plain[loc[0]:loc[1]], ".,;:!?)]}")
			if matched == "" {
				continue
			}
			end := loc[0] + len(matched)
			regions = append(regions, linkRegion{
				line:  lineNo,
				start: lipgloss.Width(plain[:loc[0]]),
				end:   lipgloss.Width(plain[:end]),
				url:   matched,
			})
		}
	}
	return regions
}

func decorateLinks(content string) (string, []linkRegion) {
	regions := findLinks(content)
	lines := strings.Split(content, "\n")
	for lineNo := range lines {
		urls := make(map[string]bool)
		for _, region := range regions {
			if region.line == lineNo {
				urls[region.url] = true
			}
		}
		ordered := make([]string, 0, len(urls))
		for url := range urls {
			ordered = append(ordered, url)
		}
		sort.Slice(ordered, func(i, j int) bool { return len(ordered[i]) > len(ordered[j]) })
		for _, url := range ordered {
			lines[lineNo] = strings.ReplaceAll(lines[lineNo], url, linkStyle.Render(url))
		}
	}
	return strings.Join(lines, "\n"), regions
}

func diffLineStyle(line string) string {
	return diffTextStyle(line, line)
}

// diffTextStyle styles a wrapped fragment using the original line's class.
func diffTextStyle(text, original string) string {
	switch {
	case strings.HasPrefix(original, "diff --git"), strings.HasPrefix(original, "index "):
		return titleStyle.Render(text)
	case strings.HasPrefix(original, "@@"):
		return keyStyle.Render(text)
	case strings.HasPrefix(original, "+") && !strings.HasPrefix(original, "+++"):
		return lipgloss.NewStyle().Foreground(green).Render(text)
	case strings.HasPrefix(original, "-") && !strings.HasPrefix(original, "---"):
		return lipgloss.NewStyle().Foreground(red).Render(text)
	default:
		return text
	}
}

func signTextStyle(text, sign string) string {
	switch sign {
	case "+":
		return lipgloss.NewStyle().Foreground(green).Render(text)
	case "-":
		return lipgloss.NewStyle().Foreground(red).Render(text)
	default:
		return text
	}
}

func (m *model) reviewContent() (string, []int) {
	var b strings.Builder
	var lines []int
	if len(m.flat) == 0 {
		b.WriteString(hintStyle.Render("No inline comments. Press f for filters, c to add one, or 2 for the diff / 3 for threads."))
		return b.String(), lines
	}
	for i, item := range m.flat {
		c := item.comment
		lines = append(lines, strings.Count(b.String(), "\n"))
		mark := plainMark
		if i == m.commentCursor {
			mark = selectedMark
		}
		status := badgeUnresolved
		if c.IsResolved {
			status = badgeResolved
		}
		outdated := ""
		if c.IsOutdated {
			outdated = " " + badgeOutdated
		}
		head := fmt.Sprintf("%s %s %s %s%s", mark, status, titleStyle.Render(lineLabel(c.Path, c.Line)), outdated, subStyle.Render("by "+c.AuthorLogin))
		b.WriteString(head + "\n")
		b.WriteString(subStyle.Render("      "+shortTime(c.CreatedAt)) + "\n")
		b.WriteString(indentLines(wrapText(c.Body, m.detailViewport.Width-10), "      ", m.detailViewport.Width-10))

		if m.expanded[c.ThreadID] {
			for _, reply := range c.ThreadComments {
				b.WriteString("      " + keyStyle.Render("↳ "+reply.Login()) + subStyle.Render(" "+shortTime(reply.CreatedAt)) + "\n")
				b.WriteString(indentLines(wrapText(reply.Body, m.detailViewport.Width-14), "        ", m.detailViewport.Width-14))
			}
		} else if len(c.ThreadComments) > 0 {
			b.WriteString(subStyle.Render(fmt.Sprintf("      %d reply/replies — enter to expand\n", len(c.ThreadComments))))
		}
		b.WriteString("\n")
	}
	return b.String(), lines
}

func checkIcon(bucket, state string) string {
	v := strings.ToLower(strings.TrimSpace(bucket) + " " + strings.TrimSpace(state))
	switch {
	case strings.Contains(v, "pass"), strings.Contains(v, "success"):
		return okStyle.Render("✓")
	case strings.Contains(v, "fail"), strings.Contains(v, "error"), strings.Contains(v, "timed_out"):
		return errorStyle.Render("✗")
	case strings.Contains(v, "pending"), strings.Contains(v, "progress"), strings.Contains(v, "queue"), strings.Contains(v, "wait"):
		return keyStyle.Render("◌")
	case strings.Contains(v, "skip"), strings.Contains(v, "cancel"), strings.Contains(v, "neutral"):
		return hintStyle.Render("–")
	default:
		return hintStyle.Render("•")
	}
}

func timelineLabel(e TimelineEvent) string {
	actor := e.User.Login
	if actor == "" {
		actor = e.Actor.Login
	}
	if actor == "" {
		actor = "github"
	}
	when := e.SubmittedAt
	if when == "" {
		when = e.CreatedAt
	}
	suffix := ""
	if when != "" {
		suffix = "  " + subStyle.Render(shortTime(when))
	}
	body := strings.TrimSpace(strings.ReplaceAll(e.Body, "\n", " "))
	if len([]rune(body)) > 90 {
		body = string([]rune(body)[:89]) + "…"
	}
	switch e.Event {
	case "reviewed":
		return actor + " reviewed " + strings.ToLower(e.State) + suffix
	case "commented":
		if body != "" {
			return actor + " commented: " + body + suffix
		}
		return actor + " commented" + suffix
	case "labeled":
		return actor + " added label " + e.Label.Name + suffix
	case "unlabeled":
		return actor + " removed label " + e.Label.Name + suffix
	case "review_requested":
		return actor + " requested a review" + suffix
	case "ready_for_review":
		return actor + " marked ready for review" + suffix
	case "committed":
		sha := e.SHA
		if len(sha) > 7 {
			sha = sha[:7]
		}
		message := strings.TrimSpace(e.Message)
		if message == "" {
			message = "commit"
		}
		return "commit " + sha + " " + message + suffix
	default:
		return actor + " " + strings.ReplaceAll(e.Event, "_", " ") + suffix
	}
}

func (m *model) overviewContent() string {
	content, _ := m.overviewContentWithRegions()
	return content
}

func (m *model) overviewContentWithRegions() (string, []mediaRegion) {
	if m.selectedPR == nil {
		return hintStyle.Render("No pull request selected."), nil
	}
	pr := *m.selectedPR
	if m.loading && strings.TrimSpace(pr.Title) == "" {
		return hintStyle.Render(fmt.Sprintf("Loading PR #%d…", pr.Number)), nil
	}
	width := m.detailViewport.Width - 4
	if width < 20 {
		width = 20
	}
	var b strings.Builder
	var regions []mediaRegion
	section := func(name string) {
		b.WriteString("\n" + keyStyle.Render(name) + "\n")
	}
	writeWrapped := func(s string) {
		display := m.hideMediaURLs(strings.TrimSpace(s))
		b.WriteString(indentLines(wrapText(display, width), "  ", width))
		regions = append(regions, m.writeMediaPreviews(&b, s, width)...)
	}

	title := fmt.Sprintf("#%d  %s", pr.Number, pr.Title)
	if pr.IsDraft {
		title += " " + badgeDraft
	}
	b.WriteString(titleStyle.Render(title) + "\n")
	b.WriteString(subStyle.Render(fmt.Sprintf("%s  •  %s → %s  •  updated %s", stateBadge(pr.State), pr.Author.Login, pr.HeadRefName, shortTime(pr.UpdatedAt))) + "\n")
	b.WriteString(subStyle.Render(pr.URL) + "\n")
	head := pr.HeadRefOid
	if len(head) > 7 {
		head = head[:7]
	}
	if head == "" {
		head = "—"
	}
	commitWord := "commits"
	if len(pr.Commits) == 1 {
		commitWord = "commit"
	}
	b.WriteString(subStyle.Render(fmt.Sprintf("+%d / −%d  •  %d files  •  %d %s  •  head %s", pr.Additions, pr.Deletions, pr.ChangedFiles, len(pr.Commits), commitWord, head)) + "\n")

	section("Status")
	mergeParts := []string{}
	if pr.Mergeable != "" {
		mergeParts = append(mergeParts, strings.ReplaceAll(pr.Mergeable, "_", " "))
	}
	if pr.MergeStateStatus != "" {
		mergeParts = append(mergeParts, strings.ReplaceAll(pr.MergeStateStatus, "_", " "))
	}
	if pr.ReviewDecision != "" {
		mergeParts = append(mergeParts, "review "+strings.ReplaceAll(pr.ReviewDecision, "_", " "))
	}
	if len(mergeParts) == 0 {
		mergeParts = append(mergeParts, "unknown")
	}
	b.WriteString("  " + subStyle.Render(strings.Join(mergeParts, "  •  ")) + "\n")

	section("Description")
	body := strings.TrimSpace(pr.Body)
	if body == "" {
		b.WriteString(hintStyle.Render("  No description provided."))
	} else {
		writeWrapped(body)
	}

	section("Reviews")
	if len(m.reviews) == 0 {
		b.WriteString(hintStyle.Render("  No reviews yet."))
	} else {
		for i, rev := range m.reviews {
			if i >= 8 {
				b.WriteString(hintStyle.Render(fmt.Sprintf("  +%d more", len(m.reviews)-i)) + "\n")
				break
			}
			handle := "@" + rev.Author.Login
			if rev.Author.Login == "" {
				handle = "unknown"
			}
			b.WriteString("  " + stateBadge(rev.State) + " " + subStyle.Render(handle) + "\n")
		}
	}

	section("Posted comments")
	postedCount := len(m.reviewComments) + len(m.issueComments)
	if postedCount == 0 {
		b.WriteString(hintStyle.Render("  No posted comments yet."))
	} else {
		shown := 0
		for _, c := range m.reviewComments {
			if shown >= 8 {
				b.WriteString(hintStyle.Render(fmt.Sprintf("  +%d more", postedCount-shown)) + "\n")
				break
			}
			handle := "@" + c.Author.Login
			if c.Author.Login == "" {
				handle = "unknown"
			}
			where := c.Path
			if line := postedCommentLine(c); line != nil && *line > 0 {
				where += ":" + strconv.Itoa(*line)
			}
			if where == "" {
				where = "diff"
			}
			b.WriteString("  " + keyStyle.Render(handle) + " " + subStyle.Render(where+"  "+shortTime(c.CreatedAt)) + "\n")
			writeWrapped(c.Body)
			shown++
		}
		for _, c := range m.issueComments {
			if shown >= 8 {
				b.WriteString(hintStyle.Render(fmt.Sprintf("  +%d more", postedCount-shown)) + "\n")
				break
			}
			handle := "@" + c.Author.Login
			if c.Author.Login == "" {
				handle = "unknown"
			}
			b.WriteString("  " + keyStyle.Render(handle) + " " + subStyle.Render("conversation  "+shortTime(c.CreatedAt)) + "\n")
			writeWrapped(c.Body)
			shown++
		}
	}

	section("Labels and people")
	var people []string
	for _, label := range pr.Labels {
		people = append(people, "label "+label.Name)
	}
	for _, assignee := range pr.Assignees {
		people = append(people, "assignee @"+assignee.Login)
	}
	for _, req := range pr.ReviewRequests {
		name := req.Login
		if name == "" {
			name = req.Name
		}
		people = append(people, "requested @"+name)
	}
	if len(people) == 0 {
		b.WriteString(hintStyle.Render("  None."))
	} else {
		b.WriteString("  " + subStyle.Render(strings.Join(people, "  •  ")) + "\n")
	}

	section("Checks")
	if len(m.checks) == 0 {
		b.WriteString(hintStyle.Render("  No checks reported."))
	} else {
		for i, check := range m.checks {
			if i >= 12 {
				b.WriteString(hintStyle.Render(fmt.Sprintf("  +%d more", len(m.checks)-i)) + "\n")
				break
			}
			line := checkIcon(check.Bucket, check.State) + " " + check.Name
			if check.Workflow != "" && check.Workflow != check.Name {
				line += "  " + subStyle.Render(check.Workflow)
			}
			if check.Description != "" {
				line += "  " + hintStyle.Render(truncateToWidth(check.Description, 70))
			}
			if t := shortTime(check.CompletedAt); t != "—" {
				line += "  " + subStyle.Render(t)
			}
			b.WriteString("  " + line + "\n")
			if check.Link != "" {
				b.WriteString("    " + hintStyle.Render(check.Link) + "\n")
			}
		}
	}

	section("Commit statuses")
	if len(m.commitStatus.Statuses) == 0 {
		b.WriteString(hintStyle.Render("  No legacy commit statuses."))
	} else {
		if m.commitStatus.State != "" {
			b.WriteString("  combined " + stateBadge(m.commitStatus.State) + "\n")
		}
		for i, status := range m.commitStatus.Statuses {
			if i >= 10 {
				b.WriteString(hintStyle.Render(fmt.Sprintf("  +%d more", len(m.commitStatus.Statuses)-i)) + "\n")
				break
			}
			line := checkIcon("", status.State) + " " + status.Context + "  " + stateBadge(status.State)
			if status.Description != "" {
				line += "  " + hintStyle.Render(truncateToWidth(status.Description, 70))
			}
			b.WriteString("  " + line + "\n")
			if status.TargetURL != "" {
				b.WriteString("    " + hintStyle.Render(status.TargetURL) + "\n")
			}
		}
	}

	section("Check output and annotations")
	hasOutput := false
	for _, run := range m.checkRuns {
		app := run.App.Name
		if app == "" {
			app = run.App.Slug
		}
		state := run.Conclusion
		if state == "" {
			state = run.Status
		}
		label := run.Name
		if app != "" && !strings.EqualFold(app, run.Name) {
			label += "  " + subStyle.Render("["+app+"]")
		}
		b.WriteString("  " + checkIcon("", state) + " " + label + "  " + stateBadge(state) + "\n")
		hasOutput = true
		if run.Output.Title != "" {
			b.WriteString("    " + keyStyle.Render(run.Output.Title) + "\n")
		}
		if summary := strings.TrimSpace(run.Output.Summary); summary != "" {
			writeWrapped(truncateToWidth(summary, 600))
		}
		if text := strings.TrimSpace(run.Output.Text); text != "" {
			writeWrapped(truncateToWidth(text, 600))
		}
		annotations := m.annotations[run.ID]
		for i, annotation := range annotations {
			if i >= 5 {
				b.WriteString("    " + hintStyle.Render(fmt.Sprintf("+%d more annotations", len(annotations)-i)) + "\n")
				break
			}
			where := annotation.Path
			if annotation.Line > 0 {
				where += ":" + strconv.Itoa(annotation.Line)
			}
			line := "    " + checkIcon("", annotation.Level) + " " + where
			if annotation.Title != "" {
				line += "  " + keyStyle.Render(annotation.Title)
			}
			b.WriteString(line + "\n")
			if message := strings.TrimSpace(annotation.Message); message != "" {
				writeWrapped(truncateToWidth(message, 400))
			}
		}
	}
	if !hasOutput {
		b.WriteString(hintStyle.Render("  No check output reported."))
	}

	section("Recent activity")
	if len(m.timeline) == 0 {
		b.WriteString(hintStyle.Render("  No recent activity."))
	} else {
		start := len(m.timeline) - 8
		if start < 0 {
			start = 0
		}
		for i := len(m.timeline) - 1; i >= start; i-- {
			// Conversation comments are shown in "Posted comments" with their
			// bodies, so don't repeat them as bare timeline events.
			if m.timeline[i].Event == "commented" {
				continue
			}
			b.WriteString("  " + timelineLabel(m.timeline[i]) + "\n")
		}
	}
	return b.String(), regions
}

func (m *model) threadsContent() (string, []int) {
	var b strings.Builder
	var lines []int
	if len(m.threads) == 0 {
		b.WriteString(hintStyle.Render("No threads. Press m to include threads from all reviewers."))
		return b.String(), lines
	}
	for i, t := range m.threads {
		lines = append(lines, strings.Count(b.String(), "\n"))
		mark := plainMark
		if i == m.threadCursor {
			mark = selectedMark
		}
		status := badgeUnresolved
		if t.IsResolved {
			status = badgeResolved
			if t.ResolvedBy != "" {
				status += " " + subStyle.Render("by "+t.ResolvedBy)
			}
		}
		outdated := ""
		if t.IsOutdated {
			outdated = " " + badgeOutdated
		}
		b.WriteString(fmt.Sprintf("%s %s %s%s %s\n", mark, status, titleStyle.Render(lineLabel(t.Path, t.Line)), outdated, subStyle.Render(shortTime(t.UpdatedAt))))
	}
	return b.String(), lines
}

func shortTime(s string) string {
	if s == "" {
		return "—"
	}
	if len(s) >= 19 {
		return s[:10] + " " + s[11:19]
	}
	return s
}

// ---------- view ----------

func (m model) View() string {
	if !m.ready {
		return "Preparing…"
	}
	base := m.renderBase()
	switch {
	case m.commentView.open:
		return m.overlayCommentView(base)
	case m.help:
		return m.centerModal(m.renderHelp())
	case m.form.kind == formAddComment:
		return m.overlayCommentBox(base)
	case m.form.kind != formNone:
		return m.centerModal(m.renderForm())
	case m.confirm.kind != confirmNone:
		return m.centerModal(m.renderConfirm())
	}
	return base
}

func (m model) reviewStatusSummary() string {
	var parts []string
	seen := make(map[string]bool)
	for _, rev := range m.reviews {
		state := strings.ToUpper(strings.TrimSpace(rev.State))
		if state == "" || state == "PENDING" || state == "DISMISSED" {
			continue
		}
		login := strings.TrimSpace(rev.Author.Login)
		if login != "" {
			if seen[login] {
				continue
			}
			seen[login] = true
		}
		label := stateBadge(state)
		if login != "" {
			label += " " + hintStyle.Render("@"+login)
		}
		parts = append(parts, label)
	}
	if len(parts) == 0 {
		return ""
	}
	if len(parts) > 3 {
		parts = append(append([]string(nil), parts[:3]...), hintStyle.Render(fmt.Sprintf("+%d more", len(parts)-3)))
	}
	return "  " + hintStyle.Render("reviews:") + " " + strings.Join(parts, "  ")
}

func (m model) renderBase() string {
	var header strings.Builder
	repo := m.r.Repo
	if repo == "" {
		repo = subStyle.Render("(no repo — press R)")
	}
	header.WriteString(titleStyle.Render("gh-pr-review-tui") + "  " + subStyle.Render("repo: "+repo))
	if m.selectedPR != nil && m.view == viewPR {
		header.WriteString("  " + keyStyle.Render(fmt.Sprintf("PR #%d", m.selectedPR.Number)))
		header.WriteString(m.reviewStatusSummary())
	}
	if m.loading {
		header.WriteString("  " + m.spinner.View())
	}

	var body string
	if m.view == viewPRs {
		filterLine := ""
		if m.filtering {
			filterLine = m.prFilter.View() + "\n"
		}
		body = filterLine + m.prViewport.View()
	} else {
		body = m.renderTabs() + "\n" + m.detailViewport.View()
	}

	footer := m.renderFooter()
	return headerStyle.Width(max(0, m.width-2)).Render(header.String()) + "\n" + body + "\n" + footerStyle.Width(max(0, m.width-2)).Render(footer)
}

func (m model) renderTabs() string {
	labels := []string{"1 Overview", "2 Diff"}
	parts := make([]string, len(labels))
	for i, label := range labels {
		if tabKind(i) == m.tab {
			parts[i] = tabActive.Render(label)
		} else {
			parts[i] = tabIdle.Render(label)
		}
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, parts...)
}

func (m model) quitHint() string {
	if m.launchedWithPR {
		return "submit & quit"
	}
	return "submit & back"
}

func (m model) renderFooter() string {
	status := m.status
	if m.err != nil {
		status = errorStyle.Render("✗ " + m.err.Error())
	} else if !m.loading && status != "" {
		status = okStyle.Render(status)
	}
	var keys string
	if m.view == viewPRs {
		keys = "j/k move • enter open • / filter • s state • R repo • r refresh • ? help • q quit"
	} else if m.tab == tabOverview {
		keys = "1 overview • 2 diff • q " + m.quitHint() + " • ctrl+r sync • w browser • l list"
	} else {
		keys = "j/k select • drag/shift-click range • enter/c comment • click 🗨 view • s split/unified • t start • q " + m.quitHint() + " • ctrl+r sync • w browser • l list"
	}
	return status + "\n" + hintStyle.Render(keys)
}

func (m model) formValue(label string) string {
	for _, f := range m.form.fields {
		if f.label == label {
			return f.value()
		}
	}
	return ""
}

// renderCommentBox is intentionally small: only the comment body is editable.
// File, line, and side are shown as context and carried in hidden form fields.
func (m model) renderCommentBox() string {
	path := m.formValue("File path")
	line := m.formValue("Line")
	start := m.formValue("Start line (optional)")
	side := m.formValue("Diff side")
	where := "inline comment"
	if path != "" && line != "" {
		if start != "" && start != line {
			where = path + ":" + start + "-" + line
		} else {
			where = path + ":" + line
		}
		if side != "" {
			where += " (" + side + ")"
		}
	}
	body := ""
	for _, f := range m.form.fields {
		if f.kind == fieldArea {
			body = f.area.View()
			break
		}
	}
	var b strings.Builder
	b.WriteString(keyStyle.Render(where) + "\n")
	b.WriteString(body + "\n")
	b.WriteString(hintStyle.Render("ctrl+s submit • esc cancel"))
	width := m.width - 4
	if width < 30 {
		width = 30
	}
	return simpleBoxStyle.Width(width).Render(b.String())
}

func (m model) overlayCommentBox(base string) string {
	return m.overlayBox(base, m.renderCommentBox())
}

func (m model) renderCommentView() string {
	view, _ := m.renderCommentViewWithRegions()
	return view
}

func (m model) renderCommentViewWithRegions() (string, []mediaRegion) {
	v := m.commentView
	where := v.path
	if v.line > 0 {
		where += ":" + strconv.Itoa(v.line)
	}
	var b strings.Builder
	var regions []mediaRegion
	b.WriteString(keyStyle.Render("💬 "+where) + "\n")
	b.WriteString("\n")
	for i, c := range v.comments {
		if i > 0 {
			b.WriteString("\n")
		}
		author := c.Login()
		if author == "" {
			author = "unknown"
		}
		if !strings.HasPrefix(author, "@") {
			author = "@" + author
		}
		b.WriteString(keyStyle.Render(author) + " " + subStyle.Render(shortTime(c.CreatedAt)) + "\n")
		width := m.width - 12
		if width < 20 {
			width = 20
		}
		b.WriteString(indentLines(wrapText(m.hideMediaURLs(c.Body), width), "  ", width))
		regions = append(regions, m.writeMediaPreviews(&b, c.Body, width)...)
	}
	b.WriteString(syncButtonStyle.Render("[ Reply ]") + " " + hintStyle.Render("(or press r)") + "\n")
	b.WriteString(hintStyle.Render("click links to open • click or esc/enter to close"))
	width := m.width - 4
	if width < 30 {
		width = 30
	}
	boxed := simpleBoxStyle.Width(width).Render(b.String())
	// The box adds one border row and one border plus padding column.
	for i := range regions {
		regions[i].line++
		regions[i].start += 2
		regions[i].end += 2
	}
	decorated, _ := decorateLinks(boxed)
	return decorated, regions
}

func (m model) overlayCommentView(base string) string {
	return m.overlayBox(base, m.renderCommentView())
}

// commentReplyBounds returns the screen row and display-column range of the
// clickable [ Reply ] button. Restricting clicks to the button avoids treating
// unrelated clicks on the same row (for example, a diff bubble behind the
// overlay) as a reply.
func (m model) commentReplyBounds() (row, start, end int) {
	boxLines := strings.Split(m.renderCommentView(), "\n")
	baseLines := strings.Split(m.renderBase(), "\n")
	top := m.overlayY(len(boxLines), len(baseLines))
	for i, line := range boxLines {
		plain := ansiEscapeRE.ReplaceAllString(line, "")
		idx := strings.Index(plain, "[ Reply ]")
		if idx < 0 {
			continue
		}
		start = lipgloss.Width(plain[:idx])
		end = start + lipgloss.Width("[ Reply ]") - 1
		return top + i, start, end
	}
	return -1, 0, 0
}

func (m model) commentReplyScreenRow() int {
	row, _, _ := m.commentReplyBounds()
	return row
}

func (m model) overlayY(boxLineCount, baseLineCount int) int {
	y := m.height - boxLineCount - 2
	if y < 2 {
		y = 2
	}
	if y+boxLineCount > baseLineCount {
		y = baseLineCount - boxLineCount
	}
	if y < 0 {
		y = 0
	}
	return y
}

func (m model) overlayBox(base, box string) string {
	if m.width <= 0 || m.height <= 0 {
		return box
	}
	baseLines := strings.Split(base, "\n")
	boxLines := strings.Split(box, "\n")
	y := m.overlayY(len(boxLines), len(baseLines))
	out := append([]string(nil), baseLines...)
	for i, line := range boxLines {
		padded := line + strings.Repeat(" ", max(0, m.width-lipgloss.Width(line)))
		if y+i < len(out) {
			out[y+i] = padded
			continue
		}
		out = append(out, padded)
	}
	return strings.Join(out, "\n")
}

func (m model) renderForm() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render(m.form.title) + "\n\n")
	for i, f := range m.form.fields {
		if f.kind == fieldHidden {
			continue
		}
		prefix := "  "
		if i == m.form.focus {
			prefix = selectedMark + " "
		}
		b.WriteString(prefix + f.label + "\n")
		indent := "    "
		switch f.kind {
		case fieldChoice:
			b.WriteString(indent + choiceView(f) + "\n")
		case fieldArea:
			b.WriteString(indent + f.area.View() + "\n")
		default:
			b.WriteString(indent + f.text.View() + "\n")
		}
		b.WriteString("\n")
	}
	b.WriteString(hintStyle.Render("tab/shift+tab: switch • ←/→: choice • enter: next/submit • ctrl+s: submit • esc: cancel"))
	return modalStyle.Render(b.String())
}

func choiceView(f formField) string {
	if len(f.choices) == 0 {
		return ""
	}
	return lipgloss.NewStyle().Foreground(accent).Render("< "+f.choices[f.idx]+" >") + "  " +
		hintStyle.Render(strings.Join(f.choices, " | "))
}

func (m model) renderConfirm() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render(m.confirm.title) + "\n\n")
	b.WriteString(m.confirm.message + "\n\n")
	if m.confirm.kind == confirmQuit {
		b.WriteString(keyStyle.Render("  1") + "  Comment\n")
		b.WriteString(keyStyle.Render("  2") + "  Approve\n")
		b.WriteString(keyStyle.Render("  3") + "  Request changes\n\n")
		b.WriteString(hintStyle.Render("1/2/3: submit • l: back without review • q: cancel"))
		return modalStyle.Render(b.String())
	}
	b.WriteString(hintStyle.Render("y/enter: confirm • n/esc: cancel"))
	return modalStyle.Render(b.String())
}

func (m model) renderHelp() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("Keyboard reference") + "\n\n")
	b.WriteString(keyStyle.Render("Global") + "\n")
	b.WriteString("  q           quit (PR detail: choose review event, then " + m.quitHint() + ")\n  ?           help\n  r / F5      refresh\n  ctrl+r      sync comments\n  R           change repository\n\n")
	b.WriteString(keyStyle.Render("Pull requests") + "\n")
	b.WriteString("  j/k, ↑/↓   move\n  g / G      first / last\n  enter      open PR\n  /          filter\n  s          cycle open/closed/all\n\n")
	b.WriteString(keyStyle.Render("PR detail tabs") + "\n")
	b.WriteString("  1/2        overview / diff\n  tab        next tab\n\n")
	b.WriteString(keyStyle.Render("Overview") + "\n")
	b.WriteString("  PR title, author, branch, state, and description from GitHub\n\n")
	b.WriteString(keyStyle.Render("Diff") + "\n")
	b.WriteString("  j/k        next / previous commentable line\n  enter / c  inline comment on selected line(s)\n  s          toggle unified / split view\n  g / G      first / last line\n  ctrl+f/b   page down / up\n  mouse      click to select, drag/shift-click a range, double-click to comment\n  🗨 click   view existing comment on that line\n  wheel      scroll the diff (long lines wrap to window width)\n  w          open PR in browser\n\n")
	b.WriteString(keyStyle.Render("Comment box") + "\n")
	b.WriteString("  click 🗨   open comments for a diff line\n  [ Reply ] / r  reply to that thread\n  esc / enter    close\n\n")
	b.WriteString(keyStyle.Render("Review controls") + "\n")
	b.WriteString("  t          start / resume pending review\n  q          submit COMMENT / APPROVE / REQUEST_CHANGES, then " + m.quitHint() + "\n  l          back to PR list without reviewing\n  S          submit COMMENT review without quitting\n  ctrl+r     sync comments from GitHub\n\n")
	b.WriteString(hintStyle.Render("Press ? or esc to close"))
	return modalStyle.Render(b.String())
}

func (m model) centerModal(content string) string {
	w, h := m.width, m.height
	if w <= 0 || h <= 0 {
		return content
	}
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, content)
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
