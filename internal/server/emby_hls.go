package server

import (
	"fmt"
	"io"
	"math"
	"mma/internal/emby"
	"mma/internal/hls"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const embyHLSSegmentSeconds = emby.HLSSegmentSeconds

const embyHLSFirstSegmentSeconds = emby.HLSFirstSegmentSeconds

func hlsSegStart(idx int) float64 { return emby.HLSSegStart(idx) }

func hlsSegIndex(sec float64) int { return emby.HLSSegIndex(sec) }

func hlsSegCount(totalSec float64) int { return emby.HLSSegCount(totalSec) }

func hlsSegDuration(idx int, totalSec float64) float64 { return emby.HLSSegDuration(idx, totalSec) }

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

func hlsSegmentReady(dir string, idx int) bool { return hls.SegmentReady(dir, idx) }

func (s *Server) hlsMgr() *hls.Manager {
	if s.hls != nil {
		return s.hls
	}
	s.hls = hls.New(hls.Deps{
		FFmpegBin:    ffmpegBin,
		AcquireSlot:  s.acquireFFmpegSlot,
		Strm302:      s.strm302LocationCached,
		CDNUserAgent: cdnUA,
	})
	return s.hls
}

func (s *Server) hlsGetSession(hp, input string, isURL bool, idx int) *hls.Session {
	return s.hlsMgr().GetSession(hp, input, isURL, idx)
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
	for !hlsSegmentReady(sess.Dir, idx) {
		if time.Now().After(deadline) {
			writeErr(w, http.StatusBadGateway, "segment timeout")
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-sess.Done:
			if !hlsSegmentReady(sess.Dir, idx) {
				writeErr(w, http.StatusBadGateway, "segment transcode failed")
				return
			}
		case <-time.After(200 * time.Millisecond):
		}
	}
	name := fmt.Sprintf("seg_%d.ts", idx)
	f, err := os.Open(filepath.Join(sess.Dir, name))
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
