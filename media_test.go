package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/blacktop/go-termimg"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func forceKittyMedia(t *testing.T) {
	t.Helper()
	t.Setenv("GH_PR_REVIEW_TUI_IMAGE_PROTOCOL", "kitty")
	t.Setenv("TERMIMG_BYPASS_DETECTION", "kitty")
}

func forceSixelMedia(t *testing.T) {
	t.Helper()
	t.Setenv("GH_PR_REVIEW_TUI_IMAGE_PROTOCOL", "sixel")
}

func forceNoNativeMedia(t *testing.T) {
	t.Helper()
	t.Setenv("GH_PR_REVIEW_TUI_IMAGE_PROTOCOL", "off")
}

func clearMediaTerminalHints(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"GH_PR_REVIEW_TUI_IMAGE_PROTOCOL", "REX_BLOCK", "REX_SESSION", "REX_SERVER",
		"TERM_PROGRAM", "GHOSTTY_RESOURCES_DIR", "KITTY_WINDOW_ID",
	} {
		t.Setenv(key, "")
	}
}

func TestNativeMediaProtocolDetection(t *testing.T) {
	clearMediaTerminalHints(t)
	t.Setenv("TERM", "xterm-256color")

	t.Setenv("REX_BLOCK", "block:1")
	if got := nativeMediaProtocol(); got != mediaProtocolKitty {
		t.Fatalf("Rex protocol = %q, want kitty", got)
	}

	t.Setenv("REX_BLOCK", "")
	t.Setenv("TERM", "foot")
	if got := nativeMediaProtocol(); got != mediaProtocolSixel {
		t.Fatalf("foot protocol = %q, want sixel", got)
	}

	t.Setenv("GH_PR_REVIEW_TUI_IMAGE_PROTOCOL", "off")
	t.Setenv("TERM", "foot")
	if got := nativeMediaProtocol(); got != mediaProtocolOff {
		t.Fatalf("override protocol = %q, want off", got)
	}
}

func TestExtractMediaURLs(t *testing.T) {
	bodies := []string{
		`Before: ![first](https://github.com/user-attachments/assets/abc.png "first")`,
		`<img src="https://example.com/figure.jpg" />`,
		`Recording: https://example.com/demo.webm?raw=1`,
		`Docs: https://example.com/guide and ![repeat](https://github.com/user-attachments/assets/abc.png)`,
		`Clip: https://github.com/user-attachments/assets/8f1c2d3e-4567-89ab-cdef-0123456789ab`,
	}
	got := extractMediaURLs(bodies...)
	want := []string{
		"https://github.com/user-attachments/assets/abc.png",
		"https://example.com/figure.jpg",
		"https://example.com/demo.webm?raw=1",
		"https://github.com/user-attachments/assets/8f1c2d3e-4567-89ab-cdef-0123456789ab",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("extractMediaURLs = %q, want %q", got, want)
	}
	if kind := mediaKind("https://example.com/demo.webm?raw=1"); kind != "video" {
		t.Fatalf("video kind = %q", kind)
	}
}

func TestRenderKittyPreviewUsesNativeGraphics(t *testing.T) {
	forceKittyMedia(t)
	img := image.NewRGBA(image.Rect(0, 0, 80, 40))
	for y := 0; y < 40; y++ {
		for x := 0; x < 80; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 3), G: uint8(y * 6), B: 90, A: 255})
		}
	}
	out, err := renderKittyPreview(img, "https://example.com/cat.jpg", 40)
	if err != nil {
		t.Fatalf("kitty preview: %v", err)
	}
	if !strings.Contains(out, "\x1b_G") {
		t.Fatalf("preview missing Kitty graphics transfer: %q", out)
	}
	if !strings.Contains(out, termimg.PLACEHOLDER_CHAR) {
		t.Fatalf("preview missing scrollable placeholders: %q", out)
	}
	if !strings.Contains(out, "\x1b[38;2;") {
		t.Fatalf("preview missing image ID color encoding: %q", out)
	}
	lines := strings.Split(out, "\n")
	if len(lines) < 4 || len(lines) > maxMediaRows {
		t.Fatalf("preview rows = %d, want 4..%d", len(lines), maxMediaRows)
	}
	if w := lipgloss.Width(lines[0]); w <= 0 || w > 40 {
		t.Fatalf("preview width = %d, want 1..40", w)
	}
}

