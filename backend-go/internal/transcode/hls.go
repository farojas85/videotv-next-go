package transcode

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// HLS live transcoding with one ffmpeg per session (user+video), seek-by-restart,
// idle reaping and an on-disk segment cache shared by identical requests.

const (
	HLSSegmentSeconds   = 6
	defaultHLSIdle      = 30 * time.Second
	segmentWaitTimeout  = 30 * time.Second
	playlistWaitTimeout = 20 * time.Second
	completeMarker      = ".complete"
	ffPlaylistName      = "ff.m3u8"
	// When a requested segment is further ahead than this from ffmpeg's progress,
	// ffmpeg is restarted at the requested position instead of waiting.
	seekAheadSegments = 4
)

var ErrSegmentNotFound = errors.New("segmento no encontrado")

// ErrSessionReplaced means the same user started another rendition of this video (e.g. new audio track).
var ErrSessionReplaced = errors.New("la sesión fue reemplazada por una reproducción más reciente")

// HasSession reports whether sessionKey is currently bound to the rendition ck.
func (m *HLSManager) HasSession(sessionKey, ck string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[sessionKey]
	return ok && s.cacheKey == ck
}

// Ensure re-opens an expired session (e.g. player paused > 30 s) but refuses to steal it back
// from a newer rendition opened by the same user+video.
func (m *HLSManager) Ensure(sessionKey string, p HLSParams) (string, error) {
	ck := p.CacheKey()
	m.mu.Lock()
	if s, ok := m.sessions[sessionKey]; ok && s.cacheKey != ck {
		m.mu.Unlock()
		return "", ErrSessionReplaced
	}
	m.mu.Unlock()
	return m.Open(sessionKey, p)
}

// HLSParams fully describes an HLS rendition. Everything except SourceURL is part of the cache key.
type HLSParams struct {
	SourceKey       string // R2 key (cache identity)
	Mode            string // "remux" | "transcode"
	VideoCopy       bool
	AudioCopy       bool
	AudioTrackOrder int
	MaxHeight       int
	DurationSeconds int
	// SourceURL presigns a fresh source URL (called for every ffmpeg (re)start).
	SourceURL func(ctx context.Context) (string, error) `json:"-"`
}

func (p HLSParams) videoCopy() bool { return p.Mode == "remux" && p.VideoCopy && p.MaxHeight <= 0 }
func (p HLSParams) audioCopy() bool { return p.AudioCopy }

// synthetic => we publish a full VOD playlist up front (exact 6 s segments thanks to forced keyframes),
// so the player can seek anywhere and we restart ffmpeg at the requested segment.
// Video copy cannot guarantee segment boundaries, so it uses ffmpeg's own growing EVENT playlist instead.
func (p HLSParams) synthetic() bool { return !p.videoCopy() && p.DurationSeconds > 0 }

func (p HLSParams) CacheKey() string {
	raw := fmt.Sprintf("%s|%s|v%t|a%t|t%d|h%d|d%d", p.SourceKey, p.Mode, p.videoCopy(), p.audioCopy(), p.AudioTrackOrder, p.MaxHeight, p.DurationSeconds)
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:16])
}

type hlsJob struct {
	key    string
	dir    string
	params HLSParams

	cancel     context.CancelFunc
	release    func()
	running    bool
	run        int
	startSeg   int
	done       bool
	lastAccess time.Time
	refs       map[string]bool
}

type hlsSession struct {
	cacheKey   string
	lastAccess time.Time
}

type HLSManager struct {
	streamer      *Streamer
	BaseDir       string
	IdleTimeout   time.Duration
	CacheTTL      time.Duration
	CacheMaxBytes int64

	mu       sync.Mutex
	jobs     map[string]*hlsJob
	sessions map[string]*hlsSession
}

