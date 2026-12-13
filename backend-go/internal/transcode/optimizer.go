package transcode

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Background "optimize on upload": produces a universally playable copy of every uploaded
// video in R2 (H.264 + AAC stereo, MP4 with +faststart) and WebVTT versions of its subtitles,
// so most clients can Direct Play from R2 and the VPS rarely has to transcode live.

type ObjectStore interface {
	PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error)
	PutObject(ctx context.Context, key, contentType string, body io.Reader) error
}

type EmbeddedSubtitle struct {
	Index    int    // 0-based subtitle stream order (0:s:N)
	Language string // ISO code if known
	Codec    string
}

type OptimizeJob struct {
	ItemID            string
	SourceKey         string
	VideoCodec        string
	ExternalSubtitles []string // R2 keys (.srt/.ass/.vtt)
	EmbeddedSubtitles []EmbeddedSubtitle
}

type OptimizeResult struct {
	ItemID       string
	SourceKey    string
	OptimizedKey string
	VideoCopied  bool
	VTTKeys      []string
}

type Optimizer struct {
	FFmpegPath string
	WorkDir    string
	Threads    int
	Store      ObjectStore
	// OnDone persists the result (e.g. metadata.OptimizedKey in PostgreSQL).
	OnDone func(ctx context.Context, res OptimizeResult) error

	queue   chan OptimizeJob
	workers int

	mu      sync.Mutex
	pending map[string]bool
}

func NewOptimizer(ffmpegPath, workDir string, workers, threads int, store ObjectStore) *Optimizer {
	if strings.TrimSpace(ffmpegPath) == "" {
		ffmpegPath = "ffmpeg"
	}
	if workers <= 0 {
		workers = 1
	}
	if threads <= 0 {
		threads = 2
	}
	if strings.TrimSpace(workDir) == "" {
		workDir = filepath.Join(os.TempDir(), "videotv-optimize")
	}
	return &Optimizer{
		FFmpegPath: ffmpegPath,
		WorkDir:    workDir,
		Threads:    threads,
		Store:      store,
		queue:      make(chan OptimizeJob, 256),
		workers:    workers,
		pending:    make(map[string]bool),
	}
}

// OptimizedKeyFor maps "movies/Foo (2020)/Foo.mkv" => "optimized/movies/Foo (2020)/Foo.mp4".
func OptimizedKeyFor(sourceKey string) string {
	k := strings.TrimPrefix(sourceKey, "/")
	return "optimized/" + strings.TrimSuffix(k, path.Ext(k)) + ".mp4"
}

// IsOptimizedKey reports whether the key is already an optimized output (never re-optimize it).
func IsOptimizedKey(key string) bool {
	return strings.HasPrefix(strings.TrimPrefix(key, "/"), "optimized/")
}

// Enqueue schedules a job; duplicates already queued/running are ignored. Never blocks.
func (o *Optimizer) Enqueue(job OptimizeJob) bool {
	if o == nil || strings.TrimSpace(job.SourceKey) == "" || IsOptimizedKey(job.SourceKey) {
		return false
	}
	o.mu.Lock()
	if o.pending[job.SourceKey] {
		o.mu.Unlock()
		return false
	}
	o.pending[job.SourceKey] = true
	o.mu.Unlock()
	select {
	case o.queue <- job:
		return true
	default:
		o.mu.Lock()
		delete(o.pending, job.SourceKey)
		o.mu.Unlock()
		log.Printf("optimizer queue full; skipping %s", job.SourceKey)
		return false
	}
}

func (o *Optimizer) Run(ctx context.Context) {
	_ = os.MkdirAll(o.WorkDir, 0o755)
	var wg sync.WaitGroup
	for i := 0; i < o.workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case job := <-o.queue:
					o.process(ctx, job)
				}
			}
		}()
	}
	wg.Wait()
}

func (o *Optimizer) process(ctx context.Context, job OptimizeJob) {
	defer func() {
		o.mu.Lock()
		delete(o.pending, job.SourceKey)
		o.mu.Unlock()
	}()
	start := time.Now()
	res, err := o.optimize(ctx, job)
	if err != nil {
		log.Printf("optimizer: %s failed: %v", job.SourceKey, err)
		return
	}
	if o.OnDone != nil {
		if err := o.OnDone(ctx, res); err != nil {
			log.Printf("optimizer: %s persist failed: %v", job.SourceKey, err)
			return
		}
	}
	log.Printf("optimizer: %s => %s (video copy=%t, %d vtt) in %s", job.SourceKey, res.OptimizedKey, res.VideoCopied, len(res.VTTKeys), time.Since(start).Round(time.Second))
}

