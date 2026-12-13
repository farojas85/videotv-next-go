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
	"sync"
	"time"
)

var (
	ErrBusy     = errors.New("servidor ocupado transcodificando otros streams; intenta en unos segundos")
	ErrUserBusy = errors.New("ya tienes una transcodificación activa; detén la anterior antes de iniciar otra")
)

const (
	defaultWriteTimeout = 30 * time.Second
	defaultMaxJobTime   = 4 * time.Hour
)

type Streamer struct {
	FFmpegPath    string
	ThreadsPerJob int
	MaxPerUser    int
	WriteTimeout  time.Duration
	MaxJobTime    time.Duration
	sem           chan struct{}

	userMu     sync.Mutex
	userActive map[string]int

	sessMu   sync.Mutex
	sessions map[string]*liveSession
}

type liveSession struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// StreamSessionWithAudio is like StreamForUserWithAudio but enforces a single live
// session per user+video: a new request (seek, reconnect) cancels the previous ffmpeg
// for the same key instead of failing with 503.
func (s *Streamer) StreamSessionWithAudio(ctx context.Context, w http.ResponseWriter, userID, itemID, sourceURL string, startSeconds float64, mode string, videoCopy, audioCopy bool, audioTrackOrder int) error {
	key := userID + "|" + itemID
	sessCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	me := &liveSession{cancel: cancel, done: make(chan struct{})}
	defer close(me.done)

	s.sessMu.Lock()
	prev := s.sessions[key]
	s.sessions[key] = me
	s.sessMu.Unlock()
	if prev != nil {
		prev.cancel()
		select { // wait for the old ffmpeg to die and free its slot
		case <-prev.done:
		case <-time.After(3 * time.Second):
		}
	}
	defer func() {
		s.sessMu.Lock()
		if s.sessions[key] == me {
			delete(s.sessions, key)
		}
		s.sessMu.Unlock()
	}()
	return s.StreamForUserWithAudio(sessCtx, w, userID, sourceURL, startSeconds, mode, videoCopy, audioCopy, audioTrackOrder)
}

func NewStreamer(ffmpegPath string, maxConcurrent, threadsPerJob int) *Streamer {
	return NewStreamerWithPerUser(ffmpegPath, maxConcurrent, 1, threadsPerJob)
}

func NewStreamerWithPerUser(ffmpegPath string, maxConcurrent, maxPerUser, threadsPerJob int) *Streamer {
	if strings.TrimSpace(ffmpegPath) == "" {
		ffmpegPath = "ffmpeg"
	}
	if maxConcurrent <= 0 {
		maxConcurrent = 2
	}
	if maxPerUser <= 0 {
		maxPerUser = 1
	}
	if maxPerUser > maxConcurrent {
		maxPerUser = maxConcurrent
	}
	if threadsPerJob <= 0 {
		threadsPerJob = 2
	}
	return &Streamer{
		FFmpegPath:    ffmpegPath,
		ThreadsPerJob: threadsPerJob,
		MaxPerUser:    maxPerUser,
		WriteTimeout:  defaultWriteTimeout,
		MaxJobTime:    defaultMaxJobTime,
		sem:           make(chan struct{}, maxConcurrent),
		userActive:    make(map[string]int),
		sessions:      make(map[string]*liveSession),
	}
}

func (s *Streamer) acquireSlot(userID string) (release func(), err error) {
	if userID != "" {
		s.userMu.Lock()
		if s.userActive[userID] >= s.MaxPerUser {
			s.userMu.Unlock()
			return nil, ErrUserBusy
		}
		s.userActive[userID]++
		s.userMu.Unlock()
	}

	select {
	case s.sem <- struct{}{}:
		var once sync.Once
		return func() {
			once.Do(func() {
				<-s.sem
				if userID != "" {
					s.userMu.Lock()
					if s.userActive[userID] <= 1 {
						delete(s.userActive, userID)
					} else {
						s.userActive[userID]--
					}
					s.userMu.Unlock()
				}
			})
		}, nil
	default:
		if userID != "" {
			s.userMu.Lock()
			if s.userActive[userID] <= 1 {
				delete(s.userActive, userID)
			} else {
				s.userActive[userID]--
			}
			s.userMu.Unlock()
		}
		return nil, ErrBusy
	}
}

