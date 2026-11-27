package goimg

import (
	"errors"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// playVideo extracts frames with ffmpeg and plays them back at fps.
func playVideo(path string, p *Player, fps float64) error {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return errors.New("goimg: ffmpeg not found in PATH; video playback requires ffmpeg")
	}

	tmpDir, err := os.MkdirTemp("", "goimg-frames-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	framePattern := filepath.Join(tmpDir, "frame_%04d.png")
	fpsFilter := fmt.Sprintf("fps=%.4f,scale=1280:-1:flags=fast_bilinear", fps)

	cmd := exec.Command("ffmpeg",
		"-i", path,
		"-vf", fpsFilter,
		"-q:v", "2",
		"-pix_fmt", "rgb24",
		"-f", "image2",
		framePattern,
	)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("goimg: ffmpeg failed: %w", err)
	}

	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		return err
	}
	var frames []string
	for _, e := range entries {
		if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".png") {
			frames = append(frames, filepath.Join(tmpDir, e.Name()))
		}
	}
	sort.Strings(frames)

	if len(frames) == 0 {
		return errors.New("goimg: no frames extracted from video")
	}

	frameDelay := time.Duration(float64(time.Second) / fps)
	if frameDelay <= 0 {
		frameDelay = 33 * time.Millisecond
	}

	running := &atomic.Bool{}
	running.Store(true)
	if !p.cfg.NoCtrlC {
		stop, err := installCtrlC(running)
		if err == nil {
			defer stop()
		}
	}

	_, _ = p.cfg.Output.Write([]byte("\x1b[2J\x1b[H\x1b[?25l"))
	_ = p.cfg.Output.Sync()

	for _, framePath := range frames {
		if !running.Load() {
			break
		}
		start := time.Now()

		img, err := openImage(framePath)
		if err != nil {
			continue
		}
		rs := resizeToCells(img, p)

		// For halfblock/ANSI rendering, clear screen before frame to avoid artifacts.
		if p.protocol() == ProtocolHalfblock || p.protocol() == ProtocolKitty || p.protocol() == ProtocolITerm2 {
			_, _ = p.cfg.Output.Write([]byte("\x1b[H\x1b[2J"))
		} else {
			writeHome(p.cfg.Output)
		}
		if err := renderFrameByProtocol(p, rs); err != nil {
			return err
		}

		elapsed := time.Since(start)
		if elapsed < frameDelay {
			time.Sleep(frameDelay - elapsed)
		}
	}

	writeClear(p.cfg.Output)
	fmt.Fprintln(p.cfg.Output, "Video playback finished.")
	return nil
}

func detectFPS(path string) (float64, error) {
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		return 0, err
	}
	out, err := exec.Command(ffprobe,
		"-v", "error",
		"-select_streams", "v:0",
		"-show_entries", "stream=r_frame_rate",
		"-of", "default=noprint_wrappers=1:nokey=1",
		path,
	).Output()
	if err != nil {
		return 0, err
	}
	s := strings.TrimSpace(string(out))
	if s == "" {
		return 0, errors.New("empty fps")
	}
	if strings.Contains(s, "/") {
		parts := strings.SplitN(s, "/", 2)
		num, err1 := strconv.ParseFloat(parts[0], 64)
		den, err2 := strconv.ParseFloat(parts[1], 64)
		if err1 != nil || err2 != nil || den == 0 {
			return 0, fmt.Errorf("invalid frame rate %q", s)
		}
		return num / den, nil
	}
	return strconv.ParseFloat(s, 64)
}

func openImage(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	return img, err
}
