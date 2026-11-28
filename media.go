package main

import (
	"bytes"
	"fmt"
	"hash/fnv"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/blacktop/go-termimg"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const (
	maxMediaItems      = 6
	maxMediaCandidates = 12
	maxMediaRows       = 24
	maxMediaBytes      = 24 << 20
	defaultPreviewCol  = 72
	mediaProbeBytes    = 512 << 10

	mediaProtocolKitty = "kitty"
	mediaProtocolSixel = "sixel"
	mediaProtocolOff   = "off"
	mediaCellWidthPx   = 8
	mediaCellHeightPx  = 16
)

var (
	markdownImageRE = regexp.MustCompile(`!\[[^\]]*\]\(([^\s)]+)`)
	htmlImageRE     = regexp.MustCompile(`(?i)<img\b[^>]*\bsrc\s*=\s*["']([^"']+)["']`)
	bareMediaRE     = regexp.MustCompile(`(?i)https?://[^\s<>"')]+?\.(?:png|jpe?g|gif|webp|avif|bmp|svg|mp4|webm|mov|m4v)(?:\?[^\s<>"')]*)?`)
	attachmentRE    = regexp.MustCompile(`https?://(?:private-user-images\.githubusercontent\.com|github\.com/user-attachments/assets)/[^\s<>"')]+`)

	mediaHTTPClient = &http.Client{Timeout: 20 * time.Second}

	termimgBypassOnce sync.Once
)

func init() {
	configureNativeMedia()
}

// mediaItem is a media URL found in a PR description or comment plus its
// terminal preview. Native previews are generated asynchronously so opening a
// PR does not wait for image downloads.
type mediaItem struct {
	URL      string
	Kind     string
	Protocol string
	Width    int
	Rows     int
	Loading  bool
	Preview  string
	Err      error
}

type renderedMedia struct {
	Preview  string
	Kind     string
	Protocol string
	Rows     int
	Err      error
}

type mediaMsg struct {
	items []mediaItem
}

// mediaRegion is a clickable area over an inline media preview. line is
// relative to the content string, rows is the number of terminal rows, and
// start/end are inclusive display columns.
type mediaRegion struct {
	line  int
	start int
	end   int
	rows  int
	url   string
}

func configureNativeMedia() {
	protocol := nativeMediaProtocol()
	if protocol != mediaProtocolOff {
		ensureTermimgBypass(protocol)
	}
}

// nativeMediaProtocol avoids terminal capability queries while Bubble Tea owns
// stdin. Ghostty, Kitty, WezTerm, rio and Rex speak Kitty graphics; foot speaks
// Sixel. GH_PR_REVIEW_TUI_IMAGE_PROTOCOL can force kitty, sixel, or off.
func nativeMediaProtocol() string {
	override := strings.ToLower(strings.TrimSpace(os.Getenv("GH_PR_REVIEW_TUI_IMAGE_PROTOCOL")))
	switch override {
	case mediaProtocolKitty:
		return mediaProtocolKitty
	case mediaProtocolSixel:
		return mediaProtocolSixel
	case mediaProtocolOff:
		return mediaProtocolOff
	case "", "auto":
	default:
		return mediaProtocolOff
	}
	if os.Getenv("REX_BLOCK") != "" || os.Getenv("REX_SESSION") != "" || os.Getenv("REX_SERVER") != "" {
		return mediaProtocolKitty
	}
	switch strings.ToLower(os.Getenv("TERM_PROGRAM")) {
	case "ghostty", "wezterm", "rio", "kitty", "kitty.app", "rex":
		return mediaProtocolKitty
	}
	if os.Getenv("GHOSTTY_RESOURCES_DIR") != "" || os.Getenv("KITTY_WINDOW_ID") != "" ||
		strings.Contains(strings.ToLower(os.Getenv("TERM")), "kitty") {
		return mediaProtocolKitty
	}
	if strings.Contains(strings.ToLower(os.Getenv("TERM")), "foot") ||
		terminalAncestorIs("foot", "footclient") {
		return mediaProtocolSixel
	}
	return mediaProtocolOff
}

// terminalAncestorIs looks past shells and terminal multiplexers. For example,
// a TUI launched from a shell inside foot has TERM=xterm-256color, but its
// ancestor process is still foot, which supports Sixel.
func terminalAncestorIs(names ...string) bool {
	wanted := make(map[string]bool, len(names))
	for _, name := range names {
		wanted[strings.ToLower(name)] = true
	}
	pid, ok := parentPID(os.Getpid())
	if !ok {
		return false
	}
	for depth := 0; depth < 16 && pid > 1; depth++ {
		data, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid))
		if err == nil && wanted[strings.ToLower(strings.TrimSpace(string(data)))] {
			return true
		}
		next, ok := parentPID(pid)
		if !ok || next == pid {
			return false
		}
		pid = next
	}
	return false
}

