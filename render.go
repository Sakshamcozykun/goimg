package goimg

import (
	"fmt"
	"image"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/image/draw"
	"golang.org/x/term"
)

// renderSixel writes a single sixel frame to out. It does not clear the
// screen; callers control cursor/screen behavior for images vs video playback.
func renderSixel(out *os.File, rgb []byte, w, h int) error {
	enc := encodeSixel(rgb, w, h, maxPalette)
	_, err := fmt.Fprintf(out, "\x1bPq%s\x1b\\", enc)
	if err != nil {
		return err
	}
	if err := out.Sync(); err != nil {
		if pathErr, ok := err.(*os.PathError); ok && pathErr.Err == syscall.EINVAL {
			return nil
		}
		return err
	}
	return nil
}

// writeClear restores the screen and cursor at the end of playback.
func writeClear(out *os.File) {
	out.Write([]byte("\x1b[2J\x1b[H\x1b[?25h"))
	out.Sync()
}

// writeHome moves the cursor to the home position between frames.
func writeHome(out *os.File) {
	out.Write([]byte("\x1b[H"))
	out.Sync()
}

// resize scales img to fit within maxW x maxH while preserving aspect ratio.
// Images already within the bounds are returned unchanged.
func resize(img image.Image, maxW, maxH int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= maxW && h <= maxH {
		return img
	}

	aspect := float64(w) / float64(h)
	mw := float64(maxW)
	mh := float64(maxH)

	var nw, nh float64
	if mw/mh > aspect {
		nh = mh
		nw = nh * aspect
	} else {
		nw = mw
		nh = nw / aspect
	}
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}

	dst := image.NewRGBA(image.Rect(0, 0, int(nw+0.5), int(nh+0.5)))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Over, nil)
	return dst
}

// toRGB8 converts an image to an RGB8 byte slice (row-major).
func toRGB8(img image.Image) []byte {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	rgb := make([]byte, 0, w*h*3)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			rgb = append(rgb, byte(r>>8), byte(g>>8), byte(bl>>8))
		}
	}
	return rgb
}

// terminalSize returns the terminal columns and rows, falling back to
// defaults when unavailable. On Windows the defaults are used because
// golang.org/x/term GetSize does not report meaningful values there.
func terminalSize() (int, int) {
	if runtime.GOOS == "windows" {
		return defaultCols, defaultRows
	}
	w, h, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || w == 0 || h == 0 {
		return defaultCols, defaultRows
	}
	return w, h
}

// encodeSixel is a pure-Go sixel encoder (ported from the original Rust
// fallback encoder). It builds an indexed color palette and emits a sixel
// stream. maxPalette caps the palette size.
func encodeSixel(rgb []byte, width, height, maxPalette int) string {
	var palette [][3]byte
	idx := make(map[[3]byte]byte, maxPalette)

	for i := 0; i+2 < len(rgb); i += 3 {
		c := [3]byte{rgb[i], rgb[i+1], rgb[i+2]}
		if _, ok := idx[c]; ok {
			continue
		}
		if len(palette) >= maxPalette {
			break
		}
		idx[c] = byte(len(palette))
		palette = append(palette, c)
	}

	indexed := make([]byte, 0, width*height)
	for i := 0; i+2 < len(rgb); i += 3 {
		c := [3]byte{rgb[i], rgb[i+1], rgb[i+2]}
		if j, ok := idx[c]; ok {
			indexed = append(indexed, j)
		} else {
			indexed = append(indexed, nearest(palette, c))
		}
	}

	var sb strings.Builder
	sb.WriteString(`"1;1;`)
	sb.WriteString(strconv.Itoa(width))
	sb.WriteByte(';')
	sb.WriteString(strconv.Itoa(height))

	for i, c := range palette {
		pr := byte(float64(c[0])/255.0*100.0 + 0.5)
		pg := byte(float64(c[1])/255.0*100.0 + 0.5)
		pb := byte(float64(c[2])/255.0*100.0 + 0.5)
		fmt.Fprintf(&sb, "#%d;2;%d;%d;%d", i, pr, pg, pb)
	}

	// Sixel draws one six-pixel band at a time. Within a band every color is
	// overlaid on the same rows, with '$' returning the cursor to column 0
	// before the next color and '-' advancing to the next band. Empty columns
	// before or between pixels must be emitted as '?' so later pixels do not
	// shift left.
	for band := 0; band*6 < height; band++ {
		y0 := band * 6
		firstColor := true
		for ci := range palette {
			var row strings.Builder
			row.Grow(width)
			hasPixels := false
			for x := 0; x < width; x++ {
				var bits byte
				for bit := 0; bit < 6; bit++ {
					yy := y0 + bit
					if yy >= height {
						break
					}
					if indexed[yy*width+x] == byte(ci) {
						bits |= 1 << bit
					}
				}
				if bits != 0 {
					hasPixels = true
				}
				row.WriteByte(63 + bits)
			}
			if !hasPixels {
				continue
			}
			if !firstColor {
				sb.WriteByte('$')
			}
			firstColor = false
			fmt.Fprintf(&sb, "#%d%s", ci, strings.TrimRight(row.String(), "?"))
		}
		sb.WriteByte('-')
	}
	return sb.String()
}

// nearest finds the closest palette entry to color c by squared Euclidean
// distance.
func nearest(palette [][3]byte, c [3]byte) byte {
	if len(palette) == 0 {
		return 0
	}
	tr, tg, tb := int(c[0]), int(c[1]), int(c[2])
	best := 0
	bestd := int(^uint(0) >> 1) // max int
	for i, p := range palette {
		dr := int(p[0]) - tr
		dg := int(p[1]) - tg
		db := int(p[2]) - tb
		d := dr*dr + dg*dg + db*db
		if d < bestd {
			bestd = d
			best = i
		}
	}
	return byte(best)
}

// clearRuntime keeps runtime imported only where used.
var _ = runtime.GOOS
