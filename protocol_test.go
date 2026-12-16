package goimg

import (
	"bytes"
	"image"
	"image/color"
	"os"
	"strings"
	"testing"
)

// clearTerminalEnv blanks every environment variable detectProtocol reads, so
// each case starts from the same "unknown terminal" state regardless of the
// machine or CI runner running the test.
func clearTerminalEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"GOIMG_PROTOCOL",
		"TERM",
		"TERM_PROGRAM",
		"KITTY_WINDOW_ID",
		"LC_TERMINAL",
		"WEZTERM_EXECUTABLE",
		"GHOSTTY_RESOURCES_DIR",
		"WT_SESSION",
		"VTE_VERSION",
	} {
		t.Setenv(k, "")
	}
}

func TestDetectProtocolEnvOverrideWins(t *testing.T) {
	for _, want := range []Protocol{ProtocolSixel, ProtocolKitty, ProtocolITerm2, ProtocolHalfblock} {
		t.Run(string(want), func(t *testing.T) {
			clearTerminalEnv(t)
			t.Setenv("GOIMG_PROTOCOL", string(want))
			// Conflicting terminal hints must not override an explicit choice.
			t.Setenv("KITTY_WINDOW_ID", "1")
			t.Setenv("TERM_PROGRAM", "iTerm.app")
			t.Setenv("WT_SESSION", "1")

			if got := detectProtocol(); got != want {
				t.Fatalf("detectProtocol() = %q, want %q", got, want)
			}
		})
	}
}

func TestDetectProtocolIgnoresUnknownEnvOverride(t *testing.T) {
	clearTerminalEnv(t)
	t.Setenv("GOIMG_PROTOCOL", "not-a-protocol")

	if got := detectProtocol(); got != ProtocolHalfblock {
		t.Fatalf("detectProtocol() = %q, want %q", got, ProtocolHalfblock)
	}
}

func TestDetectProtocolFromTerminalHints(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want Protocol
	}{
		{
			name: "kitty window id",
			env:  map[string]string{"KITTY_WINDOW_ID": "2"},
			want: ProtocolKitty,
		},
		{
			name: "kitty via TERM case insensitive",
			env:  map[string]string{"TERM": "xterm-Kitty"},
			want: ProtocolKitty,
		},
		{
			name: "iterm2 via TERM_PROGRAM",
			env:  map[string]string{"TERM_PROGRAM": "iTerm.app"},
			want: ProtocolITerm2,
		},
		{
			name: "iterm2 via LC_TERMINAL",
			env:  map[string]string{"LC_TERMINAL": "iTerm2"},
			want: ProtocolITerm2,
		},
		{
			name: "iterm2 via WezTerm",
			env:  map[string]string{"WEZTERM_EXECUTABLE": "/usr/bin/wezterm"},
			want: ProtocolITerm2,
		},
		{
			name: "ghostty via TERM_PROGRAM",
			env:  map[string]string{"TERM_PROGRAM": "ghostty"},
			want: ProtocolKitty,
		},
		{
			name: "sixel via TERM mlterm",
			env:  map[string]string{"TERM": "mlterm"},
			want: ProtocolSixel,
		},
		{
			name: "sixel via TERM foot",
			env:  map[string]string{"TERM": "foot"},
			want: ProtocolSixel,
		},
		{
			name: "sixel via TERM contour",
			env:  map[string]string{"TERM": "contour"},
			want: ProtocolSixel,
		},
		{
			name: "sixel via Windows Terminal",
			env:  map[string]string{"WT_SESSION": "6f2e"},
			want: ProtocolSixel,
		},
		{
			name: "halfblock via VS Code",
			env:  map[string]string{"TERM_PROGRAM": "vscode"},
			want: ProtocolHalfblock,
		},
		{
			name: "halfblock via Apple Terminal",
			env:  map[string]string{"TERM_PROGRAM": "Apple_Terminal"},
			want: ProtocolHalfblock,
		},
		{
			name: "halfblock via VTE",
			env:  map[string]string{"VTE_VERSION": "7000"},
			want: ProtocolHalfblock,
		},
		{
			name: "halfblock via alacritty",
			env:  map[string]string{"TERM": "alacritty"},
			want: ProtocolHalfblock,
		},
		{
			name: "halfblock fallback",
			env:  nil,
			want: ProtocolHalfblock,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearTerminalEnv(t)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			if got := detectProtocol(); got != tc.want {
				t.Fatalf("detectProtocol() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPlayerProtocolExplicitConfigBeatsEnv(t *testing.T) {
	clearTerminalEnv(t)
	t.Setenv("GOIMG_PROTOCOL", string(ProtocolSixel))

	p := New(Config{Protocol: ProtocolHalfblock})
	if got := p.protocol(); got != ProtocolHalfblock {
		t.Fatalf("protocol() = %q, want %q", got, ProtocolHalfblock)
	}
}

func TestPlayerProtocolAutoDetects(t *testing.T) {
	clearTerminalEnv(t)
	t.Setenv("KITTY_WINDOW_ID", "1")

	for _, cfg := range []Protocol{"", ProtocolAuto} {
		p := New(Config{Protocol: cfg})
		if got := p.protocol(); got != ProtocolKitty {
			t.Fatalf("protocol() with config %q = %q, want %q", cfg, got, ProtocolKitty)
		}
	}
}

// testImage builds a small image with a handful of distinct colours so every
// renderer has something non-trivial to encode.
func testImage() image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.Set(x, y, color.RGBA{
				R: uint8(x * 60),
				G: uint8(y * 60),
				B: uint8((x + y) * 30),
				A: 255,
			})
		}
	}
	return img
}