func parentPID(pid int) (int, bool) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, false
	}
	text := string(data)
	end := strings.LastIndex(text, ")")
	if end < 0 {
		return 0, false
	}
	fields := strings.Fields(text[end+1:])
	if len(fields) < 2 {
		return 0, false
	}
	parent, err := strconv.Atoi(fields[1])
	return parent, err == nil && parent > 0
}

func ensureTermimgBypass(protocol string) {
	termimgBypassOnce.Do(func() {
		_ = os.Setenv("TERMIMG_BYPASS_DETECTION", protocol)
	})
}

func cleanMediaURL(raw string) string {
	u := strings.Trim(raw, "`'\"")
	if i := strings.IndexAny(u, "[]()<>\"'"); i >= 0 {
		u = u[:i]
	}
	u = strings.TrimRight(u, ".,;:!?")
	if !isHTTPURL(u) {
		return ""
	}
	return u
}

func extractMediaURLs(bodies ...string) []string {
	seen := make(map[string]bool)
	var urls []string
	add := func(raw string) {
		u := cleanMediaURL(raw)
		if u == "" || seen[u] {
			return
		}
		seen[u] = true
		urls = append(urls, u)
	}
	for _, body := range bodies {
		for _, match := range markdownImageRE.FindAllStringSubmatch(body, -1) {
			add(match[1])
		}
		for _, match := range htmlImageRE.FindAllStringSubmatch(body, -1) {
			add(match[1])
		}
		for _, match := range bareMediaRE.FindAllString(body, -1) {
			add(match)
		}
		for _, match := range attachmentRE.FindAllString(body, -1) {
			add(match)
		}
	}
	if len(urls) > maxMediaItems {
		urls = urls[:maxMediaItems]
	}
	return urls
}

// extractMediaCandidates includes plain links without an extension. They are
// probed by sniffing the response body before rendering so extensionless
// GitHub video links also get inline previews without treating every
// documentation link as media.
func extractMediaCandidates(bodies ...string) []string {
	seen := make(map[string]bool)
	var urls []string
	for _, body := range bodies {
		for _, raw := range urlRE.FindAllString(body, -1) {
			u := cleanMediaURL(raw)
			if u == "" || seen[u] {
				continue
			}
			seen[u] = true
			urls = append(urls, u)
			if len(urls) >= maxMediaCandidates {
				return urls
			}
		}
	}
	return urls
}

func isHTTPURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func mediaKind(raw string) string {
	if hasMediaExtension(raw) {
		u, _ := url.Parse(raw)
		switch strings.ToLower(path.Ext(u.Path)) {
		case ".mp4", ".webm", ".mov", ".m4v":
			return "video"
		}
		return "image"
	}
	// Extensionless links are confirmed by sniffing the response body. Until
	// then, treat them as a possible image so known GitHub attachments render.
	return "image"
}

func hasMediaExtension(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	switch strings.ToLower(path.Ext(u.Path)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".avif", ".bmp", ".svg",
		".mp4", ".webm", ".mov", ".m4v":
		return true
	}
	return false
}

func mediaPreviewWidth(viewportWidth int) int {
	return clamp(viewportWidth-8, 12, defaultPreviewCol)
}

func mergeMediaItems(existing []mediaItem, urls []string, width int) []mediaItem {
	byURL := make(map[string]mediaItem, len(existing))
	for _, item := range existing {
		byURL[item.URL] = item
	}
	items := make([]mediaItem, 0, len(urls))
	for _, u := range urls {
		item, ok := byURL[u]
		if !ok || item.Width != width {
			item = mediaItem{URL: u, Kind: mediaKind(u), Width: width, Loading: true}
		}
		items = append(items, item)
	}
	return items
}

func (m model) mediaBodies() []string {
	var bodies []string
	if m.selectedPR != nil {
		bodies = append(bodies, m.selectedPR.Body)
	}
	for _, c := range m.reviewComments {
		bodies = append(bodies, c.Body)
	}
	for _, c := range m.issueComments {
		bodies = append(bodies, c.Body)
	}
	// Diff comment overlays use bodies from the review extension and the
	// GraphQL thread cache, which are separate from the REST posted comments.
	for _, review := range m.report.Reviews {
		for _, c := range review.Comments {
			bodies = append(bodies, c.Body)
			for _, reply := range c.ThreadComments {
				bodies = append(bodies, reply.Body)
			}
		}
	}
	for _, replies := range m.threadCommentCache {
		for _, reply := range replies {
			bodies = append(bodies, reply.Body)
		}
	}
	for _, reply := range m.commentView.comments {
		bodies = append(bodies, reply.Body)
	}
	return bodies
}