// NewHLSManager shares the Streamer's global concurrency semaphore so MP4 and HLS
// live jobs are capped together.
func NewHLSManager(streamer *Streamer, baseDir string, cacheTTL time.Duration, cacheMaxBytes int64) *HLSManager {
	if strings.TrimSpace(baseDir) == "" {
		baseDir = filepath.Join(os.TempDir(), "videotv-hls")
	}
	_ = os.MkdirAll(baseDir, 0o755)
	if cacheTTL <= 0 {
		cacheTTL = 24 * time.Hour
	}
	return &HLSManager{
		streamer:      streamer,
		BaseDir:       baseDir,
		IdleTimeout:   defaultHLSIdle,
		CacheTTL:      cacheTTL,
		CacheMaxBytes: cacheMaxBytes,
		jobs:          make(map[string]*hlsJob),
		sessions:      make(map[string]*hlsSession),
	}
}

// Run starts the reaper loop (kills idle ffmpeg, expires sessions and evicts cache).
func (m *HLSManager) Run(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	lastSweep := time.Time{}
	for {
		select {
		case <-ctx.Done():
			m.shutdown()
			return
		case <-t.C:
			m.reap()
			if time.Since(lastSweep) > 10*time.Minute {
				lastSweep = time.Now()
				m.sweepDisk()
			}
		}
	}
}

func SessionKey(userID, itemID string) string { return userID + "|" + itemID }

// Open binds the user+video session to the rendition, replacing (and killing, if unused)
// any previous rendition of that same session. Returns the cache key used for subsequent requests.
func (m *HLSManager) Open(sessionKey string, p HLSParams) (string, error) {
	ck := p.CacheKey()
	m.mu.Lock()
	defer m.mu.Unlock()

	if old, ok := m.sessions[sessionKey]; ok && old.cacheKey != ck {
		m.detachLocked(sessionKey, old.cacheKey)
	}
	job := m.jobs[ck]
	if job == nil {
		dir := filepath.Join(m.BaseDir, ck)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
		job = &hlsJob{key: ck, dir: dir, params: p, refs: map[string]bool{}}
		if _, err := os.Stat(filepath.Join(dir, completeMarker)); err == nil {
			job.done = true // cached rendition: no ffmpeg needed
		}
		m.jobs[ck] = job
	} else if p.SourceURL != nil {
		job.params.SourceURL = p.SourceURL
	}
	job.refs[sessionKey] = true
	job.lastAccess = time.Now()
	m.sessions[sessionKey] = &hlsSession{cacheKey: ck, lastAccess: time.Now()}

	if !job.done && !job.running && !p.synthetic() {
		if err := m.startLocked(job, 0); err != nil {
			return "", err
		}
	}
	return ck, nil
}

// Stop ends a session explicitly (player closed); ffmpeg is killed if no other session uses it.
func (m *HLSManager) Stop(sessionKey string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sessions[sessionKey]; ok {
		m.detachLocked(sessionKey, s.cacheKey)
	}
}

func (m *HLSManager) detachLocked(sessionKey, ck string) {
	delete(m.sessions, sessionKey)
	if job := m.jobs[ck]; job != nil {
		delete(job.refs, sessionKey)
		if len(job.refs) == 0 {
			m.killLocked(job)
		}
	}
}

func (m *HLSManager) touch(sessionKey, ck string) (*hlsJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[sessionKey]
	if !ok || s.cacheKey != ck {
		return nil, errors.New("sesión HLS reemplazada o expirada")
	}
	job := m.jobs[ck]
	if job == nil {
		return nil, errors.New("sesión HLS expirada")
	}
	now := time.Now()
	s.lastAccess = now
	job.lastAccess = now
	return job, nil
}

