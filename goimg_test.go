package goimg

import (
	"image"
	"image/color"
	"os"
	"testing"
)

func TestResizeForBoundsNoUpscale(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 48, 32))
	got := resize(img, 240, 180)
	if got.Bounds().Dx() != 48 || got.Bounds().Dy() != 32 {
		t.Fatalf("expected 48x32, got %dx%d", got.Bounds().Dx(), got.Bounds().Dy())
	}
}

func TestResizeForBoundsStaysInside(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 640, 320))
	got := resize(img, 120, 90)
	if got.Bounds().Dx() != 120 || got.Bounds().Dy() != 60 {
		t.Fatalf("expected 120x60, got %dx%d", got.Bounds().Dx(), got.Bounds().Dy())
	}
}

func TestEncodeSixelHeader(t *testing.T) {
	rgb := make([]byte, 4*3)
	for i := range rgb {
		rgb[i] = 255
	}
	out := encodeSixel(rgb, 2, 2, 16)
	if len(out) == 0 {
		t.Fatal("empty output")
	}
	if out[0] != '"' {
		t.Fatalf("expected sixel raster header, got %q", out[:1])
	}
	if out[len(out)-1] != '-' {
		t.Fatalf("expected trailing '-', got %q", out[len(out)-1:])
	}
}

func TestNearest(t *testing.T) {
	palette := [][3]byte{{0, 0, 0}, {255, 255, 255}}
	if got := nearest(palette, [3]byte{10, 10, 10}); got != 0 {
		t.Fatalf("expected 0, got %d", got)
	}
	if got := nearest(palette, [3]byte{240, 240, 240}); got != 1 {
		t.Fatalf("expected 1, got %d", got)
	}
}

func TestToRGB8(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 1, G: 2, B: 3, A: 255})
	rgb := toRGB8(img)
	if len(rgb) != 3 || rgb[0] != 1 || rgb[1] != 2 || rgb[2] != 3 {
		t.Fatalf("unexpected rgb: %v", rgb)
	}
}

func TestDetectFPSEmpty(t *testing.T) {
	// detectFPS on a non-existent/non-video path should error.
	if _, err := detectFPS("/no/such/file.mp4"); err == nil {
		t.Fatal("expected error")
	}
}

func TestRenderImageToFile(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "out-*.sixel")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	p := New(Config{Output: f, MaxWidth: 20, MaxHeight: 20})
	img := image.NewRGBA(image.Rect(0, 0, 10, 10))
	if err := p.RenderImage(img); err != nil {
		t.Fatalf("RenderImage: %v", err)
	}
	fi, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if fi.Size() == 0 {
		t.Fatal("expected output")
	}
}

func TestResolveDataURL(t *testing.T) {
	// 1x1 red PNG
	const data = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+ip1sAAAAASUVORK5CYII="
	src, err := resolveSource(data)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if src.localPath == "" {
		t.Fatal("expected localPath")
	}
	if _, err := os.Stat(src.localPath); err != nil {
		t.Fatal(err)
	}
}

func TestExtractImageURL(t *testing.T) {
	html := `<html><head><meta property="og:image" content="/img/poster.jpg"></head></html>`
	got := extractImageURL([]byte(html), "https://example.com/movie/1")
	want := "https://example.com/img/poster.jpg"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}
