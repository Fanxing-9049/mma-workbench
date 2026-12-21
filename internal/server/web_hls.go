package server

import (
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Web viewer HLS: catalog items are transcoded to 1s/2s MPEG-TS segments so the
// browser can start and seek without restarting a fragmented-MP4 ffmpeg pipe.
func (s *Server) handleWebHLSPlaylist(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	pub, ver := q.Get("id"), q.Get("ver")
	if pub == "" {
		writeErr(w, 400, "bad id")
		return
	}
	if s.denyItemAccess(w, r, pub, true) {
		return
	}
	hp := s.catalogStreamHostFile(pub, ver)
	if hp == "" {
		writeErr(w, 404, "item not found")
		return
	}
	fid := int64(0)
	if s.catUsable() != nil {
		if rows := s.catQueryMaps("select id from media_file where host_path=? limit 1", hp); len(rows) > 0 {
			fid = mapInt64Must(rows[0], "id")
		}
	}
	pr := s.mediaProbeCached(fid, hp)
	if strings.HasSuffix(strings.ToLower(hp), ".strm") {
		pr = s.mediaProbeStrmCachedTimeout(fid, hp, 4*time.Second)
	}
	totalSec := float64(pr.DurationMs) / 1000.0
	if totalSec <= 0 {
		writeErr(w, 500, "duration unavailable")
		return
	}
	segCount := hlsSegCount(totalSec)
	startSec := 0.0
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
	base := url.Values{}
	base.Set("id", pub)
	if ver != "" {
		base.Set("ver", ver)
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:%d\n#EXT-X-MEDIA-SEQUENCE:0\n#EXT-X-PLAYLIST-TYPE:VOD\n", int(math.Ceil(embyHLSSegmentSeconds))))
	if startSec > 0 {
		b.WriteString(fmt.Sprintf("#EXT-X-START:TIME-OFFSET=%.3f\n", startSec))
	}
	for i := 0; i < segCount; i++ {
		segDur := hlsSegDuration(i, totalSec)
		qs := url.Values{}
		for k, v := range base {
			qs[k] = append([]string(nil), v...)
		}
		qs.Set("seg", "seg_"+strconv.Itoa(i)+".ts")
		b.WriteString(fmt.Sprintf("#EXTINF:%.3f,\n", segDur))
		b.WriteString("/api/hls/segment?" + qs.Encode() + "\n")
	}
	b.WriteString("#EXT-X-ENDLIST\n")
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(200)
	_, _ = w.Write([]byte(b.String()))
	s.hlsPrestart(hp, startIdx)
}

func (s *Server) handleWebHLSSegment(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	pub, ver, seg := q.Get("id"), q.Get("ver"), q.Get("seg")
	if pub == "" || seg == "" {
		writeErr(w, 400, "bad request")
		return
	}
	if s.denyItemAccess(w, r, pub, true) {
		return
	}
	hp := s.catalogStreamHostFile(pub, ver)
	if hp == "" {
		writeErr(w, 404, "item not found")
		return
	}
	base := strings.TrimSuffix(seg, ".ts")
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