func TestRenderSixelPreviewUsesNativeGraphics(t *testing.T) {
	forceSixelMedia(t)
	img := image.NewRGBA(image.Rect(0, 0, 80, 40))
	out, rows, err := renderSixelPreview(img, 40)
	if err != nil {
		t.Fatalf("sixel preview: %v", err)
	}
	if !strings.HasPrefix(out, "\x1bP") || !strings.HasSuffix(out, "\x1b\\") {
		t.Fatalf("preview is not a sixel DCS: %q", out)
	}
	if strings.Contains(out, "\n") {
		t.Fatal("sixel preview should not contain newlines")
	}
	if rows < 4 || rows > maxMediaRows {
		t.Fatalf("sixel rows = %d, want 4..%d", rows, maxMediaRows)
	}
}

func testMP4Bytes(t *testing.T) []byte {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	mp4 := filepath.Join(t.TempDir(), "clip.mp4")
	cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-f", "lavfi",
		"-i", "color=c=blue:s=80x40:d=1", "-frames:v", "1", "-pix_fmt", "yuv420p", mp4)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create test video: %v: %s", err, out)
	}
	data, err := os.ReadFile(mp4)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestVideoPosterPreview(t *testing.T) {
	data := testMP4Bytes(t)
	img, err := videoPoster(data, "https://example.com/clip.mp4", 8)
	if err != nil {
		t.Fatalf("video poster: %v", err)
	}
	if img.Bounds().Empty() {
		t.Fatal("video poster is empty")
	}
}

func TestProbeMediaURLDetectsExtensionlessVideo(t *testing.T) {
	mp4 := testMP4Bytes(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(mp4)
	}))
	defer srv.Close()
	kind, ok := probeMediaURL(srv.URL+"/clip", "")
	if !ok || kind != "video" {
		t.Fatalf("probe = %q, %v; want video, true", kind, ok)
	}
}

func TestMediaPreviewDetectsVideoByContent(t *testing.T) {
	forceKittyMedia(t)
	mp4 := testMP4Bytes(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(mp4)
	}))
	defer srv.Close()

	rendered := renderMediaPreview(srv.URL+"/clip", 20, "")
	if rendered.Err != nil {
		t.Fatalf("video preview failed: %v", rendered.Err)
	}
	if rendered.Kind != "video" {
		t.Fatalf("detected kind = %q, want video", rendered.Kind)
	}
	if !strings.Contains(rendered.Preview, "\x1b_G") || !strings.Contains(rendered.Preview, termimg.PLACEHOLDER_CHAR) {
		t.Fatalf("video preview missing native graphics: %q", rendered.Preview)
	}
}

func pngServer(t *testing.T, w, h int) *httptest.Server {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 3), G: uint8(y * 6), B: 90, A: 255})
		}
	}
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	return httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "image/png")
		_, _ = rw.Write(data)
	}))
}

func detailWithImageMedia(t *testing.T, mediaURL string, body string, comments ...PostedComment) model {
	t.Helper()
	pr := PR{Number: 42, Title: "Fix parser", Body: body}
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 120, Height: 40})
	m.selectedPR = &pr
	m.view = viewPR
	m, cmd := step(m, detailMsg{overview: pr, issueComments: comments})
	if cmd == nil {
		t.Fatal("media preview load did not start")
	}
	msg, ok := cmd().(mediaMsg)
	if !ok {
		t.Fatalf("media load result = %T, want mediaMsg", cmd())
	}
	m, _ = step(m, msg)
	if len(m.media) != 1 {
		t.Fatalf("media items = %d, want 1", len(m.media))
	}
	if m.media[0].Err != nil {
		t.Fatalf("media preview failed: %v", m.media[0].Err)
	}
	return m
}

func TestOverviewLoadsInlineMediaPreview(t *testing.T) {
	forceKittyMedia(t)
	srv := pngServer(t, 80, 40)
	defer srv.Close()

	mediaURL := srv.URL + "/shot.png"
	m := detailWithImageMedia(t, mediaURL, "Screenshot: !["+mediaURL+"]("+mediaURL+")")
	view := m.overviewContent()
	for _, want := range []string{"Screenshot:", mediaURL, mediaActionLabel("image"), termimg.PLACEHOLDER_CHAR} {
		if !strings.Contains(view, want) {
			t.Fatalf("overview missing %q: %q", want, view)
		}
	}
	if strings.Contains(view, "\nMedia\n") {
		t.Fatalf("overview still has a separate Media section: %q", view)
	}
	if strings.Index(view, mediaURL) > strings.Index(view, termimg.PLACEHOLDER_CHAR) {
		t.Fatalf("preview is not inline after the link: %q", view)
	}
}

