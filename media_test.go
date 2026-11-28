package main

import (
	"bytes"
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
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
)

func TestExtractMediaURLs(t *testing.T) {
	bodies := []string{
		`Before: ![first](https://github.com/user-attachments/assets/abc.png "first")`,
		`<img src="https://example.com/figure.jpg" />`,
		`Recording: https://example.com/demo.webm?raw=1`,
		`Docs: https://example.com/guide and ![repeat](https://github.com/user-attachments/assets/abc.png)`,
	}
	got := extractMediaURLs(bodies...)
	want := []string{
		"https://github.com/user-attachments/assets/abc.png",
		"https://example.com/figure.jpg",
		"https://example.com/demo.webm?raw=1",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("extractMediaURLs = %q, want %q", got, want)
	}
	if kind := mediaKind("https://example.com/demo.webm?raw=1"); kind != "video" {
		t.Fatalf("video kind = %q", kind)
	}
}

func TestRenderANSIImageUsesHalfBlocks(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 60), G: uint8(y * 60), B: 120, A: 255})
		}
	}
	out := renderANSIImage(img, 4, 2)
	lines := strings.Split(out, "\n")
	if len(lines) != 2 {
		t.Fatalf("preview lines = %d, want 2: %q", len(lines), out)
	}
	for _, line := range lines {
		plain := ansiEscapeRE.ReplaceAllString(line, "")
		if got := utf8.RuneCountInString(plain); got != 4 {
			t.Fatalf("preview width = %d, want 4: %q", got, plain)
		}
		if !strings.Contains(plain, "▀") {
			t.Fatalf("preview missing half-block cells: %q", plain)
		}
	}
	if !strings.Contains(out, "\x1b[38;2;") || !strings.Contains(out, "\x1b[48;2;") {
		t.Fatalf("preview missing foreground/background colors: %q", out)
	}
}

func TestVideoPosterPreview(t *testing.T) {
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
	img, err := videoPoster(data, "https://example.com/clip.mp4", 8)
	if err != nil {
		t.Fatalf("video poster: %v", err)
	}
	if out := renderANSIImage(img, 8, 2); !strings.Contains(out, "▀") {
		t.Fatalf("video poster preview missing image cells: %q", out)
	}
}

func TestOverviewLoadsInlineMediaPreview(t *testing.T) {
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 80, 40))
	for y := 0; y < 40; y++ {
		for x := 0; x < 80; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 3), G: uint8(y * 6), B: 90, A: 255})
		}
	}
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	pngBytes := buf.Bytes()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer srv.Close()

	r, _ := fakeRunner(t)
	m := newModel(r, 42)
	m, _ = step(m, tea.WindowSizeMsg{Width: 120, Height: 40})
	mediaURL := srv.URL + "/shot.png"
	pr := PR{Number: 42, Title: "Fix parser", Body: "Screenshot: ![" + mediaURL + "](" + mediaURL + ")"}
	m.selectedPR = &pr
	m.view = viewPR

	m, cmd := step(m, detailMsg{overview: pr})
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
	if !strings.Contains(m.media[0].Preview, "▀") {
		t.Fatalf("media preview missing image cells: %q", m.media[0].Preview)
	}
	view := m.overviewContent()
	for _, want := range []string{"Media", mediaURL, "▀"} {
		if !strings.Contains(view, want) {
			t.Fatalf("overview missing %q: %q", want, view)
		}
	}
}
