package source

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestResolveDataURL(t *testing.T) {
	// 1x1 red PNG
	const data = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+ip1sAAAAASUVORK5CYII="
	src, err := Resolve(data)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()

	if src.Path == "" {
		t.Fatal("expected a temp path")
	}
	if _, err := os.Stat(src.Path); err != nil {
		t.Fatalf("temp file missing: %v", err)
	}
	if src.Kind != Image {
		t.Fatalf("Kind = %v, want Image", src.Kind)
	}
}

func TestResolveDataURLRejectsMalformed(t *testing.T) {
	if _, err := Resolve("data:image/png;base64"); err == nil {
		t.Fatal("expected an error for a data URL without a comma")
	}
}

func TestResolveLocalFile(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "poster.png")
	if err := os.WriteFile(img, []byte("not really a png"), 0o600); err != nil {
		t.Fatal(err)
	}

	validURL := (&url.URL{Scheme: "file", Path: filepath.ToSlash(img)}).String()
	refs := []string{
		img,
		validURL,                          // file:///C:/... on Windows
		"file://" + filepath.ToSlash(img), // file://C:/... as pasted from dialogs
	}

	for _, ref := range refs {
		src, err := Resolve(ref)
		if err != nil {
			t.Fatalf("Resolve(%q): %v", ref, err)
		}
		if src.Kind != Image {
			t.Fatalf("Resolve(%q).Kind = %v, want Image", ref, src.Kind)
		}
		if !filepath.IsAbs(src.Path) {
			t.Fatalf("Resolve(%q).Path = %q, want an absolute path", ref, src.Path)
		}
		if filepath.Clean(src.Path) != filepath.Clean(img) {
			t.Fatalf("Resolve(%q).Path = %q, want %q", ref, src.Path, img)
		}
		src.Close() // must not delete a user file
		if _, err := os.Stat(img); err != nil {
			t.Fatalf("Close removed the local file: %v", err)
		}
	}
}

func TestResolveLocalVideoExtensions(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"clip.mp4", "clip.webm", "loop.gif", "movie.MKV"} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		src, err := Resolve(p)
		if err != nil {
			t.Fatalf("Resolve(%q): %v", name, err)
		}
		if src.Kind != Video {
			t.Fatalf("Resolve(%q).Kind = %v, want Video", name, src.Kind)
		}
	}
}

func TestResolveErrors(t *testing.T) {
	if _, err := Resolve("   "); err == nil {
		t.Fatal("expected an error for an empty reference")
	}
	if _, err := Resolve(filepath.Join(t.TempDir(), "missing.png")); err == nil {
		t.Fatal("expected an error for a missing file")
	}
	if _, err := Resolve(t.TempDir()); err == nil {
		t.Fatal("expected an error for a directory")
	}
}

func TestExtractImageURL(t *testing.T) {
	cases := []struct {
		name string
		html string
		want string
	}{
		{
			name: "og:image relative",
			html: `<html><head><meta property="og:image" content="/img/poster.jpg"></head></html>`,
			want: "https://example.com/img/poster.jpg",
		},
		{
			name: "twitter:image absolute",
			html: `<meta name="twitter:image" content="https://cdn.example.com/a.png">`,
			want: "https://cdn.example.com/a.png",
		},
		{
			name: "img tag fallback",
			html: `<body><img data-src="art.webp"></body>`,
			want: "https://example.com/movie/art.webp",
		},
		{
			name: "ignores data URLs",
			html: `<img src="data:image/png;base64,AAAA">`,
			want: "",
		},
		{
			name: "ignores tracking pixels",
			html: `<img src="/pixel/1x1.gif">`,
			want: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := extractImageURL([]byte(tc.html), "https://example.com/movie/1")
			if got != tc.want {
				t.Fatalf("extractImageURL() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestExtractRedirectURL(t *testing.T) {
	cases := []struct {
		name string
		ref  string
		body string
		want string
	}{
		{
			name: "google url query",
			ref:  "https://www.google.com/url?q=https%3A%2F%2Fexample.com%2Fa.jpg&sa=D",
			body: "",
			want: "https://example.com/a.jpg",
		},
		{
			name: "meta refresh",
			ref:  "https://example.com/page",
			body: `<meta http-equiv="refresh" content="0; url=https://cdn.example.com/b.png">`,
			want: "https://cdn.example.com/b.png",
		},
		{
			name: "js location replace",
			ref:  "https://example.com/page",
			body: `<script>window.location.replace("https://cdn.example.com/c.jpg")</script>`,
			want: "https://cdn.example.com/c.jpg",
		},
		{
			name: "no redirect",
			ref:  "https://example.com/page",
			body: `<html><body>nothing here</body></html>`,
			want: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := extractRedirectURL([]byte(tc.body), tc.ref, tc.ref)
			if got != tc.want {
				t.Fatalf("extractRedirectURL() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLooksLikeImageBytes(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		want bool
	}{
		{"jpeg", []byte{0xff, 0xd8, 0xff, 0xe0}, true},
		{"png", []byte{0x89, 'P', 'N', 'G'}, true},
		{"gif", []byte("GIF89a"), true},
		{"webp", append([]byte("RIFF\x00\x00\x00\x00"), []byte("WEBP\x00")...), true},
		{"bmp", []byte("BM\x00\x00"), true},
		{"tiff little endian", []byte("II*\x00"), true},
		{"html", []byte("<html>"), false},
		{"too short", []byte("BM"), false},
		{"empty", nil, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := looksLikeImageBytes(tc.data); got != tc.want {
				t.Fatalf("looksLikeImageBytes(%q) = %v, want %v", tc.data, got, tc.want)
			}
		})
	}
}

func TestExtFromMimeOrURL(t *testing.T) {
	cases := []struct {
		mime   string
		srcURL string
		data   []byte
		want   string
	}{
		{"image/jpeg", "", nil, ".jpg"},
		{"image/png; charset=binary", "", nil, ".png"},
		{"application/octet-stream", "https://example.com/a.webp", nil, ".webp"},
		{"application/octet-stream", "", []byte{0xff, 0xd8, 0xff, 0xe0}, ".jpg"},
		{"application/octet-stream", "", []byte("GIF89a"), ".gif"},
		{"application/octet-stream", "", []byte("unknown"), ".img"},
	}

	for _, tc := range cases {
		if got := extFromMimeOrURL(tc.mime, tc.srcURL, tc.data); got != tc.want {
			t.Fatalf("extFromMimeOrURL(%q, %q) = %q, want %q", tc.mime, tc.srcURL, got, tc.want)
		}
	}
}

func TestIsRemoteAndIsDataURL(t *testing.T) {
	remote := map[string]bool{
		"https://example.com/a.png": true,
		"HTTP://EXAMPLE.COM/a":      true,
		"C:/pics/a.png":             false,
		"file:///C:/pics/a.png":     false,
		"not a url":                 false,
	}
	for ref, want := range remote {
		if got := isRemote(ref); got != want {
			t.Fatalf("isRemote(%q) = %v, want %v", ref, got, want)
		}
	}

	if !isDataURL("DATA:image/png;base64,AA") {
		t.Fatal("isDataURL should be case insensitive")
	}
	if isDataURL("https://example.com") {
		t.Fatal("isDataURL matched a plain URL")
	}
}