func TestOverviewLoadsCommentMediaPreview(t *testing.T) {
	forceKittyMedia(t)
	srv := pngServer(t, 40, 20)
	defer srv.Close()

	mediaURL := srv.URL + "/comment.png"
	comment := PostedComment{
		Kind:   "issue",
		Author: PRAuthor{Login: "alice"},
		Body:   "Check this: ![" + mediaURL + "](" + mediaURL + ")",
	}
	m := detailWithImageMedia(t, mediaURL, "Comment media", comment)
	view := m.overviewContent()
	for _, want := range []string{"@alice", mediaURL, mediaActionLabel("image"), termimg.PLACEHOLDER_CHAR} {
		if !strings.Contains(view, want) {
			t.Fatalf("overview missing %q: %q", want, view)
		}
	}
}

func TestThreadCommentMediaLoadsInOverlay(t *testing.T) {
	forceKittyMedia(t)
	srv := pngServer(t, 40, 20)
	defer srv.Close()

	mediaURL := srv.URL + "/overlay.png"
	replies := []ThreadReply{{
		AuthorLogin: "bob",
		Body:        "Overlay shot: ![" + mediaURL + "](" + mediaURL + ")",
		CreatedAt:   "2026-11-27T11:00:00Z",
	}}
	raw, err := json.Marshal(replies)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 120, Height: 40})
	m.selectedPR = &PR{Number: 42, Title: "Fix parser"}
	m.view = viewPR
	m.pendingThreadID = "thread-1"

	m, cmd := step(m, doneMsg{label: "Thread comments", result: string(raw)})
	if cmd == nil {
		t.Fatal("thread comment media load did not start")
	}
	msg, ok := cmd().(mediaMsg)
	if !ok {
		t.Fatalf("media load result = %T, want mediaMsg", cmd())
	}
	m, _ = step(m, msg)

	view := m.renderCommentView()
	for _, want := range []string{"@bob", mediaURL, mediaActionLabel("image"), termimg.PLACEHOLDER_CHAR} {
		if !strings.Contains(view, want) {
			t.Fatalf("comment overlay missing %q: %q", want, view)
		}
	}
	_, regions := m.renderCommentViewWithRegions()
	if len(regions) < 2 {
		t.Fatalf("overlay media regions = %+v, want label and preview", regions)
	}
	previewRegion := regions[1]
	box := m.renderCommentView()
	top := m.overlayY(len(strings.Split(box, "\n")), len(strings.Split(m.renderBase(), "\n")))
	if got := m.linkAtComment(previewRegion.start, top+previewRegion.line); got != mediaURL {
		t.Fatalf("linkAtComment on preview = %q, want %q", got, mediaURL)
	}
}

func TestOverviewLoadsExtensionlessVideoPreview(t *testing.T) {
	forceKittyMedia(t)
	mp4 := testMP4Bytes(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(mp4)
	}))
	defer srv.Close()

	mediaURL := srv.URL + "/clip"
	m := detailWithImageMedia(t, mediaURL, "Clip: "+mediaURL)
	if m.media[0].Kind != "video" {
		t.Fatalf("media kind = %q, want video", m.media[0].Kind)
	}
	view := m.overviewContent()
	for _, want := range []string{mediaURL, mediaActionLabel("video"), termimg.PLACEHOLDER_CHAR} {
		if !strings.Contains(view, want) {
			t.Fatalf("overview missing %q: %q", want, view)
		}
	}
	if strings.Contains(view, "\nMedia\n") {
		t.Fatalf("overview still has a separate Media section: %q", view)
	}
}

func TestMediaFallsBackToClickableCard(t *testing.T) {
	forceNoNativeMedia(t)
	srv := pngServer(t, 40, 20)
	defer srv.Close()

	mediaURL := srv.URL + "/shot.png"
	m := detailWithImageMedia(t, mediaURL, "Screenshot: "+mediaURL)
	view := m.overviewContent()
	if !strings.Contains(view, mediaActionLabel("image")) || !strings.Contains(view, mediaURL) {
		t.Fatalf("fallback card missing: %q", view)
	}
	if strings.Contains(view, termimg.PLACEHOLDER_CHAR) || strings.Contains(view, "\x1b_G") {
		t.Fatalf("fallback should not emit graphics escapes: %q", view)
	}
}

func TestExtensionlessVideoGetsClickableCardWithoutNativeGraphics(t *testing.T) {
	forceNoNativeMedia(t)
	mp4 := testMP4Bytes(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(mp4)
	}))
	defer srv.Close()

	mediaURL := srv.URL + "/clip"
	m := detailWithImageMedia(t, mediaURL, "Clip: "+mediaURL)
	if m.media[0].Kind != "video" {
		t.Fatalf("media kind = %q, want video", m.media[0].Kind)
	}
	view := m.overviewContent()
	if !strings.Contains(view, mediaActionLabel("video")) {
		t.Fatalf("video card missing: %q", view)
	}
	if strings.Contains(view, termimg.PLACEHOLDER_CHAR) {
		t.Fatalf("fallback should not emit placeholders: %q", view)
	}
}

