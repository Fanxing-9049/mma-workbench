package server

import (
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const embyHLSSegmentSeconds = 2.0

const embyHLSFirstSegmentSeconds = 1.0

func hlsSegStart(idx int) float64 {
	if idx <= 0 {
		return 0
	}
	return embyHLSFirstSegmentSeconds + float64(idx-1)*embyHLSSegmentSeconds
}

func hlsSegIndex(sec float64) int {
	if sec <= embyHLSFirstSegmentSeconds {
		return 0
	}
	return 1 + int((sec-embyHLSFirstSegmentSeconds)/embyHLSSegmentSeconds)
}

func hlsSegCount(totalSec float64) int {
	if totalSec <= 0 || totalSec <= embyHLSFirstSegmentSeconds {
		return 1
	}
	return 1 + int(math.Ceil((totalSec-embyHLSFirstSegmentSeconds)/embyHLSSegmentSeconds))
}

func hlsSegDuration(idx int, totalSec float64) float64 {
	start := hlsSegStart(idx)
	dur := embyHLSSegmentSeconds
	if idx == 0 {
		dur = embyHLSFirstSegmentSeconds
	}
	if rem := totalSec - start; rem < dur {
		dur = rem
	}
	if dur < 0 {
		dur = 0
	}
	return dur
}

func (s *Server) embyHLSPlaylist(w http.ResponseWriter, r *http.Request, id string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	hp := s.embyResolveStreamFile(w, r, id)
	if hp == "" {
		return
	}
	fid := int64(0)
	if rows := s.catQueryMaps("select id from media_file where host_path=? limit 1", hp); len(rows) > 0 {
		fid = mapInt64Must(rows[0], "id")
	}
	pr := s.mediaProbeCached(fid, hp)
	if strings.HasSuffix(strings.ToLower(hp), ".strm") {
		pr = s.mediaProbeStrmCached(fid, hp)
	}
	totalSec := float64(pr.DurationMs) / 1000.0
	if totalSec <= 0 {
		writeErr(w, 500, "duration unavailable")
		return
	}
	segCount := hlsSegCount(totalSec)
	startSec := 0.0
	q := r.URL.Query()
	for _, key := range []string{"StartTimeTicks", "StartPositionTicks"} {
		if v := strings.TrimSpace(q.Get(key)); v != "" {
			if ticks, err := strconv.ParseInt(v, 10, 64); err == nil && ticks > 0 {
				startSec = float64(ticks) / 1e7
				break
			}
		}
	}
	if startSec <= 0 {
		if v := strings.TrimSpace(q.Get("start")); v != "" {
			if sec, err := strconv.ParseFloat(v, 64); err == nil && sec > 0 {
				startSec = sec
			}
		}
	}
	if startSec >= totalSec {
		startSec = totalSec - 0.05
	}
	startIdx := 0
	if startSec > 0 {
		startIdx = hlsSegIndex(startSec)
		if startIdx >= segCount {
			startIdx = segCount - 1
		}
	}
	qs := url.Values{}
	if ms := strings.TrimSpace(r.URL.Query().Get("MediaSourceId")); ms != "" {
		qs.Set("MediaSourceId", ms)
	}
	if tok := embyTokenFromRequest(r); tok != "" {
		qs.Set("api_key", tok)
	}
	qenc := qs.Encode()
	var b strings.Builder
	b.WriteString(fmt.Sprintf("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:%d\n#EXT-X-MEDIA-SEQUENCE:0\n#EXT-X-PLAYLIST-TYPE:VOD\n", int(math.Ceil(embyHLSSegmentSeconds))))
	if startSec > 0 {
		b.WriteString(fmt.Sprintf("#EXT-X-START:TIME-OFFSET=%.3f\n", startSec))
	}
	for i := 0; i < segCount; i++ {
		segDur := hlsSegDuration(i, totalSec)
		b.WriteString(fmt.Sprintf("#EXTINF:%.3f,\n", segDur))
		seg := "seg_" + strconv.Itoa(i) + ".ts"
		if qenc != "" {
			seg += "?" + qenc
		}
		b.WriteString(seg + "\n")
	}
	b.WriteString("#EXT-X-ENDLIST\n")
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(200)
	_, _ = w.Write([]byte(b.String()))
	if startIdx >= 0 {
		s.hlsPrestart(hp, startIdx)
	}
}

const hlsSessionIdle = 2 * time.Minute

// hlsSessionMaxSeconds bounds one ffmpeg HLS run so a paused/closed player does
// not keep transcoding the rest of a 4K file in the background. When the run
// finishes, hlsGetSession restarts a new one at the requested segment.
const hlsSessionMaxSeconds = 120

type hlsSession struct {
	dir      string
	startIdx int
	lastIdx  int
	cmd      *exec.Cmd
	done     chan struct{}
	lastUsed time.Time
}

func (s *Server) hlsStopLocked(sess *hlsSession) {
	if sess == nil {
		return
	}
	if sess.cmd != nil && sess.cmd.Process != nil {
		_ = sess.cmd.Process.Kill()
	}
	// Keep the old directory briefly: another request may already be serving
	// a completed segment from it while a seek restarts the session.
	dir := sess.dir
	if dir != "" {
		time.AfterFunc(30*time.Second, func() { _ = os.RemoveAll(dir) })
	}
}

func (s *Server) hlsCleanupLocked(now time.Time) {
	for k, sess := range s.hlsSessions {
		if now.Sub(sess.lastUsed) > 10*time.Minute {
			s.hlsStopLocked(sess)
			delete(s.hlsSessions, k)
		}
	}
}

func (s *Server) hlsReap(hp string, sess *hlsSession) {
	s.hlsMu.Lock()
	if s.hlsSessions[hp] != sess {
		s.hlsMu.Unlock()
		return
	}
	if time.Since(sess.lastUsed) < hlsSessionIdle {
		s.hlsMu.Unlock()
		time.AfterFunc(hlsSessionIdle/2, func() { s.hlsReap(hp, sess) })
		return
	}
	s.hlsStopLocked(sess)
	delete(s.hlsSessions, hp)
	s.hlsMu.Unlock()
}

func hlsSegmentReady(dir string, idx int) bool {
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

func (s *Server) hlsGetSession(hp, input string, isURL bool, idx int) *hlsSession {
	s.hlsMu.Lock()
	defer s.hlsMu.Unlock()
	if s.hlsSessions == nil {
		s.hlsSessions = map[string]*hlsSession{}
	}
	now := time.Now()
	s.hlsCleanupLocked(now)
	if sess := s.hlsSessions[hp]; sess != nil {
		ready := hlsSegmentReady(sess.dir, idx)
		restart := idx < sess.startIdx
		if !restart && !ready && idx > sess.lastIdx+2 {
			restart = true
		}
		if !restart {
			select {
			case <-sess.done:
				if !ready {
					restart = true
				}
			default:
			}
		}
		if restart {
			s.hlsStopLocked(sess)
			delete(s.hlsSessions, hp)
		} else {
			sess.lastUsed = now
			if idx > sess.lastIdx {
				sess.lastIdx = idx
			}
			return sess
		}
	}
	dir, err := os.MkdirTemp("", "mma-hls-*")
	if err != nil {
		return nil
	}
	start := hlsSegStart(idx)
	if isURL && strings.Contains(input, "/api/strm302/") {
		if loc := s.strm302LocationCached(input, false, 20*time.Second); loc != "" {
			input = loc
		}
	}
	args := []string{"-hide_banner", "-loglevel", "error", "-ss", fmt.Sprintf("%.3f", start)}
	if isURL {
		args = append(args, "-user_agent", cdnUA, "-reconnect", "1", "-reconnect_streamed", "1", "-reconnect_delay_max", "2")
	}
	hlsTime := embyHLSSegmentSeconds
	keyExpr := fmt.Sprintf("expr:gte(t,n_forced*%g)", embyHLSSegmentSeconds)
	if idx == 0 {
		// First segment is 1s, then 2s segments: keyframes at 1,3,5,...
		hlsTime = embyHLSFirstSegmentSeconds
		keyExpr = fmt.Sprintf("expr:gte(t,%g+%g*n_forced)", embyHLSFirstSegmentSeconds, embyHLSSegmentSeconds)
	}
	args = append(args, "-i", input, "-t", strconv.Itoa(hlsSessionMaxSeconds),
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
	release, slotOK := s.acquireFFmpegSlot()
	if !slotOK {
		_ = os.RemoveAll(dir)
		return nil
	}
	cmd := exec.Command(ffmpegBin(), args...)
	if err := cmd.Start(); err != nil {
		release()
		_ = os.RemoveAll(dir)
		return nil
	}
	sess := &hlsSession{dir: dir, startIdx: idx, lastIdx: idx, cmd: cmd, done: make(chan struct{}), lastUsed: now}
	go func() {
		_ = cmd.Wait()
		release()
		close(sess.done)
	}()
	s.hlsSessions[hp] = sess
	time.AfterFunc(hlsSessionIdle, func() { s.hlsReap(hp, sess) })
	return sess
}

func (s *Server) hlsPrestart(hp string, idx int) {
	if hp == "" || idx < 0 {
		return
	}
	input := hp
	isURL := false
	if strings.HasSuffix(strings.ToLower(hp), ".strm") {
		u := readStrm(hp)
		if u == "" {
			return
		}
		input = u
		isURL = true
	}
	go func() { _ = s.hlsGetSession(hp, input, isURL, idx) }()
}

func (s *Server) embyHLSSegment(w http.ResponseWriter, r *http.Request, id, sub string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	hp := s.embyResolveStreamFile(w, r, id)
	if hp == "" {
		return
	}
	base := strings.TrimSuffix(sub, ".ts")
	if !strings.HasPrefix(base, "seg_") {
		writeErr(w, 404, "bad segment")
		return
	}
	idx, err := strconv.Atoi(strings.TrimPrefix(base, "seg_"))
	if err != nil || idx < 0 || idx > 1000000 {
		writeErr(w, 400, "bad segment index")
		return
	}
	s.hlsServeSegment(w, r, hp, idx)
}

// hlsServeSegment waits for a transcode session segment and streams it to the
// client. Shared by the Emby-compatible HLS route and the web viewer route.
func (s *Server) hlsServeSegment(w http.ResponseWriter, r *http.Request, hp string, idx int) {
	input := hp
	isURL := false
	if strings.HasSuffix(strings.ToLower(hp), ".strm") {
		u := readStrm(hp)
		if u == "" {
			writeErr(w, 404, "empty strm")
			return
		}
		input = u
		isURL = true
	}
	sess := s.hlsGetSession(hp, input, isURL, idx)
	if sess == nil {
		writeErr(w, http.StatusBadGateway, "segment session failed")
		return
	}
	deadline := time.Now().Add(35 * time.Second)
	for !hlsSegmentReady(sess.dir, idx) {
		if time.Now().After(deadline) {
			writeErr(w, http.StatusBadGateway, "segment timeout")
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-sess.done:
			if !hlsSegmentReady(sess.dir, idx) {
				writeErr(w, http.StatusBadGateway, "segment transcode failed")
				return
			}
		case <-time.After(200 * time.Millisecond):
		}
	}
	name := fmt.Sprintf("seg_%d.ts", idx)
	f, err := os.Open(filepath.Join(sess.dir, name))
	if err != nil {
		writeErr(w, http.StatusBadGateway, "segment missing")
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.Size() == 0 {
		writeErr(w, http.StatusBadGateway, "segment empty")
		return
	}
	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.FormatInt(fi.Size(), 10))
	w.WriteHeader(200)
	_, _ = io.Copy(w, f)
}