// Playlist returns the media playlist for the session.
func (m *HLSManager) Playlist(ctx context.Context, sessionKey, ck string) ([]byte, error) {
	job, err := m.touch(sessionKey, ck)
	if err != nil {
		return nil, err
	}
	if job.params.synthetic() {
		return buildVODPlaylist(job.params.DurationSeconds), nil
	}
	ffPath := filepath.Join(job.dir, ffPlaylistName)
	deadline := time.Now().Add(playlistWaitTimeout)
	for {
		if b, err := os.ReadFile(ffPath); err == nil && strings.Contains(string(b), "#EXTINF") {
			return b, nil
		}
		m.mu.Lock()
		dead := !job.running && !job.done
		m.mu.Unlock()
		if dead || time.Now().After(deadline) {
			return nil, errors.New("el transcodificador no produjo la lista HLS a tiempo")
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
		_, _ = m.touch(sessionKey, ck)
	}
}

// Segment returns the on-disk path of segment n, (re)starting ffmpeg at n when the
// client seeks outside the range currently being produced.
func (m *HLSManager) Segment(ctx context.Context, sessionKey, ck string, n int) (string, error) {
	if n < 0 || n > 200000 {
		return "", ErrSegmentNotFound
	}
	job, err := m.touch(sessionKey, ck)
	if err != nil {
		return "", err
	}
	segPath := filepath.Join(job.dir, segmentName(n))
	if fileExists(segPath) {
		return segPath, nil
	}

	m.mu.Lock()
	if job.done {
		if !job.params.synthetic() {
			m.mu.Unlock()
			return "", ErrSegmentNotFound
		}
		// Cached rendition partially evicted; regenerate from n.
		job.done = false
		_ = os.Remove(filepath.Join(job.dir, completeMarker))
	}
	if job.params.synthetic() {
		if n >= segmentCount(job.params.DurationSeconds) {
			m.mu.Unlock()
			return "", ErrSegmentNotFound
		}
		if !job.running || n < job.startSeg || n > highestSegment(job.dir, job.startSeg)+seekAheadSegments {
			if err := m.startLocked(job, n); err != nil {
				m.mu.Unlock()
				return "", err
			}
		}
	} else if !job.running {
		m.mu.Unlock()
		return "", ErrSegmentNotFound
	}
	m.mu.Unlock()

	deadline := time.Now().Add(segmentWaitTimeout)
	for {
		if fileExists(segPath) {
			return segPath, nil
		}
		m.mu.Lock()
		alive := job.running
		m.mu.Unlock()
		if !alive && !fileExists(segPath) {
			return "", ErrSegmentNotFound
		}
		if time.Now().After(deadline) {
			return "", errors.New("tiempo de espera agotado generando el segmento")
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
		_, _ = m.touch(sessionKey, ck)
	}
}

func (m *HLSManager) startLocked(job *hlsJob, startSeg int) error {
	m.killProcessLocked(job)
	if job.release == nil {
		rel, err := m.streamer.acquireSlot("")
		if err != nil {
			return err
		}
		job.release = rel
	}
	job.run++
	myRun := job.run
	job.startSeg = startSeg
	job.running = true

	maxDur := m.streamer.MaxJobTime
	if maxDur <= 0 {
		maxDur = defaultMaxJobTime
	}
	ctx, cancel := context.WithTimeout(context.Background(), maxDur)
	job.cancel = cancel

	if job.params.SourceURL == nil {
		m.finishRunLocked(job)
		cancel()
		return errors.New("origen HLS no configurado")
	}
	srcURL, err := job.params.SourceURL(ctx)
	if err != nil {
		m.finishRunLocked(job)
		cancel()
		return fmt.Errorf("firmar origen: %w", err)
	}

	if !job.params.synthetic() {
		// Event playlists are regenerated from scratch.
		_ = os.Remove(filepath.Join(job.dir, ffPlaylistName))
	}
	args := m.buildHLSArgs(srcURL, job.dir, job.params, startSeg)
	cmd := exec.CommandContext(ctx, m.streamer.FFmpegPath, args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		m.finishRunLocked(job)
		cancel()
		return fmt.Errorf("ffmpeg start: %w", err)
	}

	go func() {
		werr := cmd.Wait()
		cancel()
		m.mu.Lock()
		defer m.mu.Unlock()
		if job.run != myRun {
			return // superseded by a restart/kill; slot ownership already handled
		}
		m.finishRunLocked(job)
		if werr != nil {
			if ctx.Err() == nil {
				log.Printf("hls ffmpeg error (%s): %v %s", job.key, werr, strings.TrimSpace(stderr.String()))
			}
			return
		}
		if job.params.synthetic() {
			if allSegmentsPresent(job.dir, segmentCount(job.params.DurationSeconds)) {
				m.markDoneLocked(job)
			}
		} else if startSeg == 0 {
			m.markDoneLocked(job)
		}
	}()
	return nil
}

func (m *HLSManager) markDoneLocked(job *hlsJob) {
	job.done = true
	_ = os.WriteFile(filepath.Join(job.dir, completeMarker), []byte(time.Now().UTC().Format(time.RFC3339)), 0o644)
}

func (m *HLSManager) finishRunLocked(job *hlsJob) {
	job.running = false
	job.cancel = nil
	if job.release != nil {
		job.release()
		job.release = nil
	}
}

// killProcessLocked stops the current ffmpeg but keeps the slot (used before a restart).
func (m *HLSManager) killProcessLocked(job *hlsJob) {
	if job.cancel != nil {
		job.cancel()
		job.cancel = nil
	}
	job.run++
	job.running = false
}

func (m *HLSManager) killLocked(job *hlsJob) {
	m.killProcessLocked(job)
	if job.release != nil {
		job.release()
		job.release = nil
	}
}

func (m *HLSManager) reap() {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for sk, s := range m.sessions {
		if now.Sub(s.lastAccess) > m.IdleTimeout {
			m.detachLocked(sk, s.cacheKey)
		}
	}
	for ck, job := range m.jobs {
		if job.running && now.Sub(job.lastAccess) > m.IdleTimeout {
			m.killLocked(job)
		}
		if !job.running && len(job.refs) == 0 && now.Sub(job.lastAccess) > m.CacheTTL {
			delete(m.jobs, ck)
			_ = os.RemoveAll(job.dir)
		}
	}
}

// sweepDisk removes stale cache directories and enforces the cache size cap (oldest first).
func (m *HLSManager) sweepDisk() {
	entries, err := os.ReadDir(m.BaseDir)
	if err != nil {
		return
	}
	type dirInfo struct {
		path string
		key  string
		mod  time.Time
		size int64
	}
	var dirs []dirInfo
	var total int64
	m.mu.Lock()
	active := make(map[string]bool, len(m.jobs))
	for ck, j := range m.jobs {
		if j.running || len(j.refs) > 0 {
			active[ck] = true
		}
	}
	m.mu.Unlock()
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		p := filepath.Join(m.BaseDir, e.Name())
		var size int64
		var mod time.Time
		_ = filepath.Walk(p, func(_ string, fi os.FileInfo, err error) error {
			if err == nil && !fi.IsDir() {
				size += fi.Size()
				if fi.ModTime().After(mod) {
					mod = fi.ModTime()
				}
			}
			return nil
		})
		if mod.IsZero() {
			if fi, err := e.Info(); err == nil {
				mod = fi.ModTime()
			}
		}
		total += size
		dirs = append(dirs, dirInfo{path: p, key: e.Name(), mod: mod, size: size})
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].mod.Before(dirs[j].mod) })
	for _, d := range dirs {
		if active[d.key] {
			continue
		}
		expired := time.Since(d.mod) > m.CacheTTL
		overCap := m.CacheMaxBytes > 0 && total > m.CacheMaxBytes
		if !expired && !overCap {
			continue
		}
		m.mu.Lock()
		if j := m.jobs[d.key]; j != nil && (j.running || len(j.refs) > 0) {
			m.mu.Unlock()
			continue
		}
		delete(m.jobs, d.key)
		m.mu.Unlock()
		_ = os.RemoveAll(d.path)
		total -= d.size
	}
}

