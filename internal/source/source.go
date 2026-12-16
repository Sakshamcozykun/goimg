// Package source turns a user-supplied reference (local path, file:// URL,
// http(s) URL, data URL or an HTML page that embeds an image) into a local
// file that the renderer can decode.
//
// It is internal because the way a reference is fetched is an implementation
// detail of goimg; the public API stays focused on drawing things.
package source

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	maxDownloadBytes = 64 << 20 // 64MB
	fetchTimeout     = 30 * time.Second
	userAgent        = "goimg/1.0 (+https://github.com/cozykun/goimg)"
)

// Video file extensions handled by the video playback path.
var videoExtensions = map[string]struct{}{
	"mp4": {}, "avi": {}, "mov": {}, "mkv": {}, "webm": {},
	"flv": {}, "wmv": {}, "gif": {},
}

// Kind says how a resolved source should be played back.
type Kind int

const (
	// Local is a file already present on disk.
	Local Kind = iota
	// Image is a still image.
	Image
	// Video is a video file or an animated GIF.
	Video
)

// Resolved holds a fetched or local source ready for rendering.
type Resolved struct {
	Kind Kind
	// Path is the local filesystem path of the source. For remote and data
	// URLs this points at a temporary file owned by the Resolved value.
	Path    string
	cleanup func()
}

// Close removes any temporary file created while resolving a remote or data
// URL. It is safe to call on a nil receiver and more than once.
func (r *Resolved) Close() {
	if r != nil && r.cleanup != nil {
		r.cleanup()
		r.cleanup = nil
	}
}

func isRemote(ref string) bool {
	u, err := url.Parse(strings.TrimSpace(ref))
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return true
	default:
		return false
	}
}

func isDataURL(ref string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(ref)), "data:")
}

func isLikelyVideoRef(ref string, mime string) bool {
	if ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(pathFromRef(ref)), ".")); ext != "" {
		if _, ok := videoExtensions[ext]; ok {
			return true
		}
	}
	mime = strings.ToLower(strings.TrimSpace(strings.Split(mime, ";")[0]))
	return strings.HasPrefix(mime, "video/") || mime == "image/gif"
}

func pathFromRef(ref string) string {
	if u, err := url.Parse(ref); err == nil && u.Path != "" {
		return u.Path
	}
	return ref
}

// Resolve locates the media referenced by ref and, for remote and data URLs,
// downloads it to a temporary file. The caller must Close the result.
func Resolve(ref string) (*Resolved, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, fmt.Errorf("goimg: empty source")
	}
	if isDataURL(ref) {
		return resolveDataURL(ref)
	}
	if isRemote(ref) {
		return resolveRemote(ref)
	}
	// local path (including file://)
	if strings.HasPrefix(strings.ToLower(ref), "file://") {
		u, err := url.Parse(ref)
		if err != nil {
			return nil, fmt.Errorf("goimg: invalid file URL: %w", err)
		}
		p := filepath.FromSlash(u.Path)
		// file://C:/x is malformed — the drive parses as the host — but it is
		// what Windows dialogs hand out, so put the drive back.
		if len(u.Host) == 2 && u.Host[1] == ':' {
			p = filepath.FromSlash(u.Host + u.Path)
		}
		// Windows file:///C:/... gives /C:/...
		if len(p) > 2 && p[0] == os.PathSeparator && p[2] == ':' {
			p = p[1:]
		}
		ref = p
	}
	abs, err := filepath.Abs(ref)
	if err != nil {
		abs = ref
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if fi.IsDir() {
		return nil, fmt.Errorf("goimg: %q is a directory", abs)
	}
	kind := Image
	if isLikelyVideoRef(abs, "") {
		kind = Video
	}
	return &Resolved{Kind: kind, Path: abs}, nil
}

func resolveDataURL(ref string) (*Resolved, error) {
	// data:[<mediatype>][;base64],<data>
	comma := strings.Index(ref, ",")
	if comma < 0 {
		return nil, fmt.Errorf("goimg: invalid data URL")
	}
	meta := ref[len("data:"):comma]
	data := ref[comma+1:]
	mime := "application/octet-stream"
	isBase64 := false
	for i, part := range strings.Split(meta, ";") {
		part = strings.TrimSpace(part)
		if i == 0 && part != "" {
			mime = part
		}
		if strings.EqualFold(part, "base64") {
			isBase64 = true
		}
	}
	var b []byte
	var err error
	if isBase64 {
		b, err = base64.StdEncoding.DecodeString(data)
		if err != nil {
			b, err = base64.RawStdEncoding.DecodeString(data)
		}
	} else {
		unescaped, e := url.PathUnescape(data)
		if e != nil {
			unescaped = data
		}
		b = []byte(unescaped)
	}
	if err != nil {
		return nil, fmt.Errorf("goimg: decode data URL: %w", err)
	}
	if len(b) > maxDownloadBytes {
		return nil, fmt.Errorf("goimg: data URL too large")
	}
	return writeTempSource(b, mime, "")
}

