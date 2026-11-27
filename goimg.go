// Package goimg is a Go library for displaying images, videos, and GIFs
// directly in a terminal using sixel graphics.
//
// Images are decoded with the standard image package, scaled to fit the
// terminal, and rendered using terminal graphics protocols. Videos are rendered
// by extracting frames with ffmpeg/ffprobe and playing them back at (capped)
// original frame rate.
//
// No CGo or libsixel is required: a built-in pure-Go sixel encoder is used.
package goimg

import (
	"errors"
	"fmt"
	"image"
	"os"
	"strconv"
)

// Default render bounds when the terminal size cannot be determined.
const (
	defaultCols = 120
	defaultRows = 40

	// Default character-cell pixel size used to convert terminal dimensions
	// into a pixel render bound.
	defaultCellW = 10
	defaultCellH = 10

	// Maximum video FPS for terminal compatibility.
	maxFPS = 30.0

	// Maximum palette size for the built-in sixel encoder.
	maxPalette = 256
)

// Video file extensions handled by the video playback path.
var videoExtensions = map[string]struct{}{
	"mp4": {}, "avi": {}, "mov": {}, "mkv": {}, "webm": {},
	"flv": {}, "wmv": {}, "gif": {},
}

// Config holds rendering options.
type Config struct {
	// MaxWidth and MaxHeight bound the rendered image in pixels. If both are
	// zero, the terminal size (converted via cell dimensions) is used.
	MaxWidth, MaxHeight int

	// CellW and CellH are the pixel dimensions of one terminal character cell.
	// They are only used when MaxWidth/MaxHeight are not set. Defaults are
	// 10x10.
	CellW, CellH int

	// FPS cap for video playback. Zero means the default cap (30 FPS).
	FPS float64

	// Output is the destination for output. Defaults to os.Stdout.
	Output *os.File

	// NoCtrlC disables Ctrl+C handling during video playback.
	NoCtrlC bool

	// Protocol selects rendering protocol: auto, sixel, kitty, iterm2, halfblock.
	// Auto detects from env/terminal hints and falls back to halfblock.
	Protocol Protocol
}

// Player renders images and videos to a sixel-capable terminal.
type Player struct {
	cfg Config
}

// New creates a Player with the given config. Zero values are filled with
// defaults.
func New(cfg Config) *Player {
	p := &Player{cfg: cfg}
	if p.cfg.Output == nil {
		p.cfg.Output = os.Stdout
	}
	if p.cfg.CellW <= 0 {
		p.cfg.CellW = defaultCellW
	}
	if p.cfg.CellH <= 0 {
		p.cfg.CellH = defaultCellH
	}
	if p.cfg.FPS <= 0 {
		p.cfg.FPS = maxFPS
	}
	return p
}

// View is a convenience function that displays an image or video from a local
// path, file:// URL, http(s) URL, data URL, or a web/JS page containing an image.
func View(ref string) error {
	return New(Config{}).View(ref)
}

// ViewImage decodes and displays an image file at path.
func ViewImage(path string) error {
	return New(Config{}).ViewImage(path)
}

// ViewVideo plays a video (or animated GIF) file at path.
func ViewVideo(path string) error {
	return New(Config{}).ViewVideo(path)
}

// View displays an image or video from a local path, file:// URL, http(s)
// URL, data URL, or a web/JS page that contains an image.
func (p *Player) View(ref string) error {
	src, err := resolveSource(ref)
	if err != nil {
		return err
	}
	defer src.Close()

	if src.kind == sourceRemoteVideo || isLikelyVideoRef(src.localPath, src.mime) {
		return p.viewVideoFile(src.localPath)
	}
	return p.viewImageFile(src.localPath, ref)
}

// ViewImage decodes and displays an image from a local path, URL, data URL,
// or web/JS page that contains an image.
func (p *Player) ViewImage(ref string) error {
	src, err := resolveSource(ref)
	if err != nil {
		return err
	}
	defer src.Close()
	return p.viewImageFile(src.localPath, ref)
}

func (p *Player) viewImageFile(localPath, originalRef string) error {
	f, err := os.Open(localPath)
	if err != nil {
		return err
	}
	defer f.Close()

	img, _, err := image.Decode(f)
	if err != nil {
		return fmt.Errorf("goimg: decode %q: %w", originalRef, err)
	}
	return p.RenderImage(img)
}

// RenderImage renders an in-memory image to the player's output.
func (p *Player) RenderImage(img image.Image) error {
	return renderByProtocol(p, img)
}

// RenderTestPattern renders a built-in test pattern.
func (p *Player) RenderTestPattern() error {
	w, h := 120, 60
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r := uint8(x * 255 / w)
			g := uint8(y * 255 / h)
			b := uint8((x + y) % 256)
			img.Pix[(y*w+x)*4+0] = r
			img.Pix[(y*w+x)*4+1] = g
			img.Pix[(y*w+x)*4+2] = b
			img.Pix[(y*w+x)*4+3] = 255
		}
	}
	return renderByProtocol(p, img)
}

// TestPattern displays a built-in test pattern using default config.
func TestPattern() error {
	return New(Config{}).RenderTestPattern()
}

// ViewVideo plays a video (or animated GIF) from a local path or remote URL.
func (p *Player) ViewVideo(ref string) error {
	src, err := resolveSource(ref)
	if err != nil {
		return err
	}
	defer src.Close()
	return p.viewVideoFile(src.localPath)
}

func (p *Player) viewVideoFile(localPath string) error {
	fps, err := detectFPS(localPath)
	if err != nil {
		fps = 30.0
	}
	if fps > p.cfg.FPS {
		fps = p.cfg.FPS
	}
	if fps <= 0 {
		fps = maxFPS
	}
	return playVideo(localPath, p, fps)
}

// bounds computes the render pixel bounds for an image of size iw x ih.
func (p *Player) bounds(iw, ih int) (int, int) {
	if p.cfg.MaxWidth > 0 && p.cfg.MaxHeight > 0 {
		return p.cfg.MaxWidth, p.cfg.MaxHeight
	}
	if v := os.Getenv("GOIMG_MAX_PX_W"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			p.cfg.MaxWidth = n
		}
	}
	if v := os.Getenv("GOIMG_MAX_PX_H"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			p.cfg.MaxHeight = n
		}
	}
	if p.cfg.MaxWidth > 0 && p.cfg.MaxHeight > 0 {
		return p.cfg.MaxWidth, p.cfg.MaxHeight
	}

	cols, rows := terminalSize()
	cellW := p.cfg.CellW
	cellH := p.cfg.CellH
	w := cols * cellW
	h := rows * cellH
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	return w, h
}

// ensure the imports above are all used.
var _ = errors.New
var _ = strconv.Itoa