// BuildOptimizeArgs returns ffmpeg flags for the universal MP4: H.264 (copied when the source
// is already H.264) + every audio track as AAC stereo, with the moov atom moved to the front.
func (o *Optimizer) BuildOptimizeArgs(srcURL, outPath, videoCodec string) (args []string, videoCopy bool) {
	videoCopy = NormalizeCodec(videoCodec) == "h264"
	args = []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-reconnect", "1", "-reconnect_streamed", "1", "-reconnect_delay_max", "10",
		"-fflags", "+genpts+discardcorrupt",
		"-i", srcURL,
		"-map", "0:v:0", "-map", "0:a?",
		"-sn", "-dn",
	}
	if videoCopy {
		args = append(args, "-c:v", "copy")
	} else {
		args = append(args,
			"-c:v", "libx264", "-preset", "faster", "-crf", "22",
			"-pix_fmt", "yuv420p", "-profile:v", "high", "-level:v", "4.1",
			"-vf", "scale='trunc(iw/2)*2':-2",
			"-threads", strconv.Itoa(o.Threads),
		)
	}
	args = append(args,
		"-c:a", "aac", "-b:a", "160k", "-ac", "2", "-ar", "48000",
		"-movflags", "+faststart",
		"-f", "mp4", outPath,
	)
	return args, videoCopy
}

func (o *Optimizer) optimize(ctx context.Context, job OptimizeJob) (OptimizeResult, error) {
	res := OptimizeResult{ItemID: job.ItemID, SourceKey: job.SourceKey, OptimizedKey: OptimizedKeyFor(job.SourceKey)}
	if o.Store == nil {
		return res, errors.New("object store not configured")
	}
	work, err := os.MkdirTemp(o.WorkDir, "job-")
	if err != nil {
		return res, err
	}
	defer os.RemoveAll(work)

	jobCtx, cancel := context.WithTimeout(ctx, 12*time.Hour)
	defer cancel()

	srcURL, err := o.Store.PresignGet(jobCtx, job.SourceKey, 12*time.Hour)
	if err != nil {
		return res, fmt.Errorf("presign source: %w", err)
	}

	// 1) Subtitles => WebVTT (cheap, done first so they are available even if video fails).
	for _, subKey := range job.ExternalSubtitles {
		ext := strings.ToLower(path.Ext(subKey))
		if ext == ".vtt" || ext == "" {
			continue
		}
		vttKey := strings.TrimSuffix(subKey, path.Ext(subKey)) + ".vtt"
		subURL, err := o.Store.PresignGet(jobCtx, subKey, time.Hour)
		if err != nil {
			continue
		}
		if err := o.convertSubtitle(jobCtx, subURL, "", filepath.Join(work, "ext.vtt"), vttKey); err != nil {
			log.Printf("optimizer: subtitle %s: %v", subKey, err)
			continue
		}
		res.VTTKeys = append(res.VTTKeys, vttKey)
	}
	base := strings.TrimSuffix(res.OptimizedKey, ".mp4")
	for _, s := range job.EmbeddedSubtitles {
		if isImageSubtitle(s.Codec) {
			continue // PGS/VobSub cannot be converted to text
		}
		lang := strings.ToLower(strings.TrimSpace(s.Language))
		if lang == "" {
			lang = "und"
		}
		vttKey := fmt.Sprintf("%s.s%d.%s.vtt", base, s.Index, lang)
		if err := o.convertSubtitle(jobCtx, srcURL, fmt.Sprintf("0:s:%d", s.Index), filepath.Join(work, fmt.Sprintf("emb%d.vtt", s.Index)), vttKey); err != nil {
			log.Printf("optimizer: embedded subtitle %d of %s: %v", s.Index, job.SourceKey, err)
			continue
		}
		res.VTTKeys = append(res.VTTKeys, vttKey)
	}

	// 2) Universal MP4.
	outPath := filepath.Join(work, "out.mp4")
	args, videoCopy := o.BuildOptimizeArgs(srcURL, outPath, job.VideoCodec)
	res.VideoCopied = videoCopy
	if err := o.runFFmpeg(jobCtx, args); err != nil {
		return res, err
	}
	f, err := os.Open(outPath)
	if err != nil {
		return res, err
	}
	defer f.Close()
	if err := o.Store.PutObject(jobCtx, res.OptimizedKey, "video/mp4", f); err != nil {
		return res, fmt.Errorf("upload optimized: %w", err)
	}
	return res, nil
}

func (o *Optimizer) convertSubtitle(ctx context.Context, inURL, mapSpec, outPath, destKey string) error {
	args := []string{"-hide_banner", "-loglevel", "error", "-y", "-i", inURL}
	if mapSpec != "" {
		args = append(args, "-map", mapSpec)
	}
	args = append(args, "-c:s", "webvtt", "-f", "webvtt", outPath)
	if err := o.runFFmpeg(ctx, args); err != nil {
		return err
	}
	f, err := os.Open(outPath)
	if err != nil {
		return err
	}
	defer f.Close()
	return o.Store.PutObject(ctx, destKey, "text/vtt", f)
}

func (o *Optimizer) runFFmpeg(ctx context.Context, args []string) error {
	cmd := exec.CommandContext(ctx, o.FFmpegPath, args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 500 {
			msg = msg[len(msg)-500:]
		}
		return fmt.Errorf("ffmpeg: %w (%s)", err, msg)
	}
	return nil
}

func isImageSubtitle(codec string) bool {
	switch strings.ToLower(strings.TrimSpace(codec)) {
	case "hdmv_pgs_subtitle", "pgssub", "pgs", "dvd_subtitle", "dvdsub", "vobsub", "dvb_subtitle", "dvbsub", "xsub":
		return true
	}
	return false
}
