package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

type embyDeviceProfile struct {
	DirectPlayProfiles []struct {
		Container  string `json:"Container"`
		Type       string `json:"Type"`
		VideoCodec string `json:"VideoCodec"`
		AudioCodec string `json:"AudioCodec"`
	} `json:"DirectPlayProfiles"`
}

func parseEmbyDeviceProfile(r *http.Request) (*embyDeviceProfile, int64, bool) {
	if r.Method != http.MethodPost {
		return nil, 0, false
	}
	body, tooBig := readBody(r, 2<<20)
	if tooBig || len(body) == 0 {
		return nil, 0, false
	}
	var wrapper struct {
		DeviceProfile      embyDeviceProfile `json:"DeviceProfile"`
		StartTimeTicks     int64             `json:"StartTimeTicks"`
		StartPositionTicks int64             `json:"StartPositionTicks"`
		IsPlayback         bool              `json:"IsPlayback"`
		AutoOpenLiveStream bool              `json:"AutoOpenLiveStream"`
	}
	if json.Unmarshal(body, &wrapper) != nil {
		return nil, 0, false
	}
	start := wrapper.StartTimeTicks
	if start <= 0 {
		start = wrapper.StartPositionTicks
	}
	playbackIntent := wrapper.IsPlayback || wrapper.AutoOpenLiveStream
	if len(wrapper.DeviceProfile.DirectPlayProfiles) == 0 {
		return nil, start, playbackIntent
	}
	return &wrapper.DeviceProfile, start, playbackIntent
}

func embyProfileListHas(list, val string) bool {
	val = strings.ToLower(strings.TrimSpace(val))
	if list == "" {
		return true
	}
	for _, item := range strings.Split(list, ",") {
		if strings.ToLower(strings.TrimSpace(item)) == val {
			return true
		}
	}
	return false
}

func embyProfileDirectPlay(prof *embyDeviceProfile, container, vcodec, acodec string) bool {
	if prof == nil {
		return true
	}
	vc := strings.ToLower(strings.TrimSpace(vcodec))
	if vc == "" {
		return true
	}
	if vc == "h265" {
		vc = "hevc"
	}
	ct := strings.ToLower(strings.TrimSpace(container))
	if ct == "strm" || ct == "" {
		ct = "mp4"
	}
	ac := strings.ToLower(strings.TrimSpace(acodec))
	for _, p := range prof.DirectPlayProfiles {
		if !strings.EqualFold(p.Type, "Video") {
			continue
		}
		if !embyProfileListHas(p.Container, ct) {
			continue
		}
		if !embyProfileListHas(p.VideoCodec, vc) {
			continue
		}
		if ac != "" && p.AudioCodec != "" && !embyProfileListHas(p.AudioCodec, ac) {
			continue
		}
		return true
	}
	return false
}

func (s *Server) embyPlaybackInfo(w http.ResponseWriter, r *http.Request, id string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	prof, startTicks, playbackIntent := parseEmbyDeviceProfile(r)
	q := r.URL.Query()
	for _, key := range []string{"StartTimeTicks", "StartPositionTicks"} {
		if v := strings.TrimSpace(q.Get(key)); v != "" {
			if t, err := strconv.ParseInt(v, 10, 64); err == nil && t > 0 {
				startTicks = t
				break
			}
		}
	}
	pub := ""
	only := int64(0)
	switch {
	case strings.HasPrefix(id, "ep_"):
		pub, only, _ = embyParseEpisodeID(id)
	case strings.HasPrefix(id, "mv_"):
		pub = strings.TrimPrefix(id, "mv_")
	default:
		pub = id
	}
	if pub == "" {
		writeErr(w, 404, "not found")
		return
	}
	if s.denyItemAccess(w, r, pub, true) {
		return
	}
	sources := []map[string]any{}
	if strings.HasPrefix(id, "ep_") {
		all, _ := s.embyEpisodeFilesForID(r, pub, only)
		if len(all) > 0 {
			sources = s.embyMediaSourcesForFilesProfile(r, id, all, prof, startTicks)
		}
	}
	if len(sources) == 0 {
		sources = s.embyMediaSourcesProfile(r, id, pub, only, prof, startTicks)
	}
	if playbackIntent && len(sources) > 0 {
		if src := sources[0]; src["SupportsTranscoding"] == true {
			if sid, _ := src["Id"].(string); sid != "" {
				if fid, err := strconv.ParseInt(sid, 10, 64); err == nil && fid > 0 {
					if rows := s.catQueryMaps("select host_path from media_file where id=? limit 1", fid); len(rows) > 0 {
						startSec := float64(startTicks) / 1e7
						if startSec < 0 {
							startSec = 0
						}
						switch rt := src["RunTimeTicks"].(type) {
						case int64:
							if total := float64(rt) / 1e7; total > 0 && startSec >= total {
								startSec = total - 0.05
							}
						case float64:
							if total := rt / 1e7; total > 0 && startSec >= total {
								startSec = total - 0.05
							}
						}
						idx := hlsSegIndex(startSec)
						if idx < 0 {
							idx = 0
						}
						s.hlsPrestart(mapStr(rows[0], "host_path"), idx)
					}
				}
			}
		}
	}
	writeJSON(w, 200, map[string]any{
		"MediaSources": sources, "PlaySessionId": newOpaqueID(),
	})
}