func TestMediaActionClickOpensBrowser(t *testing.T) {
	forceNoNativeMedia(t)
	dir := t.TempDir()
	openLog := filepath.Join(dir, "opened.txt")
	opener := filepath.Join(dir, "xdg-open")
	script := "#!/bin/sh\nprintf '%s' \"$1\" > \"$OPEN_LOG\"\n"
	if err := os.WriteFile(opener, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("OPEN_LOG", openLog)

	mediaURL := "https://example.com/shot.png"
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 120, Height: 40})
	m.view = viewPR
	m.tab = tabOverview
	m.selectedPR = &PR{Number: 42, Title: "Fix parser", Body: "Screenshot: " + mediaURL}
	m.media = []mediaItem{{URL: mediaURL, Kind: "image", Width: mediaPreviewWidth(m.detailViewport.Width), Rows: 1}}

	_, regions := m.overviewContentWithRegions()
	if len(regions) == 0 {
		t.Fatal("no media click regions")
	}
	y := m.viewportTop() - m.detailViewport.YOffset + regions[0].line
	got := m.linkAtOverview(regions[0].start, y)
	if got != mediaURL {
		t.Fatalf("linkAtOverview = %q, want %q", got, mediaURL)
	}
	cmd := m.openLinkCmd(got)
	if cmd == nil {
		t.Fatal("open link command missing")
	}
	cmd()
	data, err := os.ReadFile(openLog)
	if err != nil {
		t.Fatalf("xdg-open was not called: %v", err)
	}
	if string(data) != mediaURL {
		t.Fatalf("opened URL = %q, want %q", string(data), mediaURL)
	}
}

func TestSixelPreviewClickRegionReservesRows(t *testing.T) {
	forceSixelMedia(t)
	mediaURL := "https://example.com/cat.jpg"
	img := image.NewRGBA(image.Rect(0, 0, 80, 40))
	preview, rows, err := renderSixelPreview(img, 40)
	if err != nil {
		t.Fatalf("sixel preview: %v", err)
	}
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 120, Height: 40})
	m.view = viewPR
	m.tab = tabOverview
	m.selectedPR = &PR{Number: 42, Title: "Fix parser", Body: "Screenshot: " + mediaURL}
	m.media = []mediaItem{{
		URL:      mediaURL,
		Kind:     "image",
		Protocol: mediaProtocolSixel,
		Width:    40,
		Rows:     rows,
		Preview:  preview,
	}}

	content, regions := m.overviewContentWithRegions()
	if len(regions) < 2 {
		t.Fatalf("media regions = %+v, want label and preview", regions)
	}
	previewRegion := regions[1]
	if previewRegion.rows != rows {
		t.Fatalf("preview region rows = %d, want %d", previewRegion.rows, rows)
	}
	if got := strings.Count(strings.Split(content, "\nMedia\n")[0], "\n"); got < rows {
		t.Fatalf("content reserved %d rows, want at least %d", got, rows)
	}
	y := m.viewportTop() - m.detailViewport.YOffset + previewRegion.line + rows - 1
	if got := m.linkAtOverview(previewRegion.start+1, y); got != mediaURL {
		t.Fatalf("linkAtOverview on sixel preview = %q, want %q", got, mediaURL)
	}
}

func TestNativePreviewClickOpensURL(t *testing.T) {
	forceKittyMedia(t)
	mediaURL := "https://example.com/cat.jpg"
	img := image.NewRGBA(image.Rect(0, 0, 80, 40))
	preview, err := renderKittyPreview(img, mediaURL, 40)
	if err != nil {
		t.Fatalf("kitty preview: %v", err)
	}
	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 120, Height: 40})
	m.view = viewPR
	m.tab = tabOverview
	m.selectedPR = &PR{Number: 42, Title: "Fix parser", Body: "Screenshot: " + mediaURL}
	m.media = []mediaItem{{
		URL:     mediaURL,
		Kind:    "image",
		Width:   40,
		Rows:    strings.Count(preview, "\n") + 1,
		Preview: preview,
	}}

	_, regions := m.overviewContentWithRegions()
	if len(regions) < 2 {
		t.Fatalf("media regions = %+v, want label and preview", regions)
	}
	previewRegion := regions[1]
	y := m.viewportTop() - m.detailViewport.YOffset + previewRegion.line
	got := m.linkAtOverview(previewRegion.start+1, y)
	if got != mediaURL {
		t.Fatalf("linkAtOverview on preview = %q, want %q", got, mediaURL)
	}
}
