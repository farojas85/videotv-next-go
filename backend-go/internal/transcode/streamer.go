package transcode

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
)

var ErrBusy = errors.New("servidor ocupado transcodificando otros streams; intenta en unos segundos")

type Streamer struct {
	FFmpegPath    string
	ThreadsPerJob int
	sem           chan struct{}
}

func NewStreamer(ffmpegPath string, maxConcurrent, threadsPerJob int) *Streamer {
	if strings.TrimSpace(ffmpegPath) == "" {
		ffmpegPath = "ffmpeg"
	}
	if maxConcurrent <= 0 {
		maxConcurrent = 2
	}
	if threadsPerJob <= 0 {
		threadsPerJob = 2
	}
	return &Streamer{
		FFmpegPath:    ffmpegPath,
		ThreadsPerJob: threadsPerJob,
		sem:           make(chan struct{}, maxConcurrent),
	}
}

func (s *Streamer) BuildFFmpegArgs(sourceURL string, startSeconds float64, mode string, videoCopy, audioCopy bool) []string {
	args := []string{
		"-hide_banner",
		"-loglevel", "error",
		"-reconnect", "1",
		"-reconnect_streamed", "1",
		"-reconnect_delay_max", "5",
	}

	if startSeconds > 0 {
		args = append(args, "-ss", strconv.FormatFloat(startSeconds, 'f', 2, 64))
	}

	args = append(args,
		"-i", sourceURL,
		"-map", "0:v:0",
		"-map", "0:a:0?",
	)

	if mode == "remux" && videoCopy {
		args = append(args, "-c:v", "copy")
	} else {
		args = append(args,
			"-c:v", "libx264",
			"-preset", "veryfast",
			"-crf", "23",
			"-pix_fmt", "yuv420p",
			"-profile:v", "high",
			"-level:v", "4.1",
			"-vf", "scale='min(1920,iw)':-2",
			"-g", "48",
			"-keyint_min", "48",
			"-threads", strconv.Itoa(s.ThreadsPerJob),
		)
	}

	if mode == "remux" && audioCopy {
		args = append(args, "-c:a", "copy")
	} else {
		args = append(args,
			"-c:a", "aac",
			"-b:a", "192k",
			"-ac", "2",
			"-ar", "48000",
		)
	}

	args = append(args,
		"-movflags", "frag_keyframe+empty_moov+default_base_moof+faststart",
		"-f", "mp4",
		"pipe:1",
	)
	return args
}

// Stream runs FFmpeg against the presigned R2 URL and pipes a live fragmented MP4 stream
// directly to the HTTP response without writing any temporary files to disk.
func (s *Streamer) Stream(ctx context.Context, w http.ResponseWriter, sourceURL string, startSeconds float64, mode string, videoCopy, audioCopy bool) error {
	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	default:
		return ErrBusy
	}

	args := s.BuildFFmpegArgs(sourceURL, startSeconds, mode, videoCopy, audioCopy)
	cmd := exec.CommandContext(ctx, s.FFmpegPath, args...)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("ffmpeg stdout pipe: %w", err)
	}
	var stderrBuf strings.Builder
	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("ffmpeg start: %w", err)
	}

	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	flusher, canFlush := w.(http.Flusher)
	buf := make([]byte, 32*1024)
	for {
		n, readErr := stdout.Read(buf)
		if n > 0 {
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				return nil // client disconnected
			}
			if canFlush {
				flusher.Flush()
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) && ctx.Err() == nil {
				log.Printf("transcode read error: %v", readErr)
			}
			break
		}
	}

	if err := cmd.Wait(); err != nil && ctx.Err() == nil {
		if msg := strings.TrimSpace(stderrBuf.String()); msg != "" {
			log.Printf("ffmpeg exited with error: %v (%s)", err, msg)
		}
	}
	return nil
}