func (m *HLSManager) shutdown() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, job := range m.jobs {
		m.killLocked(job)
	}
}

// ActiveJobs reports running ffmpeg HLS processes (for diagnostics/tests).
func (m *HLSManager) ActiveJobs() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, j := range m.jobs {
		if j.running {
			n++
		}
	}
	return n
}

func (m *HLSManager) buildHLSArgs(srcURL, dir string, p HLSParams, startSeg int) []string {
	startSec := float64(startSeg * HLSSegmentSeconds)
	args := []string{
		"-hide_banner", "-loglevel", "error",
		"-reconnect", "1", "-reconnect_streamed", "1", "-reconnect_delay_max", "5",
		"-fflags", "+genpts+discardcorrupt",
	}
	if startSec > 0 {
		args = append(args, "-ss", strconv.FormatFloat(startSec, 'f', 3, 64))
	}
	args = append(args,
		"-i", srcURL,
		"-map", "0:v:0",
		"-map", fmt.Sprintf("0:a:%d?", max(p.AudioTrackOrder, 0)),
		"-sn", "-dn",
	)
	if p.videoCopy() {
		args = append(args, "-c:v", "copy")
	} else {
		threads := m.streamer.ThreadsPerJob
		if threads <= 0 {
			threads = 2
		}
		scale := "scale='trunc(min(1920,iw)/2)*2':-2"
		if p.MaxHeight > 0 {
			scale = fmt.Sprintf("scale=-2:'min(%d,ih)'", p.MaxHeight)
		}
		args = append(args,
			"-c:v", "libx264", "-preset", "veryfast", "-crf", "23",
			"-pix_fmt", "yuv420p", "-profile:v", "high", "-level:v", "4.1",
			"-vf", scale,
			"-force_key_frames", fmt.Sprintf("expr:gte(t,n_forced*%d)", HLSSegmentSeconds),
			"-sc_threshold", "0",
			"-threads", strconv.Itoa(threads),
		)
	}
	if p.audioCopy() {
		args = append(args, "-c:a", "copy")
	} else {
		args = append(args, "-c:a", "aac", "-b:a", "192k", "-ac", "2", "-ar", "48000")
	}
	if startSec > 0 && p.synthetic() {
		// Keep absolute timestamps so segments from different restarts line up.
		args = append(args, "-output_ts_offset", strconv.FormatFloat(startSec, 'f', 3, 64))
	}
	args = append(args,
		"-f", "hls",
		"-hls_time", strconv.Itoa(HLSSegmentSeconds),
		"-hls_list_size", "0",
		"-hls_playlist_type", "event",
		"-hls_flags", "temp_file+independent_segments",
		"-start_number", strconv.Itoa(startSeg),
		"-hls_segment_filename", filepath.Join(dir, "seg_%05d.ts"),
		filepath.Join(dir, ffPlaylistName),
	)
	return args
}

