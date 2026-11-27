package goimg

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"os"
	"strings"
	"syscall"
)

// Protocol selects the terminal image rendering protocol.
type Protocol string

const (
	ProtocolAuto      Protocol = "auto"
	ProtocolSixel     Protocol = "sixel"
	ProtocolKitty     Protocol = "kitty"
	ProtocolITerm2    Protocol = "iterm2"
	ProtocolHalfblock Protocol = "halfblock"
)

func detectProtocol() Protocol {
	if v := strings.ToLower(os.Getenv("GOIMG_PROTOCOL")); v != "" {
		switch Protocol(v) {
		case ProtocolSixel, ProtocolKitty, ProtocolITerm2, ProtocolHalfblock:
			return Protocol(v)
		}
	}
	term := os.Getenv("TERM")
	termProgram := os.Getenv("TERM_PROGRAM")
	if os.Getenv("KITTY_WINDOW_ID") != "" || strings.Contains(strings.ToLower(term), "kitty") {
		return ProtocolKitty
	}
	if termProgram == "iTerm.app" || os.Getenv("LC_TERMINAL") == "iTerm2" {
		return ProtocolITerm2
	}
	if os.Getenv("WEZTERM_EXECUTABLE") != "" || termProgram == "WezTerm" {
		return ProtocolITerm2
	}
	if termProgram == "ghostty" || os.Getenv("GHOSTTY_RESOURCES_DIR") != "" {
		return ProtocolKitty
	}
	// Sixel-capable terminals commonly expose these hints; otherwise halfblock.
	if strings.Contains(term, "mlterm") || strings.Contains(term, "foot") || strings.Contains(term, "contour") {
		return ProtocolSixel
	}
	if os.Getenv("WT_SESSION") != "" { // Windows Terminal, sixel may be enabled; keep sixel as best-effort
		return ProtocolSixel
	}
	// Portable fallback for GNOME Terminal, Terminal.app, VS Code, Alacritty, etc.
	if os.Getenv("TERM_PROGRAM") == "vscode" || os.Getenv("TERM_PROGRAM") == "Apple_Terminal" || os.Getenv("VTE_VERSION") != "" || strings.Contains(strings.ToLower(term), "alacritty") {
		return ProtocolHalfblock
	}
	return ProtocolHalfblock
}

func (p *Player) protocol() Protocol {
	if p.cfg.Protocol != "" && p.cfg.Protocol != ProtocolAuto {
		return p.cfg.Protocol
	}
	return detectProtocol()
}

func renderByProtocol(p *Player, img image.Image) error {
	return renderFrameByProtocol(p, resizeToCells(img, p))
}

func renderFrameByProtocol(p *Player, rs image.Image) error {
	switch p.protocol() {
	case ProtocolKitty:
		return renderKitty(p.cfg.Output, rs)
	case ProtocolITerm2:
		return renderITerm2(p.cfg.Output, rs)
	case ProtocolHalfblock:
		return renderHalfblock(p.cfg.Output, rs)
	default:
		rgb := toRGB8(rs)
		if err := renderSixel(p.cfg.Output, rgb, rs.Bounds().Dx(), rs.Bounds().Dy()); err != nil {
			return err
		}
		_, err := fmt.Fprintln(p.cfg.Output)
		return err
	}
}

func resizeToCells(img image.Image, p *Player) image.Image {
	maxW, maxH := p.bounds(img.Bounds().Dx(), img.Bounds().Dy())
	proto := p.protocol()
	if proto == ProtocolHalfblock {
		cols, rows := terminalSize()
		// halfblock uses 1 cell wide, 2 pixels high per cell
		cw, ch := cols, rows*2
		if cw < 1 {
			cw = 1
		}
		if ch < 2 {
			ch = 2
		}
		if p.cfg.MaxWidth > 0 {
			cw = p.cfg.MaxWidth
		}
		if p.cfg.MaxHeight > 0 {
			ch = p.cfg.MaxHeight
		}
		return resize(img, cw, ch)
	}
	return resize(img, maxW, maxH)
}

func renderHalfblock(out *os.File, img image.Image) error {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	var buf bytes.Buffer
	for y := 0; y < h; y += 2 {
		for x := 0; x < w; x++ {
			r1, g1, b1, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			r2, g2, b2, a2 := uint32(0), uint32(0), uint32(0), uint32(0)
			if y+1 < h {
				r2, g2, b2, a2 = img.At(b.Min.X+x, b.Min.Y+y+1).RGBA()
			}
			// top pixel = foreground, bottom = background; use ▀
			if y+1 >= h || a2 == 0 {
				fmt.Fprintf(&buf, "\x1b[38;2;%d;%d;%dm▀\x1b[0m", r1>>8, g1>>8, b1>>8)
			} else {
				fmt.Fprintf(&buf, "\x1b[38;2;%d;%d;%d;48;2;%d;%d;%dm▀", r1>>8, g1>>8, b1>>8, r2>>8, g2>>8, b2>>8)
			}
		}
		buf.WriteString("\x1b[0m\n")
	}
	_, err := out.Write(buf.Bytes())
	if err != nil {
		return err
	}
	if err := out.Sync(); err != nil {
		if pe, ok := err.(*os.PathError); ok && pe.Err == syscall.EINVAL {
			return nil
		}
		return err
	}
	return nil
}

func renderKitty(out *os.File, img image.Image) error {
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		return err
	}
	enc := base64.StdEncoding.EncodeToString(pngBuf.Bytes())
	const chunk = 4096
	for i := 0; i < len(enc); i += chunk {
		end := i + chunk
		more := 1
		if end >= len(enc) {
			end = len(enc)
			more = 0
		}
		if i == 0 {
			fmt.Fprintf(out, "\x1b_Ga=T,f=100,m=%d;%s\x1b\\", more, enc[i:end])
		} else {
			fmt.Fprintf(out, "\x1b_Gm=%d;%s\x1b\\", more, enc[i:end])
		}
	}
	fmt.Fprintln(out)
	if err := out.Sync(); err != nil {
		if pe, ok := err.(*os.PathError); ok && pe.Err == syscall.EINVAL {
			return nil
		}
		return err
	}
	return nil
}

func renderITerm2(out *os.File, img image.Image) error {
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		return err
	}
	enc := base64.StdEncoding.EncodeToString(pngBuf.Bytes())
	fmt.Fprintf(out, "\x1b]1337;File=inline=1;preserveAspectRatio=1:%s\a\n", enc)
	if err := out.Sync(); err != nil {
		if pe, ok := err.(*os.PathError); ok && pe.Err == syscall.EINVAL {
			return nil
		}
		return err
	}
	return nil
}