func (s *Server) embyMediaSources(r *http.Request, embyID, pub string, onlyFileID int64) []map[string]any {
	return s.embyMediaSourcesProfile(r, embyID, pub, onlyFileID, nil, 0)
}

func (s *Server) embyMediaSourcesProfile(r *http.Request, embyID, pub string, onlyFileID int64, prof *embyDeviceProfile, startTicks int64) []map[string]any {
	row := s.embyRowByPublic(pub)
	if row == nil {
		return []map[string]any{}
	}
	itemID := mapInt64Must(row, "id")
	files := s.catQueryMaps("select * from media_file where item_id=? order by is_primary desc, id", itemID)
	efs := []embyEpisodeFile{}
	for _, f := range files {
		fid := mapInt64Must(f, "id")
		if onlyFileID > 0 && fid != onlyFileID {
			continue
		}
		efs = append(efs, embyEpisodeFile{item: row, file: f})
	}
	return s.embyMediaSourcesForFilesProfile(r, embyID, efs, prof, startTicks)
}

func (s *Server) embyMediaSourcesForFiles(r *http.Request, embyID string, files []embyEpisodeFile) []map[string]any {
	return s.embyMediaSourcesForFilesProfile(r, embyID, files, nil, 0)
}

func (s *Server) embyMediaSourcesForFilesProfile(r *http.Request, embyID string, files []embyEpisodeFile, prof *embyDeviceProfile, startTicks int64) []map[string]any {
	out := []map[string]any{}
	tok := embyTokenFromRequest(r)
	for _, ef := range files {
		f := ef.file
		fid := mapInt64Must(f, "id")
		host := mapStr(f, "host_path")
		pr := s.mediaProbeCached(fid, host)
		if strings.HasSuffix(strings.ToLower(host), ".strm") {
			pr = s.mediaProbeStrmCached(fid, host)
		}
		container := strings.TrimPrefix(filepath.Ext(host), ".")
		if container == "" {
			container = pr.Container
		}
		streams := []map[string]any{}
		if pr.VCodec != "" {
			streams = append(streams, map[string]any{
				"Type": "Video", "Index": 0, "Codec": pr.VCodec, "Tag": pr.CodecTag,
				"Width": pr.Width, "Height": pr.Height, "DisplayTitle": pr.VCodec,
				"IsDefault": true,
			})
		}
		if pr.ACodec != "" {
			streams = append(streams, map[string]any{
				"Type": "Audio", "Index": 1, "Codec": pr.ACodec, "DisplayTitle": pr.ACodec,
				"IsDefault": true,
			})
		}
		streams = append(streams, s.embySubtitleStreams(fid, embyID, tok)...)
		streamURL := "/emby/Videos/" + url.PathEscape(embyID) + "/stream?Static=true&MediaSourceId=" + strconv.FormatInt(fid, 10)
		if tok != "" {
			streamURL += "&api_key=" + url.QueryEscape(tok)
		}
		direct := embyProfileDirectPlay(prof, container, pr.VCodec, pr.ACodec)
		src := map[string]any{
			"Id": strconv.FormatInt(fid, 10), "Name": filepath.Base(host), "Path": streamURL,
			"Protocol": "Http", "Type": "Default", "Container": container,
			"RequiredHttpHeaders": map[string]string{},
			"Size":                mapInt64Must(f, "size"), "Bitrate": pr.Bitrate,
			"SupportsDirectPlay": direct, "SupportsDirectStream": direct, "SupportsTranscoding": false,
			"DirectStreamUrl": streamURL,
			"RunTimeTicks":    pr.DurationMs * 10000,
			"MediaStreams":    streams,
		}
		if !direct {
			// apiClient.getUrl prepends /emby to relative names, so keep this
			// relative path free of the /emby prefix. HLS playlists cover the
			// whole timeline; clients seek to the resume position themselves.
			transURL := "/Videos/" + url.PathEscape(embyID) + "/master.m3u8?MediaSourceId=" + strconv.FormatInt(fid, 10)
			if startTicks > 0 {
				transURL += "&StartTimeTicks=" + strconv.FormatInt(startTicks, 10)
			}
			if tok != "" {
				transURL += "&api_key=" + url.QueryEscape(tok)
			}
			src["SupportsTranscoding"] = true
			src["TranscodingUrl"] = transURL
			src["TranscodingSubProtocol"] = "hls"
			src["TranscodingContainer"] = "ts"
			src["TranscodingMimeType"] = "application/x-mpegURL"
		}
		out = append(out, src)
	}
	return out
}