func (m model) mergeMediaForDetail() []mediaItem {
	return mergeMediaItems(m.media, extractMediaURLs(m.mediaBodies()...), mediaPreviewWidth(m.detailViewport.Width))
}

func (m model) mediaCandidatesToLoad() []string {
	width := mediaPreviewWidth(m.detailViewport.Width)
	loaded := make(map[string]bool)
	for _, item := range m.media {
		if item.Preview != "" && item.Width == width {
			loaded[item.URL] = true
		}
	}
	var urls []string
	for _, u := range extractMediaCandidates(m.mediaBodies()...) {
		if !loaded[u] {
			urls = append(urls, u)
		}
	}
	return urls
}

func mediaActionLabel(kind string) string {
	if kind == "video" {
		return "[ Play video ]"
	}
	return "[ Open image ]"
}

// writeMediaPreviews renders the inline action and preview for media found in
// a body. It also returns clickable regions so clicking the label or the image
// itself opens the original URL in the browser.
func (m model) writeMediaPreviews(b *strings.Builder, body string, width int) []mediaRegion {
	var regions []mediaRegion
	for _, item := range m.media {
		if !strings.Contains(body, item.URL) {
			continue
		}
		line := strings.Count(b.String(), "\n")
		label := mediaActionLabel(item.Kind)
		b.WriteString("  " + syncButtonStyle.Render(label) + "\n")
		regions = append(regions, mediaRegion{
			line:  line,
			start: 2,
			end:   2 + lipgloss.Width(label) - 1,
			rows:  1,
			url:   item.URL,
		})

		if item.Loading && item.Preview == "" {
			b.WriteString(hintStyle.Render("  Rendering preview…") + "\n")
			continue
		}
		if item.Preview == "" {
			b.WriteString(hintStyle.Render("  Click to open the media in your browser.") + "\n")
			continue
		}
		var cols, rows int
		if item.Protocol == mediaProtocolSixel {
			// Foot places the cursor on the image's last row after a sixel.
			// The first newline moves past the image; the remaining newlines
			// reserve viewport lines, and DECRC restores the cursor so text is
			// not pushed down by the reserved lines.
			rows = max(2, item.Rows)
			cols = clamp(width, 1, width)
			b.WriteString("  " + item.Preview + "\n\x1b7" + strings.Repeat("\n", rows-2) + "\x1b8")
		} else {
			lines := strings.Split(item.Preview, "\n")
			b.WriteString(indentLines(lines, "  ", width))
			cols = lipgloss.Width(lines[0])
			rows = len(lines)
		}
		if rows < 1 {
			rows = 1
		}
		regions = append(regions, mediaRegion{
			line:  line + 1,
			start: 2,
			end:   2 + clamp(cols, 1, width) - 1,
			rows:  rows,
			url:   item.URL,
		})
	}
	return regions
}

func regionAt(regions []mediaRegion, x, y, rowOffset, colOffset int) string {
	for _, region := range regions {
		top := rowOffset + region.line
		if y < top || y >= top+region.rows {
			continue
		}
		if x >= region.start+colOffset && x <= region.end+colOffset {
			return region.url
		}
	}
	return ""
}

func (m model) loadMedia(urls []string) tea.Cmd {
	if len(urls) == 0 {
		return nil
	}
	width := mediaPreviewWidth(m.detailViewport.Width)
	token := ""
	for _, u := range urls {
		if isGitHubMediaURL(u) {
			token = mediaAuthToken()
			break
		}
	}
	return func() tea.Msg {
		results := make([]mediaItem, len(urls))
		var wg sync.WaitGroup
		for i, raw := range urls {
			i, raw := i, raw
			wg.Add(1)
			go func() {
				defer wg.Done()
				kind, ok := probeMediaURL(raw, token)
				if !ok {
					return
				}
				rendered := renderMediaPreview(raw, width, token)
				if rendered.Kind != "" {
					kind = rendered.Kind
				}
				rows := rendered.Rows
				if rows < 1 {
					rows = 1
				}
				results[i] = mediaItem{
					URL:      raw,
					Kind:     kind,
					Protocol: rendered.Protocol,
					Width:    width,
					Rows:     rows,
					Preview:  rendered.Preview,
					Err:      rendered.Err,
				}
			}()
		}
		wg.Wait()
		items := make([]mediaItem, 0, len(results))
		for _, item := range results {
			if item.URL != "" {
				items = append(items, item)
			}
		}
		return mediaMsg{items: items}
	}
}

func isGitHubMediaURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "github.com" || strings.HasSuffix(host, ".githubusercontent.com")
}

func applyMediaHeaders(req *http.Request, raw, token string) {
	req.Header.Set("User-Agent", "gh-pr-review-tui")
	req.Header.Set("Accept", "image/*,video/*,application/octet-stream;q=0.8,*/*;q=0.5")
	if token != "" && isGitHubMediaURL(raw) {
		req.Header.Set("Authorization", "Bearer "+token)
	}
}

func probeMediaURL(raw, token string) (string, bool) {
	if hasMediaExtension(raw) {
		return mediaKind(raw), true
	}
	data, contentType, err := fetchMediaSample(raw, token)
	if err != nil {
		return "", false
	}
	kind := mediaKindFromContent(data, contentType)
	return kind, kind != ""
}

// fetchMediaSample reads just enough of an extensionless URL to tell media
// from an ordinary link. GitHub attachments often use application/octet-stream
// and no file extension, so the response bytes matter more than headers.
func fetchMediaSample(raw, token string) ([]byte, string, error) {
	if !isHTTPURL(raw) {
		return nil, "", fmt.Errorf("unsupported media URL")
	}
	req, err := http.NewRequest(http.MethodGet, raw, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", mediaProbeBytes-1))
	applyMediaHeaders(req, raw, token)
	resp, err := mediaHTTPClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return nil, "", fmt.Errorf("HTTP %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, mediaProbeBytes))
	return data, strings.ToLower(resp.Header.Get("Content-Type")), err
}

func mediaKindFromContent(data []byte, contentType string) string {
	if isImageData(data) || strings.HasPrefix(contentType, "image/") {
		return "image"
	}
	if isVideoData(data) || strings.HasPrefix(contentType, "video/") {
		return "video"
	}
	if _, _, err := image.Decode(bytes.NewReader(data)); err == nil {
		return "image"
	}
	return ""
}

func isImageData(data []byte) bool {
	if len(data) < 12 {
		return false
	}
	if bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}) {
		return true
	}
	if data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff {
		return true
	}
	if bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a")) {
		return true
	}
	if bytes.HasPrefix(data, []byte("RIFF")) && string(data[8:12]) == "WEBP" {
		return true
	}
	return bytes.HasPrefix(data, []byte("BM"))
}

func isVideoData(data []byte) bool {
	if len(data) < 12 {
		return false
	}
	if string(data[4:8]) == "ftyp" { // MP4, MOV, M4V
		return true
	}
	if bytes.HasPrefix(data, []byte{0x1a, 0x45, 0xdf, 0xa3}) { // WebM/Matroska
		return true
	}
	return bytes.HasPrefix(data, []byte("RIFF")) && string(data[8:12]) == "AVI "
}