func resolveRemote(ref string) (*Resolved, error) {
	ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
	defer cancel()

	b, mime, finalURL, err := fetchBytes(ctx, ref)
	if err != nil {
		return nil, err
	}

	// If it's clearly an image/video by content-type, URL, or magic bytes, use it directly.
	if isLikelyImageMime(mime) || isLikelyVideoRef(finalURL, mime) || looksLikeImageBytes(b) {
		return writeTempSource(b, mime, finalURL)
	}

	// If HTML/JS/text, try to extract a redirect target or an image URL.
	if looksLikeHTML(mime, b) || mime == "" || strings.Contains(strings.ToLower(mime), "text/") || strings.Contains(strings.ToLower(mime), "javascript") || strings.Contains(strings.ToLower(mime), "json") {
		if next := extractRedirectURL(b, ref, finalURL); next != "" && next != ref && next != finalURL {
			if src, err2 := resolveRemote(next); err2 == nil {
				return src, nil
			}
		}
		if imgURL := extractImageURL(b, finalURL); imgURL != "" {
			b2, mime2, final2, err2 := fetchBytes(ctx, imgURL)
			if err2 == nil {
				if isLikelyImageMime(mime2) || isLikelyVideoRef(final2, mime2) || looksLikeImageBytes(b2) {
					return writeTempSource(b2, mime2, final2)
				}
			}
		}
		if looksLikeImageBytes(b) {
			return writeTempSource(b, mime, finalURL)
		}
		return nil, fmt.Errorf("goimg: %q did not resolve to an image; found HTML/JS page with no extractable image", ref)
	}

	if looksLikeImageBytes(b) {
		return writeTempSource(b, mime, finalURL)
	}

	return nil, fmt.Errorf("goimg: unsupported remote content type %q for %s", mime, ref)
}

func fetchBytes(ctx context.Context, ref string) ([]byte, string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ref, nil)
	if err != nil {
		return nil, "", "", err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "image/*,video/*,text/html,application/xhtml+xml,application/json;q=0.9,*/*;q=0.8")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, "", "", fmt.Errorf("goimg: fetch %q: %w", ref, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", "", fmt.Errorf("goimg: fetch %q: status %s", ref, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxDownloadBytes+1))
	if err != nil {
		return nil, "", "", fmt.Errorf("goimg: read %q: %w", ref, err)
	}
	if len(b) > maxDownloadBytes {
		return nil, "", "", fmt.Errorf("goimg: %q exceeds %d bytes", ref, maxDownloadBytes)
	}
	mime := resp.Header.Get("Content-Type")
	finalURL := resp.Request.URL.String()
	return b, mime, finalURL, nil
}

func writeTempSource(b []byte, mime, srcURL string) (*Resolved, error) {
	ext := extFromMimeOrURL(mime, srcURL, b)
	f, err := os.CreateTemp("", "goimg-src-*"+ext)
	if err != nil {
		return nil, err
	}
	name := f.Name()
	if _, err := f.Write(b); err != nil {
		f.Close()
		os.Remove(name)
		return nil, err
	}
	if err := f.Close(); err != nil {
		os.Remove(name)
		return nil, err
	}
	kind := Image
	if isLikelyVideoRef(name, mime) && !isLikelyImageMime(mime) {
		kind = Video
	}
	if strings.EqualFold(strings.TrimSpace(strings.Split(mime, ";")[0]), "image/gif") || strings.EqualFold(ext, ".gif") {
		kind = Video
	}
	if !isLikelyVideoRef(name, mime) && looksLikeImageBytes(b) {
		kind = Image
	}
	return &Resolved{Kind: kind, Path: name, cleanup: func() { os.Remove(name) }}, nil
}

func extFromMimeOrURL(mime, srcURL string, b []byte) string {
	if ext := strings.ToLower(filepath.Ext(pathFromRef(srcURL))); ext != "" && len(ext) <= 5 {
		return ext
	}
	switch strings.ToLower(strings.TrimSpace(strings.Split(mime, ";")[0])) {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "image/bmp":
		return ".bmp"
	case "image/tiff":
		return ".tiff"
	case "video/mp4":
		return ".mp4"
	case "video/webm":
		return ".webm"
	}
	if looksLikeImageBytes(b) {
		if bytes.HasPrefix(b, []byte{0xff, 0xd8, 0xff}) {
			return ".jpg"
		}
		if bytes.HasPrefix(b, []byte{0x89, 'P', 'N', 'G'}) {
			return ".png"
		}
		if bytes.HasPrefix(b, []byte("GIF8")) {
			return ".gif"
		}
		if len(b) > 12 && bytes.Equal(b[:4], []byte("RIFF")) && bytes.Equal(b[8:12], []byte("WEBP")) {
			return ".webp"
		}
	}
	return ".img"
}