func (s *Streamer) BuildFFmpegArgs(sourceURL string, startSeconds float64, mode string, videoCopy, audioCopy bool) []string {
	return s.BuildFFmpegArgsWithAudio(sourceURL, startSeconds, mode, videoCopy, audioCopy, 0)
}

// BuildFFmpegArgsWithAudio builds FFmpeg flags selecting the specific 0-based audio track order
// (e.g. audioTrackOrder=0 -> -map 0:a:0?, audioTrackOrder=1 -> -map 0:a:1?).
func (s *Streamer) BuildFFmpegArgsWithAudio(sourceURL string, startSeconds float64, mode string, videoCopy, audioCopy bool, audioTrackOrder int) []string {
	if audioTrackOrder < 0 {
		audioTrackOrder = 0
	}
	args := []string{
		"-hide_banner",
		"-loglevel", "error",
		"-reconnect", "1",
		"-reconnect_streamed", "1",
		"-reconnect_delay_max", "5",
		"-fflags", "+genpts+discardcorrupt",
	}

	if startSeconds > 0 {
		args = append(args, "-ss", strconv.FormatFloat(startSeconds, 'f', 2, 64))
	}

	args = append(args,
		"-i", sourceURL,
		"-map", "0:v:0",
		"-map", fmt.Sprintf("0:a:%d?", audioTrackOrder),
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
			"-vf", "scale='trunc(min(1920,iw)/2)*2':-2",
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

// Stream runs FFmpeg without per-user accounting (kept for compatibility).
func (s *Streamer) Stream(ctx context.Context, w http.ResponseWriter, sourceURL string, startSeconds float64, mode string, videoCopy, audioCopy bool) error {
	return s.StreamForUser(ctx, w, "", sourceURL, startSeconds, mode, videoCopy, audioCopy)
}

// StreamForUser runs FFmpeg against the presigned R2 URL using the default first audio track.
func (s *Streamer) StreamForUser(ctx context.Context, w http.ResponseWriter, userID, sourceURL string, startSeconds float64, mode string, videoCopy, audioCopy bool) error {
	return s.StreamForUserWithAudio(ctx, w, userID, sourceURL, startSeconds, mode, videoCopy, audioCopy, 0)
}

// StreamForUserWithAudio runs FFmpeg against the presigned R2 URL and pipes a live fragmented MP4 stream
// directly to the HTTP response for the requested 0-based audio track, with global + per-user concurrency limits,
// bounded job duration, and per-chunk write deadlines to prevent slow-reader slot starvation.
func (s *Streamer) StreamForUserWithAudio(ctx context.Context, w http.ResponseWriter, userID, sourceURL string, startSeconds float64, mode string, videoCopy, audioCopy bool, audioTrackOrder int) error {
	release, err := s.acquireSlot(userID)
	if err != nil {
		return err
	}
	defer release()

	maxDur := s.MaxJobTime
	if maxDur <= 0 {
		maxDur = defaultMaxJobTime
	}
	jobCtx, cancel := context.WithTimeout(ctx, maxDur)
	defer cancel()

	args := s.BuildFFmpegArgsWithAudio(sourceURL, startSeconds, mode, videoCopy, audioCopy, audioTrackOrder)
	cmd := exec.CommandContext(jobCtx, s.FFmpegPath, args...)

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

	rc := http.NewResponseController(w)
	writeTimeout := s.WriteTimeout
	if writeTimeout <= 0 {
		writeTimeout = defaultWriteTimeout
	}
	flusher, canFlush := w.(http.Flusher)
	buf := make([]byte, 32*1024)
	for {
		n, readErr := stdout.Read(buf)
		if n > 0 {
			_ = rc.SetWriteDeadline(time.Now().Add(writeTimeout))
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				return nil // client disconnected or slow-reader write deadline exceeded
			}
			if canFlush {
				flusher.Flush()
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) && jobCtx.Err() == nil {
				log.Printf("transcode read error: %v", readErr)
			}
			break
		}
	}

	if err := cmd.Wait(); err != nil && jobCtx.Err() == nil {
		if msg := strings.TrimSpace(stderrBuf.String()); msg != "" {
			log.Printf("ffmpeg exited with error: %v (%s)", err, msg)
		}
	}
	return nil
}