func mediaAuthToken() string {
	if token := strings.TrimSpace(os.Getenv("GH_TOKEN")); token != "" {
		return token
	}
	if token := strings.TrimSpace(os.Getenv("GITHUB_TOKEN")); token != "" {
		return token
	}
	out, err := exec.Command("gh", "auth", "token").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// renderMediaPreview downloads and decodes media, then renders it with the
// terminal's native graphics protocol. In terminals without graphics support
// the clickable action label is enough, so no ANSI art is emitted.
func renderMediaPreview(raw string, width int, token string) renderedMedia {
	data, err := downloadMedia(raw, token)
	if err != nil {
		return renderedMedia{Kind: mediaKind(raw), Err: err}
	}
	img, kind, err := decodeMediaImage(data, raw, width)
	if err != nil || img == nil {
		return renderedMedia{Kind: mediaKind(raw)}
	}
	protocol := nativeMediaProtocol()
	switch protocol {
	case mediaProtocolKitty:
		out, err := renderKittyPreview(img, raw, width)
		if err != nil {
			return renderedMedia{Kind: kind}
		}
		return renderedMedia{
			Preview:  out,
			Kind:     kind,
			Protocol: protocol,
			Rows:     strings.Count(out, "\n") + 1,
		}
	case mediaProtocolSixel:
		out, rows, err := renderSixelPreview(img, width)
		if err != nil {
			return renderedMedia{Kind: kind}
		}
		return renderedMedia{
			Preview:  out,
			Kind:     kind,
			Protocol: protocol,
			Rows:     rows,
		}
	default:
		return renderedMedia{Kind: kind}
	}
}

func decodeMediaImage(data []byte, raw string, width int) (image.Image, string, error) {
	if img, _, err := image.Decode(bytes.NewReader(data)); err == nil {
		return img, "image", nil
	}
	poster, err := videoPoster(data, raw, width)
	if err != nil {
		return nil, "video", err
	}
	return poster, "video", nil
}

func downloadMedia(raw, token string) ([]byte, error) {
	if !isHTTPURL(raw) {
		return nil, fmt.Errorf("unsupported media URL")
	}
	u, _ := url.Parse(raw)
	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	applyMediaHeaders(req, raw, token)
	resp, err := mediaHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %s", resp.Status)
	}
	if resp.ContentLength > maxMediaBytes {
		return nil, fmt.Errorf("media too large")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxMediaBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxMediaBytes {
		return nil, fmt.Errorf("media too large")
	}
	return data, nil
}

func videoPoster(data []byte, raw string, width int) (image.Image, error) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return nil, fmt.Errorf("ffmpeg unavailable: %w", err)
	}
	ext := ""
	if u, err := url.Parse(raw); err == nil {
		ext = strings.ToLower(path.Ext(u.Path))
	}
	switch ext {
	case ".mp4", ".webm", ".mov", ".m4v":
	default:
		ext = ".mp4"
	}
	f, err := os.CreateTemp("", "gh-pr-review-media-*"+ext)
	if err != nil {
		return nil, err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-i", name,
		"-frames:v", "1", "-vf", fmt.Sprintf("scale=%d:-2", width),
		"-f", "image2pipe", "-vcodec", "png", "pipe:1")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("ffmpeg: %w", err)
	}
	img, _, err := image.Decode(bytes.NewReader(out))
	if err != nil {
		return nil, fmt.Errorf("decode video poster: %w", err)
	}
	return img, nil
}

// renderKittyPreview uses Kitty graphics virtual placements: the escape
// sequence transfers the PNG and registers it once, then Unicode placeholders
// scroll with the rest of the Overview text.
func renderKittyPreview(img image.Image, raw string, width int) (string, error) {
	bounds := img.Bounds()
	if bounds.Empty() || width <= 0 {
		return "", fmt.Errorf("empty image")
	}
	cols := clamp(width, 12, defaultPreviewCol)
	rows := previewRows(img, cols)
	ensureTermimgBypass(mediaProtocolKitty)
	out, err := termimg.New(img).
		Protocol(termimg.Kitty).
		Size(cols, rows).
		Scale(termimg.ScaleFit).
		UseUnicode(true).
		PNG(true).
		ImageNum(int(mediaImageID(raw))).
		Render()
	if err != nil {
		return "", err
	}
	out = strings.TrimRight(out, "\n")
	if !strings.Contains(out, "\x1b_G") || !strings.Contains(out, termimg.PLACEHOLDER_CHAR) {
		return "", fmt.Errorf("unexpected Kitty render output")
	}
	return out, nil
}

// renderSixelPreview renders a native sixel for foot. The escape sequence has
// no visible width of its own, so the caller uses rows to reserve the right
// amount of viewport space and to keep the preview clickable.
func renderSixelPreview(img image.Image, width int) (string, int, error) {
	bounds := img.Bounds()
	if bounds.Empty() || width <= 0 {
		return "", 0, fmt.Errorf("empty image")
	}
	cols := clamp(width, 12, defaultPreviewCol)
	rows := previewRows(img, cols)
	ensureTermimgBypass(mediaProtocolSixel)
	out, err := termimg.New(img).
		Protocol(termimg.Sixel).
		WidthPixels(cols * mediaCellWidthPx).
		HeightPixels(rows * mediaCellHeightPx).
		Scale(termimg.ScaleFit).
		Render()
	if err != nil {
		return "", 0, err
	}
	out = strings.TrimRight(out, "\n")
	if !strings.HasPrefix(out, "\x1bP") || !strings.HasSuffix(out, "\x1b\\") {
		return "", 0, fmt.Errorf("unexpected sixel render output")
	}
	return out, rows, nil
}

// previewRows estimates terminal rows from the image aspect ratio, assuming a
// cell is roughly twice as tall as it is wide.
func previewRows(img image.Image, cols int) int {
	bounds := img.Bounds()
	if bounds.Empty() || cols <= 0 {
		return 1
	}
	aspect := float64(bounds.Dx()) / float64(bounds.Dy())
	rows := int(math.Round(float64(cols) * 0.5 / aspect))
	return clamp(rows, 4, maxMediaRows)
}

func mediaImageID(raw string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(raw))
	id := h.Sum32() & 0xFFFFFF
	if id == 0 {
		id = 1
	}
	return id
}