func isLikelyImageMime(mime string) bool {
	mime = strings.ToLower(strings.TrimSpace(strings.Split(mime, ";")[0]))
	return strings.HasPrefix(mime, "image/") && mime != "image/gif" && mime != "image/svg+xml"
}

func looksLikeHTML(mime string, b []byte) bool {
	mime = strings.ToLower(strings.TrimSpace(strings.Split(mime, ";")[0]))
	if strings.Contains(mime, "html") || strings.Contains(mime, "xhtml") {
		return true
	}
	s := strings.ToLower(string(bytes.TrimSpace(prefixBytes(b, 512))))
	return strings.HasPrefix(s, "<!doctype html") || strings.HasPrefix(s, "<html") || strings.Contains(s, "<head") || strings.Contains(s, "<meta")
}

func looksLikeImageBytes(b []byte) bool {
	if len(b) < 4 {
		return false
	}
	if bytes.HasPrefix(b, []byte{0xff, 0xd8, 0xff}) {
		return true
	}
	if bytes.HasPrefix(b, []byte{0x89, 'P', 'N', 'G'}) {
		return true
	}
	if bytes.HasPrefix(b, []byte("GIF8")) {
		return true
	}
	if len(b) > 12 && bytes.Equal(b[:4], []byte("RIFF")) && bytes.Equal(b[8:12], []byte("WEBP")) {
		return true
	}
	if bytes.HasPrefix(b, []byte("BM")) {
		return true
	}
	if bytes.HasPrefix(b, []byte("II*\x00")) || bytes.HasPrefix(b, []byte("MM\x00*")) {
		return true
	}
	return false
}

func prefixBytes(b []byte, n int) []byte {
	if len(b) < n {
		return b
	}
	return b[:n]
}

var (
	metaImageRe    = regexp.MustCompile(`(?is)<meta[^>]+(?:property|name)\s*=\s*["'](?:og:image(?::url)?|twitter:image(?::src)?|image)["'][^>]+content\s*=\s*["']([^"']+)["']`)
	metaImageRe2   = regexp.MustCompile(`(?is)<meta[^>]+content\s*=\s*["']([^"']+)["'][^>]+(?:property|name)\s*=\s*["'](?:og:image(?::url)?|twitter:image(?::src)?|image)["']`)
	linkImageRe    = regexp.MustCompile(`(?is)<link[^>]+rel\s*=\s*["'](?:image_src|thumbnail)["'][^>]+href\s*=\s*["']([^"']+)["']`)
	linkImageRe2   = regexp.MustCompile(`(?is)<link[^>]+href\s*=\s*["']([^"']+)["'][^>]+rel\s*=\s*["'](?:image_src|thumbnail)["']`)
	imgSrcRe       = regexp.MustCompile(`(?is)<img[^>]+(?:src|data-src|data-original)\s*=\s*["']([^"']+)["']`)
	jsonImageRe    = regexp.MustCompile(`(?is)"(?:image|contentUrl|thumbnailUrl|url)"\s*:\s*"([^"]+\.(?:jpg|jpeg|png|webp|gif|bmp|tiff)(?:\?[^"]*)?)"`)
	absURLRe       = regexp.MustCompile(`https?://[^\s"'<>]+\.(?:jpg|jpeg|png|webp|gif|bmp|tiff)(?:\?[^\s"'<>]*)?`)
	metaRefreshRe  = regexp.MustCompile(`(?is)<meta[^>]+http-equiv\s*=\s*["']refresh["'][^>]+content\s*=\s*["'][^"']*url=([^"'>]+)["']`)
	metaRefreshRe2 = regexp.MustCompile(`(?is)<meta[^>]+content\s*=\s*["'][^"']*url=([^"'>]+)["'][^>]+http-equiv\s*=\s*["']refresh["']`)
	jsLocationRe   = regexp.MustCompile(`(?is)(?:location\.href|location\.replace|window\.location)\s*(?:=|\()\s*["']([^"']+)["']`)
	anchorHrefRe   = regexp.MustCompile(`(?is)<a[^>]+href\s*=\s*["']([^"']+)["'][^>]*>`)
)

