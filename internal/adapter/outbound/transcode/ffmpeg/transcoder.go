package ffmpeg

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"commissary/internal/application/port"
	"commissary/internal/domain/video"
)

type Options struct {
	FFmpegPath   string
	FFprobePath  string
	WorkDir      string
	Ladder       []Rung
	SegmentSecs  int
	ThumbnailPos float64
}

type Transcoder struct {
	blobs port.BlobStore
	opts  Options
}

func New(blobs port.BlobStore, opts Options) *Transcoder {
	if opts.FFmpegPath == "" {
		opts.FFmpegPath = "ffmpeg"
	}
	if opts.FFprobePath == "" {
		opts.FFprobePath = "ffprobe"
	}
	if len(opts.Ladder) == 0 {
		opts.Ladder = DefaultLadder
	}
	if opts.SegmentSecs <= 0 {
		opts.SegmentSecs = 6
	}
	if opts.ThumbnailPos <= 0 {
		opts.ThumbnailPos = 0.1
	}
	return &Transcoder{blobs: blobs, opts: opts}
}

var _ port.Transcoder = (*Transcoder)(nil)

func (t *Transcoder) Available() bool {
	if _, err := exec.LookPath(t.opts.FFmpegPath); err != nil {
		return false
	}
	if _, err := exec.LookPath(t.opts.FFprobePath); err != nil {
		return false
	}
	return true
}

func (t *Transcoder) Transcode(ctx context.Context, req port.TranscodeRequest) (port.TranscodeResult, error) {
	if t.opts.WorkDir != "" {
		if err := os.MkdirAll(t.opts.WorkDir, 0o755); err != nil {
			return port.TranscodeResult{}, err
		}
	}
	work, err := os.MkdirTemp(t.opts.WorkDir, "commissary-transcode-")
	if err != nil {
		return port.TranscodeResult{}, err
	}
	defer os.RemoveAll(work)

	source := filepath.Join(work, "source")
	if err := t.download(ctx, req.Source, source); err != nil {
		return port.TranscodeResult{}, fmt.Errorf("download source: %w", err)
	}

	probe, err := t.probe(ctx, source)
	if err != nil {
		return port.TranscodeResult{}, fmt.Errorf("probe: %w", err)
	}

	rungs := SelectRungs(t.opts.Ladder, probe.Height)
	outDir := filepath.Join(work, "hls")
	for _, r := range rungs {
		if err := os.MkdirAll(filepath.Join(outDir, r.Name), 0o755); err != nil {
			return port.TranscodeResult{}, err
		}
	}

	if err := t.run(ctx, t.opts.FFmpegPath, buildArgs(source, outDir, rungs, probe, t.opts.SegmentSecs)); err != nil {
		return port.TranscodeResult{}, fmt.Errorf("ffmpeg: %w", err)
	}

	prefix := video.HLSPrefix(req.VideoID)
	if err := t.upload(ctx, outDir, prefix); err != nil {
		return port.TranscodeResult{}, fmt.Errorf("upload renditions: %w", err)
	}

	result := port.TranscodeResult{
		DurationSeconds: probe.Duration,
		MasterPlaylist:  video.StorageKey(string(prefix) + "/master.m3u8"),
	}
	for _, r := range rungs {
		result.Renditions = append(result.Renditions, video.Rendition{
			Name:        r.Name,
			Width:       scaledWidth(probe, r.Height),
			Height:      r.Height,
			Bandwidth:   (r.VideoKbps + r.AudioKbps) * 1000,
			Codecs:      "avc1.4d401f,mp4a.40.2",
			PlaylistKey: video.StorageKey(string(prefix) + "/" + r.Name + "/index.m3u8"),
		})
	}

	if req.NeedThumbnail {
		key, mime, err := t.thumbnail(ctx, work, source, probe, req.VideoID)
		if err != nil {
			slog.Warn("thumbnail extraction failed", "video", req.VideoID, "err", err)
		} else {
			result.ThumbnailKey = key
			result.ThumbnailMIME = mime
		}
	}
	return result, nil
}

func (t *Transcoder) download(ctx context.Context, key video.StorageKey, dest string) error {
	src, err := t.blobs.Get(ctx, key)
	if err != nil {
		return err
	}
	defer src.Close()

	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := io.Copy(f, src); err != nil {
		return err
	}
	return f.Sync()
}

func (t *Transcoder) upload(ctx context.Context, dir string, prefix video.StorageKey) error {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return err
		}
		key := video.StorageKey(string(prefix) + "/" + filepath.ToSlash(rel))
		_, err = t.blobs.Put(ctx, key, f, info.Size())
		return err
	})
}