func segmentName(n int) string { return fmt.Sprintf("seg_%05d.ts", n) }

// ParseSegmentName parses "seg_00012.ts" => 12.
func ParseSegmentName(name string) (int, bool) {
	if !strings.HasPrefix(name, "seg_") || !strings.HasSuffix(name, ".ts") {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "seg_"), ".ts"))
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

func segmentCount(duration int) int {
	if duration <= 0 {
		return 0
	}
	return (duration + HLSSegmentSeconds - 1) / HLSSegmentSeconds
}

func buildVODPlaylist(duration int) []byte {
	var b strings.Builder
	b.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n")
	fmt.Fprintf(&b, "#EXT-X-TARGETDURATION:%d\n", HLSSegmentSeconds)
	b.WriteString("#EXT-X-MEDIA-SEQUENCE:0\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXT-X-INDEPENDENT-SEGMENTS\n")
	count := segmentCount(duration)
	for i := 0; i < count; i++ {
		d := HLSSegmentSeconds
		if i == count-1 {
			if rem := duration - i*HLSSegmentSeconds; rem > 0 {
				d = rem
			}
		}
		fmt.Fprintf(&b, "#EXTINF:%d.000,\n%s\n", d, segmentName(i))
	}
	b.WriteString("#EXT-X-ENDLIST\n")
	return []byte(b.String())
}

func highestSegment(dir string, from int) int {
	n := from - 1
	for fileExists(filepath.Join(dir, segmentName(n+1))) {
		n++
	}
	return n
}

func allSegmentsPresent(dir string, count int) bool {
	for i := 0; i < count; i++ {
		if !fileExists(filepath.Join(dir, segmentName(i))) {
			return false
		}
	}
	return count > 0
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}