func extractRedirectURL(b []byte, originalRef, baseURL string) string {
	// Google redirect: /url?...&url=<target>
	if u, err := url.Parse(originalRef); err == nil {
		if q := u.Query().Get("url"); q != "" {
			if cleaned := cleanExtractedURL(q, originalRef); cleaned != "" {
				return cleaned
			}
		}
		if q := u.Query().Get("q"); q != "" && (strings.Contains(u.Host, "google.") || strings.Contains(originalRef, "google.")) {
			if cleaned := cleanExtractedURL(q, originalRef); cleaned != "" && !strings.Contains(cleaned, "google.") {
				return cleaned
			}
		}
	}
	s := string(b)
	for _, re := range []*regexp.Regexp{metaRefreshRe, metaRefreshRe2, jsLocationRe} {
		if m := re.FindStringSubmatch(s); len(m) > 1 {
			if cleaned := cleanExtractedURL(m[1], baseURL); cleaned != "" {
				return cleaned
			}
		}
	}
	// Redirect Notice style: pick obvious external link
	for _, m := range anchorHrefRe.FindAllStringSubmatch(s, -1) {
		if len(m) < 2 {
			continue
		}
		cleaned := cleanExtractedURL(m[1], baseURL)
		if cleaned == "" {
			continue
		}
		if strings.Contains(cleaned, "google.") && strings.Contains(cleaned, "/url?") {
			continue
		}
		if strings.Contains(cleaned, "springtimeofyouth.fandom.com") || looksLikeImageDest(cleaned) || !strings.Contains(cleaned, "google.") {
			// prefer non-google external links on redirect pages
			if base, err := url.Parse(baseURL); err == nil {
				if c, err2 := url.Parse(cleaned); err2 == nil && c.Host != "" && c.Host != base.Host {
					return cleaned
				}
			}
		}
	}
	return ""
}

func looksLikeImageDest(u string) bool {
	lu := strings.ToLower(u)
	for _, ext := range []string{".jpg", ".jpeg", ".png", ".webp", ".gif", ".bmp", ".tiff"} {
		if strings.Contains(lu, ext) {
			return true
		}
	}
	return false
}

func extractImageURL(b []byte, baseURL string) string {
	s := string(b)
	candidateGroups := [][][]string{
		metaImageRe.FindAllStringSubmatch(s, -1),
		metaImageRe2.FindAllStringSubmatch(s, -1),
		linkImageRe.FindAllStringSubmatch(s, -1),
		linkImageRe2.FindAllStringSubmatch(s, -1),
		jsonImageRe.FindAllStringSubmatch(s, -1),
		imgSrcRe.FindAllStringSubmatch(s, -1),
	}
	seen := map[string]struct{}{}
	for _, group := range candidateGroups {
		for _, m := range group {
			if len(m) < 2 {
				continue
			}
			u := cleanExtractedURL(m[1], baseURL)
			if u == "" {
				continue
			}
			if _, ok := seen[u]; ok {
				continue
			}
			seen[u] = struct{}{}
			if isLikelyBadImageURL(u) {
				continue
			}
			return u
		}
	}
	// fallback: any absolute image URL in scripts/text
	for _, m := range absURLRe.FindAllStringSubmatch(s, -1) {
		if len(m) < 1 {
			continue
		}
		u := cleanExtractedURL(m[0], baseURL)
		if u == "" || isLikelyBadImageURL(u) {
			continue
		}
		return u
	}
	return ""
}

func cleanExtractedURL(raw, baseURL string) string {
	raw = strings.TrimSpace(htmlUnescape(raw))
	if raw == "" || strings.HasPrefix(strings.ToLower(raw), "data:") {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if u.IsAbs() {
		if u.Scheme != "http" && u.Scheme != "https" {
			return ""
		}
		return u.String()
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	return base.ResolveReference(u).String()
}

func isLikelyBadImageURL(u string) bool {
	lu := strings.ToLower(u)
	for _, bad := range []string{"favicon", "sprite", "logo", "icon", "avatar", "pixel", "tracking", "analytics"} {
		if strings.Contains(lu, bad) {
			// don't reject og:image/logo-less cases too aggressively; only obvious tiny assets
			if strings.Contains(lu, "1x1") || strings.Contains(lu, "pixel") || strings.Contains(lu, "favicon") || strings.Contains(lu, "sprite") {
				return true
			}
		}
	}
	return false
}

func htmlUnescape(s string) string {
	r := strings.NewReplacer(
		"&amp;", "&",
		"&quot;", "\"",
		"&#39;", "'",
		"&lt;", "<",
		"&gt;", ">",
	)
	return r.Replace(s)
}