func (s *Server) embyResolveStreamFile(w http.ResponseWriter, r *http.Request, id string) string {
	hp := ""
	q := r.URL.Query()
	ms := strings.TrimSpace(q.Get("MediaSourceId"))
	if strings.HasPrefix(id, "ep_") {
		pub, fid, ok := embyParseEpisodeID(id)
		if !ok {
			writeErr(w, 404, "not found")
			return ""
		}
		if s.denyItemAccess(w, r, pub, true) {
			return ""
		}
		all, _ := s.embyEpisodeFilesForID(r, pub, fid)
		if len(all) == 0 {
			writeErr(w, 404, "no source")
			return ""
		}
		target := all[0]
		if ms != "" {
			if want, _ := strconv.ParseInt(ms, 10, 64); want > 0 {
				for _, ef := range all {
					if mapInt64Must(ef.file, "id") == want {
						target = ef
						break
					}
				}
			}
		}
		if s.denyItemAccess(w, r, mapStr(target.item, "public_id"), true) {
			return ""
		}
		hp = mapStr(target.file, "host_path")
	} else {
		pub := id
		if strings.HasPrefix(id, "mv_") {
			pub = strings.TrimPrefix(id, "mv_")
		}
		if s.denyItemAccess(w, r, pub, true) {
			return ""
		}
		row := s.embyRowByPublic(pub)
		if row == nil {
			writeErr(w, 404, "not found")
			return ""
		}
		itemID := mapInt64Must(row, "id")
		fid := int64(0)
		if ms != "" {
			fid, _ = strconv.ParseInt(ms, 10, 64)
		}
		if fid > 0 {
			if rows := s.catQueryMaps("select host_path from media_file where id=? and item_id=? limit 1", fid, itemID); len(rows) > 0 {
				hp = mapStr(rows[0], "host_path")
			}
		}
		if hp == "" {
			if rows := s.catQueryMaps("select host_path from media_file where item_id=? order by is_primary desc, id limit 1", itemID); len(rows) > 0 {
				hp = mapStr(rows[0], "host_path")
			}
		}
	}
	if hp == "" {
		writeErr(w, 404, "no source")
	}
	return hp
}

func (s *Server) embyStream(w http.ResponseWriter, r *http.Request, id string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	hp := s.embyResolveStreamFile(w, r, id)
	if hp == "" {
		return
	}
	if strings.HasSuffix(strings.ToLower(hp), ".strm") {
		u := readStrm(hp)
		if u == "" {
			writeErr(w, 404, "empty strm")
			return
		}
		r2 := r.Clone(context.WithValue(r.Context(), mediaURLTrustKey{}, true))
		r2.URL = &url.URL{Path: "/api/emby/media", RawQuery: url.Values{"u": {u}}.Encode()}
		s.handleEmbyMedia(w, r2)
		return
	}
	r2 := r.Clone(r.Context())
	r2.URL = &url.URL{Path: "/api/local/stream", RawQuery: url.Values{"p": {hp}}.Encode()}
	s.handleLocalStream(w, r2)
}

// embyTranscode converts the selected source to H.264/AAC fragmented MP4 for
// clients whose DeviceProfile cannot direct-play the original codec.

func (s *Server) embyTranscode(w http.ResponseWriter, r *http.Request, id string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	hp := s.embyResolveStreamFile(w, r, id)
	if hp == "" {
		return
	}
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
	start := 0.0
	q := r.URL.Query()
	if v := strings.TrimSpace(q.Get("StartTimeTicks")); v != "" {
		if ticks, err := strconv.ParseInt(v, 10, 64); err == nil && ticks > 0 {
			start = float64(ticks) / 1e7
		}
	} else if v := strings.TrimSpace(q.Get("start")); v != "" {
		start, _ = strconv.ParseFloat(v, 64)
	}
	args := []string{"-hide_banner", "-loglevel", "error"}
	if start > 0 {
		args = append(args, "-ss", fmt.Sprintf("%.3f", start))
	}
	if isURL {
		args = append(args, "-user_agent", cdnUA, "-reconnect", "1", "-reconnect_streamed", "1", "-reconnect_delay_max", "2")
	}
	release, ok := s.acquireFFmpegSlot()
	if !ok {
		writeErr(w, http.StatusServiceUnavailable, "服务器繁忙，请稍后再试")
		return
	}
	defer release()
	args = append(args, "-i", input,
		"-map", "0:v:0", "-map", "0:a:0?",
		"-c:v", "libx264", "-preset", "ultrafast", "-crf", "26", "-pix_fmt", "yuv420p",
		"-g", "50",
		"-vf", "setpts=PTS-STARTPTS,scale='min(1920,iw)':-2",
		"-af", "asetpts=PTS-STARTPTS",
		"-c:a", "aac", "-b:a", "128k", "-ar", "48000", "-ac", "2",
		"-movflags", "frag_keyframe+empty_moov+default_base_moof",
		"-f", "mp4", "pipe:1")
	cmd := exec.CommandContext(r.Context(), ffmpegBin(), args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if err := cmd.Start(); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(200)
	fl, _ := w.(http.Flusher)
	buf := make([]byte, 64*1024)
	for {
		n, rerr := stdout.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				break
			}
			if fl != nil {
				fl.Flush()
			}
		}
		if rerr != nil {
			break
		}
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
}
