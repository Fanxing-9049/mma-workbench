package hls

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"mma/internal/emby"
)

// SessionIdle is how long a transcode session may sit unused before reaping.
const SessionIdle = 2 * time.Minute

// SessionMaxSeconds caps a single ffmpeg HLS transcode run.
const SessionMaxSeconds = 120

// Deps wires the HLS manager to server helpers.
type Deps struct {
	FFmpegBin    func() string
	AcquireSlot  func() (func(), bool)
	Strm302      func(input string, force bool, ttl time.Duration) string
	CDNUserAgent string
}

// Session is one running ffmpeg HLS transcode.
type Session struct {
	Dir      string
	StartIdx int
	LastIdx  int
	cmd      *exec.Cmd
	Done     chan struct{}
	lastUsed time.Time
}

// Manager owns the per-source transcode sessions.
type Manager struct {
	mu       sync.Mutex
	sessions map[string]*Session
	deps     Deps
}

// New builds a Manager.
func New(d Deps) *Manager { return &Manager{sessions: map[string]*Session{}, deps: d} }

// Close stops all running transcode sessions and clears the session table.
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, sess := range m.sessions {
		m.stopLocked(sess)
		delete(m.sessions, k)
	}
}

func (m *Manager) stopLocked(sess *Session) {
	if sess.cmd != nil && sess.cmd.Process != nil {
		_ = sess.cmd.Process.Kill()
	}
	// Keep the old directory briefly: another request may already be serving
	// a completed segment from it while a seek restarts the session.
	dir := sess.Dir
	if dir != "" {
		time.AfterFunc(30*time.Second, func() { _ = os.RemoveAll(dir) })
	}
}

func (m *Manager) cleanupLocked(now time.Time) {
	for k, sess := range m.sessions {
		if now.Sub(sess.lastUsed) > 10*time.Minute {
			m.stopLocked(sess)
			delete(m.sessions, k)
		}
	}
}

func (m *Manager) reap(hp string, sess *Session) {
	m.mu.Lock()
	if m.sessions[hp] != sess {
		m.mu.Unlock()
		return
	}
	if time.Since(sess.lastUsed) < SessionIdle {
		m.mu.Unlock()
		time.AfterFunc(SessionIdle/2, func() { m.reap(hp, sess) })
		return
	}
	m.stopLocked(sess)
	delete(m.sessions, hp)
	m.mu.Unlock()
}

// SegmentReady reports whether segment idx is listed in index.m3u8 and non-empty.
func SegmentReady(dir string, idx int) bool {
	name := fmt.Sprintf("seg_%d.ts", idx)
	b, err := os.ReadFile(filepath.Join(dir, "index.m3u8"))
	if err != nil {
		return false
	}
	found := false
	for _, line := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(line) == name {
			found = true
			break
		}
	}
	if !found {
		return false
	}
	fi, err := os.Stat(filepath.Join(dir, name))
	return err == nil && fi.Size() > 0
}

// GetSession returns a running session able to serve idx, starting ffmpeg if needed.
func (m *Manager) GetSession(hp, input string, isURL bool, idx int) *Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sessions == nil {
		m.sessions = map[string]*Session{}
	}
	now := time.Now()
	m.cleanupLocked(now)
	if sess := m.sessions[hp]; sess != nil {
		ready := SegmentReady(sess.Dir, idx)
		restart := idx < sess.StartIdx
		if !restart && !ready && idx > sess.LastIdx+2 {
			restart = true
		}
		if !restart {
			select {
			case <-sess.Done:
				if !ready {
					restart = true
				}
			default:
			}
		}
		if restart {
			m.stopLocked(sess)
			delete(m.sessions, hp)
		} else {
			sess.lastUsed = now
			if idx > sess.LastIdx {
				sess.LastIdx = idx
			}
			return sess
		}
	}
	dir, err := os.MkdirTemp("", "mma-hls-*")
	if err != nil {
		return nil
	}
	start := emby.HLSSegStart(idx)
	if isURL && strings.Contains(input, "/api/strm302/") && m.deps.Strm302 != nil {
		if loc := m.deps.Strm302(input, false, 20*time.Second); loc != "" {
			input = loc
		}
	}
	args := []string{"-hide_banner", "-loglevel", "error", "-ss", fmt.Sprintf("%.3f", start)}
	if isURL {
		args = append(args, "-user_agent", m.deps.CDNUserAgent, "-reconnect", "1", "-reconnect_streamed", "1", "-reconnect_delay_max", "2")
	}
	hlsTime := emby.HLSSegmentSeconds
	keyExpr := fmt.Sprintf("expr:gte(t,n_forced*%g)", emby.HLSSegmentSeconds)
	if idx == 0 {
		// First segment is 1s, then 2s segments: keyframes at 1,3,5,...
		hlsTime = emby.HLSFirstSegmentSeconds
		keyExpr = fmt.Sprintf("expr:gte(t,%g+%g*n_forced)", emby.HLSFirstSegmentSeconds, emby.HLSSegmentSeconds)
	}
	args = append(args, "-i", input, "-t", strconv.Itoa(SessionMaxSeconds),
		"-map", "0:v:0", "-map", "0:a:0?",
		"-c:v", "libx264", "-preset", "ultrafast", "-crf", "26", "-pix_fmt", "yuv420p",
		"-g", "50",
		"-force_key_frames", keyExpr,
		"-vf", "setpts=PTS-STARTPTS,scale='min(1920,iw)':-2",
		"-af", "asetpts=PTS-STARTPTS",
		"-c:a", "aac", "-b:a", "128k", "-ar", "48000", "-ac", "2",
		"-output_ts_offset", fmt.Sprintf("%.3f", start),
		"-muxdelay", "0", "-muxpreload", "0",
		"-f", "hls", "-hls_time", strconv.FormatFloat(hlsTime, 'f', -1, 64), "-hls_list_size", "0",
		"-hls_segment_filename", filepath.Join(dir, "seg_%d.ts"),
		"-start_number", strconv.Itoa(idx),
		"-hls_flags", "temp_file",
		filepath.Join(dir, "index.m3u8"))
	release, slotOK := m.deps.AcquireSlot()
	if !slotOK {
		_ = os.RemoveAll(dir)
		return nil
	}
	cmd := exec.Command(m.deps.FFmpegBin(), args...)
	if err := cmd.Start(); err != nil {
		release()
		_ = os.RemoveAll(dir)
		return nil
	}
	sess := &Session{Dir: dir, StartIdx: idx, LastIdx: idx, cmd: cmd, Done: make(chan struct{}), lastUsed: now}
	go func() {
		_ = cmd.Wait()
		release()
		close(sess.Done)
	}()
	m.sessions[hp] = sess
	time.AfterFunc(SessionIdle, func() { m.reap(hp, sess) })
	return sess
}