func (t *Transcoder) thumbnail(ctx context.Context, work, source string, probe probeResult, id video.ID) (video.StorageKey, string, error) {
	at := probe.Duration * t.opts.ThumbnailPos
	if at <= 0 || probe.Duration <= 0 {
		at = 0
	}
	out := filepath.Join(work, "thumbnail.jpg")
	args := []string{
		"-y", "-ss", strconv.FormatFloat(at, 'f', 3, 64),
		"-i", source, "-frames:v", "1", "-q:v", "3",
		"-vf", "scale=w=-2:h=720:force_original_aspect_ratio=decrease",
		out,
	}
	if err := t.run(ctx, t.opts.FFmpegPath, args); err != nil {
		return "", "", err
	}

	f, err := os.Open(out)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", "", err
	}
	key := video.ThumbnailKey(id)
	if _, err := t.blobs.Put(ctx, key, f, info.Size()); err != nil {
		return "", "", err
	}
	return key, "image/jpeg", nil
}

func (t *Transcoder) run(ctx context.Context, bin string, args []string) error {
	cmd := exec.CommandContext(ctx, bin, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w: %s", err, lastLines(stderr.String(), 10))
	}
	return nil
}

type probeResult struct {
	Duration float64
	Width    int
	Height   int
	HasAudio bool
}

func (t *Transcoder) probe(ctx context.Context, source string) (probeResult, error) {
	cmd := exec.CommandContext(ctx, t.opts.FFprobePath,
		"-v", "error", "-print_format", "json", "-show_format", "-show_streams", source)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return probeResult{}, fmt.Errorf("%w: %s", err, lastLines(stderr.String(), 10))
	}

	var raw struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
		Streams []struct {
			CodecType string `json:"codec_type"`
			Width     int    `json:"width"`
			Height    int    `json:"height"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &raw); err != nil {
		return probeResult{}, err
	}

	var out probeResult
	out.Duration, _ = strconv.ParseFloat(raw.Format.Duration, 64)
	for _, s := range raw.Streams {
		switch s.CodecType {
		case "video":
			if s.Height > out.Height {
				out.Width, out.Height = s.Width, s.Height
			}
		case "audio":
			out.HasAudio = true
		}
	}
	if out.Height == 0 {
		return probeResult{}, errors.New("no video stream")
	}
	return out, nil
}

func buildArgs(source, outDir string, rungs []Rung, probe probeResult, segmentSecs int) []string {
	args := []string{"-y", "-i", source}

	var splits, scales []string
	for i := range rungs {
		splits = append(splits, fmt.Sprintf("[v%d]", i))
		scales = append(scales, fmt.Sprintf("[v%d]scale=w=-2:h=%d[v%dout]", i, rungs[i].Height, i))
	}
	filter := fmt.Sprintf("[0:v]split=%d%s;%s", len(rungs), strings.Join(splits, ""), strings.Join(scales, ";"))
	args = append(args, "-filter_complex", filter)

	for i, r := range rungs {
		args = append(args,
			"-map", fmt.Sprintf("[v%dout]", i),
			fmt.Sprintf("-c:v:%d", i), "libx264",
			fmt.Sprintf("-b:v:%d", i), fmt.Sprintf("%dk", r.VideoKbps),
			fmt.Sprintf("-maxrate:v:%d", i), fmt.Sprintf("%dk", r.VideoKbps*107/100),
			fmt.Sprintf("-bufsize:v:%d", i), fmt.Sprintf("%dk", r.VideoKbps*150/100),
			fmt.Sprintf("-preset:v:%d", i), "veryfast",
			fmt.Sprintf("-profile:v:%d", i), "main",
		)
	}

	var streamMap []string
	if probe.HasAudio {
		for i, r := range rungs {
			args = append(args,
				"-map", "a:0",
				fmt.Sprintf("-c:a:%d", i), "aac",
				fmt.Sprintf("-b:a:%d", i), fmt.Sprintf("%dk", r.AudioKbps),
				fmt.Sprintf("-ac:a:%d", i), "2",
			)
			streamMap = append(streamMap, fmt.Sprintf("v:%d,a:%d,name:%s", i, i, r.Name))
		}
	} else {
		for i, r := range rungs {
			streamMap = append(streamMap, fmt.Sprintf("v:%d,name:%s", i, r.Name))
		}
	}

	args = append(args,
		"-g", strconv.Itoa(segmentSecs*30),
		"-keyint_min", strconv.Itoa(segmentSecs*30),
		"-sc_threshold", "0",
		"-f", "hls",
		"-hls_time", strconv.Itoa(segmentSecs),
		"-hls_playlist_type", "vod",
		"-hls_flags", "independent_segments",
		"-hls_segment_filename", filepath.Join(outDir, "%v", "seg%04d.ts"),
		"-master_pl_name", "master.m3u8",
		"-var_stream_map", strings.Join(streamMap, " "),
		filepath.Join(outDir, "%v", "index.m3u8"),
	)
	return args
}

func scaledWidth(probe probeResult, height int) int {
	if probe.Height == 0 {
		return 0
	}
	w := probe.Width * height / probe.Height
	if w%2 != 0 {
		w++
	}
	return w
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}