// renderToTemp runs render on a fresh temp file and returns the bytes written.
func renderToTemp(t *testing.T, render func(out *os.File, img image.Image) error) []byte {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "frame-*.bin")
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	defer f.Close()

	if err := render(f, testImage()); err != nil {
		t.Fatalf("render: %v", err)
	}
	out, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	return out
}

func TestRenderHalfblockUsesTruecolorHalfBlocks(t *testing.T) {
	out := renderToTemp(t, renderHalfblock)
	if !bytes.Contains(out, []byte("\x1b[38;2;")) {
		t.Fatalf("halfblock output missing truecolor foreground sequence: %q", out)
	}
	if !bytes.Contains(out, []byte("▀")) {
		t.Fatalf("halfblock output missing upper half block rune")
	}
	if !bytes.HasSuffix(out, []byte("\n")) {
		t.Fatalf("halfblock output missing trailing newline")
	}
}

func TestRenderKittyEmitsGraphicsProtocol(t *testing.T) {
	out := renderToTemp(t, renderKitty)
	if !bytes.HasPrefix(out, []byte("\x1b_Ga=T,f=100,m=0;")) {
		t.Fatalf("kitty output missing transmit header: %q", out[:min(len(out), 32)])
	}
	if !bytes.Contains(out, []byte("\x1b\\")) {
		t.Fatalf("kitty output missing string terminator")
	}
}

func TestRenderKittyChunksLargePayloads(t *testing.T) {
	// Noise does not compress, so the base64 payload is far larger than the
	// 4096-byte chunk size and the continuation branch is exercised.
	img := image.NewRGBA(image.Rect(0, 0, 128, 128))
	seed := uint32(1)
	for y := 0; y < 128; y++ {
		for x := 0; x < 128; x++ {
			seed = seed*1664525 + 1013904223
			img.Set(x, y, color.RGBA{
				R: uint8(seed >> 24),
				G: uint8(seed >> 16),
				B: uint8(seed >> 8),
				A: 255,
			})
		}
	}

	f, err := os.CreateTemp(t.TempDir(), "frame-*.bin")
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	defer f.Close()
	if err := renderKitty(f, img); err != nil {
		t.Fatalf("renderKitty: %v", err)
	}
	out, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}

	if !bytes.Contains(out, []byte("\x1b_Ga=T,f=100,m=1;")) {
		t.Fatalf("large kitty payload should request a follow-up chunk")
	}
	if !bytes.Contains(out, []byte("\x1b_Gm=")) {
		t.Fatalf("large kitty payload should emit a continuation chunk")
	}
}

func TestRenderITerm2EmitsInlineImage(t *testing.T) {
	out := renderToTemp(t, renderITerm2)
	if !bytes.HasPrefix(out, []byte("\x1b]1337;File=inline=1;preserveAspectRatio=1:")) {
		t.Fatalf("iterm2 output missing inline image header: %q", out[:min(len(out), 48)])
	}
	if !bytes.HasSuffix(out, []byte("\a\n")) {
		t.Fatalf("iterm2 output missing bell terminator and newline")
	}
}

func TestRenderSixelWrapsEncoderOutput(t *testing.T) {
	img := testImage()
	rgb := toRGB8(img)

	f, err := os.CreateTemp(t.TempDir(), "frame-*.bin")
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	defer f.Close()

	if err := renderSixel(f, rgb, img.Bounds().Dx(), img.Bounds().Dy()); err != nil {
		t.Fatalf("renderSixel: %v", err)
	}
	out, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !bytes.HasPrefix(out, []byte("\x1bPq")) {
		t.Fatalf("sixel output missing DCS introducer: %q", out[:min(len(out), 16)])
	}
	if !bytes.HasSuffix(out, []byte("\x1b\\")) {
		t.Fatalf("sixel output missing string terminator")
	}
}

func TestRenderImageDispatchesByProtocol(t *testing.T) {
	cases := []struct {
		protocol Protocol
		prefix   string
	}{
		{ProtocolHalfblock, "\x1b[38;2;"},
		{ProtocolKitty, "\x1b_Ga=T,f=100,"},
		{ProtocolITerm2, "\x1b]1337;File=inline=1"},
		{ProtocolSixel, "\x1bPq"},
		{ProtocolAuto, "\x1b[38;2;"}, // auto falls back to halfblock with no hints
	}

	for _, tc := range cases {
		t.Run(string(tc.protocol), func(t *testing.T) {
			clearTerminalEnv(t)
			f, err := os.CreateTemp(t.TempDir(), "frame-*.bin")
			if err != nil {
				t.Fatalf("CreateTemp: %v", err)
			}
			defer f.Close()

			p := New(Config{Protocol: tc.protocol, Output: f, MaxWidth: 4, MaxHeight: 4})
			if err := p.RenderImage(testImage()); err != nil {
				t.Fatalf("RenderImage: %v", err)
			}
			out, err := os.ReadFile(f.Name())
			if err != nil {
				t.Fatalf("ReadFile: %v", err)
			}
			if !strings.HasPrefix(string(out), tc.prefix) {
				t.Fatalf("output for %q starts with %q, want prefix %q", tc.protocol, out[:min(len(out), len(tc.prefix))], tc.prefix)
			}
		})
	}
}
