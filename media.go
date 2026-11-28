package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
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
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

const (
	maxMediaItems     = 6
	maxMediaRows      = 7
	maxMediaBytes     = 24 << 20
	defaultPreviewCol = 36
)

var (
	markdownImageRE = regexp.MustCompile(`!\[[^\]]*\]\(([^\s)]+)`)
	htmlImageRE     = regexp.MustCompile(`(?i)<img\b[^>]*\bsrc\s*=\s*["']([^"']+)["']`)
	bareMediaRE     = regexp.MustCompile(`(?i)https?://[^\s<>"')]+?\.(?:png|jpe?g|gif|webp|avif|bmp|svg|mp4|webm|mov|m4v)(?:\?[^\s<>"')]*)?`)

	mediaHTTPClient = &http.Client{Timeout: 20 * time.Second}
)

// mediaItem is a media URL found in a PR description or comment plus its
// terminal preview. The preview is rendered asynchronously so opening a PR
// does not wait for image downloads.
type mediaItem struct {
	URL     string
	Kind    string
	Width   int
	Loading bool
	Preview string
	Err     error
}

type mediaMsg struct {
	items []mediaItem
}

func extractMediaURLs(bodies ...string) []string {
	seen := make(map[string]bool)
	var urls []string
	add := func(raw string) {
		u := strings.Trim(raw, "`'\"")
		u = strings.TrimRight(u, ".,;:")
		if !isHTTPURL(u) || seen[u] {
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
	}
	if len(urls) > maxMediaItems {
		urls = urls[:maxMediaItems]
	}
	return urls
}

func isHTTPURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func mediaKind(raw string) string {
	u, err := url.Parse(raw)
	if err == nil {
		switch strings.ToLower(path.Ext(u.Path)) {
		case ".mp4", ".webm", ".mov", ".m4v":
			return "video"
		}
	}
	return "image"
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

func (m model) mergeMediaForDetail() []mediaItem {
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
	return mergeMediaItems(m.media, extractMediaURLs(bodies...), mediaPreviewWidth(m.detailViewport.Width))
}

func pendingMediaURLs(items []mediaItem) []string {
	var urls []string
	for _, item := range items {
		if item.Loading && item.Preview == "" {
			urls = append(urls, item.URL)
		}
	}
	return urls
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
		items := make([]mediaItem, len(urls))
		var wg sync.WaitGroup
		for i, raw := range urls {
			i, raw := i, raw
			wg.Add(1)
			go func() {
				defer wg.Done()
				item := mediaItem{URL: raw, Kind: mediaKind(raw), Width: width, Loading: true}
				preview, err := renderMediaPreview(raw, width, token)
				item.Preview = preview
				item.Err = err
				item.Loading = false
				items[i] = item
			}()
		}
		wg.Wait()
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

func renderMediaPreview(raw string, width int, token string) (string, error) {
	data, err := downloadMedia(raw, token)
	if err != nil {
		return "", err
	}
	var img image.Image
	if mediaKind(raw) == "video" {
		img, err = videoPoster(data, raw, width)
	} else {
		img, _, err = image.Decode(bytes.NewReader(data))
	}
	if err != nil {
		return "", err
	}
	return renderANSIImage(img, width, maxMediaRows), nil
}

func downloadMedia(raw, token string) ([]byte, error) {
	if !isHTTPURL(raw) {
		return nil, fmt.Errorf("unsupported media URL")
	}
	u, _ := url.Parse(raw)
	req, err := http.NewRequest(http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "gh-pr-review-tui")
	req.Header.Set("Accept", "image/*,video/*,application/octet-stream;q=0.8,*/*;q=0.5")
	if token != "" && isGitHubMediaURL(u.String()) {
		req.Header.Set("Authorization", "Bearer "+token)
	}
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

// renderANSIImage uses half-block characters so each rendered row is one
// terminal cell high and two source pixels tall. Colors are emitted directly,
// which keeps previews independent of external image utilities.
func renderANSIImage(img image.Image, width, maxRows int) string {
	bounds := img.Bounds()
	if bounds.Empty() || width <= 0 || maxRows <= 0 {
		return ""
	}
	height := int(math.Round(float64(width) * float64(bounds.Dy()) / float64(bounds.Dx()) / 2))
	height = clamp(height, 1, maxRows) * 2
	var b strings.Builder
	for y := 0; y < height; y += 2 {
		for x := 0; x < width; x++ {
			sx := bounds.Min.X + x*bounds.Dx()/width
			topY := bounds.Min.Y + y*bounds.Dy()/height
			bottomY := bounds.Min.Y + (y+1)*bounds.Dy()/height
			top := rgb8(img.At(sx, topY))
			bottom := rgb8(img.At(sx, bottomY))
			fmt.Fprintf(&b, "\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm▀",
				top[0], top[1], top[2], bottom[0], bottom[1], bottom[2])
		}
		b.WriteString("\x1b[0m\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func rgb8(c color.Color) [3]uint8 {
	r, g, b, _ := c.RGBA()
	return [3]uint8{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)}
}
