# goimg

A pure-Go library and CLI for displaying images, videos, and GIFs in a
sixel-capable terminal from local files, URLs, data URLs, and image-bearing web/JS pages.

## Features

- Display images (JPEG, PNG, GIF, BMP, TIFF, WebP, and more)
- Render from local files, `file://`, `http(s)` URLs, `data:` URLs, and web/JS pages/links that expose an image URL (og:image, twitter:image, img/src, JSON image fields, and absolute image URLs found in fetched content)
- Play videos (MP4, AVI, MOV, MKV, WebM, FLV, WMV) and animated GIFs
- Multiple output protocols: `sixel`, `kitty`, `iterm2`, `halfblock` (ANSI truecolor Unicode blocks), with `auto` detection
- Dynamic FPS detection via `ffprobe` (capped at 30 FPS)
- Automatic terminal size detection and adaptive scaling
- Graceful Ctrl+C handling during playback
- Pure-Go sixel encoder (no CGo, no libsixel dependency)
- FFmpeg/ffprobe used only for video frame extraction

## Install

### Library

```bash
go get github.com/cozykun/goimg
```

### CLI

```bash
go install github.com/cozykun/goimg/cmd/goimg@latest
```

## Library usage

```go
package main

import "github.com/cozykun/goimg"

func main() {
    // Display an image or video (auto-detected by extension)
    if err := goimg.View("photo.jpg"); err != nil {
        panic(err)
    }

    // Or use the Player for more control
    p := goimg.New(goimg.Config{
        MaxWidth:  1280,
        MaxHeight: 720,
        FPS:       24,
    })
    if err := p.ViewVideo("clip.mp4"); err != nil {
        panic(err)
    }
}
```

### Config

| Field | Description | Default |
|---|---|---|
| `MaxWidth`, `MaxHeight` | Render bounds in pixels | terminal size × cell size |
| `CellW`, `CellH` | Pixel size per terminal cell (for bounds calc) | `10`, `10` |
| `FPS` | Video FPS cap | `30` |
| `Output` | Output file for sixel data | `os.Stdout` |
| `NoCtrlC` | Disable Ctrl+C handling during video playback | `false` |

Environment overrides (when MaxWidth/MaxHeight are not set in Config):

- `GOIMG_MAX_PX_W` - max pixel width
- `GOIMG_MAX_PX_H` - max pixel height

## CLI usage

```bash
goimg photo.jpg
goimg https://example.com/poster.jpg
goimg https://example.com/movie-page   # extracts og:image/twitter:image/img URL
goimg "data:image/png;base64,..."
goimg --protocol halfblock photo.jpg
goimg --protocol kitty photo.jpg
goimg video.mp4
```

Protocols:
- `auto` (default): detects from terminal env; falls back to `halfblock`
- `sixel`: best for sixel-capable terminals (xterm/mlterm/foot/contour/Windows Terminal with sixel)
- `kitty`: Kitty graphics protocol (Kitty, Ghostty; WezTerm also supports it in some setups)
- `iterm2`: iTerm2 inline image protocol (iTerm2, WezTerm, mintty)
- `halfblock`: portable ANSI truecolor fallback using Unicode half blocks; works in most modern terminals including GNOME Terminal, macOS Terminal.app, VS Code terminal, and Alacritty (requires truecolor support)

## Requirements

- For best quality: a terminal supporting sixel, Kitty, or iTerm2 graphics.
- Portable fallback: `halfblock` works in most modern terminals with truecolor/Unicode support (GNOME Terminal, macOS Terminal.app, VS Code integrated terminal, Alacritty, etc.).
- `ffmpeg` and `ffprobe` in PATH for video/GIF playback

## License

GPL-3.0, matching the original project. See [LICENSE](LICENSE).
