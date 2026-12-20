package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// maxConcurrentFFmpeg bounds simultaneous ffmpeg jobs (web transcode + Emby
// transcode/HLS) so a single viewer cannot exhaust the host CPU.
const maxConcurrentFFmpeg = 2

// acquireFFmpegSlot returns a release func, or ok=false when all slots are busy.
func (s *Server) acquireFFmpegSlot() (func(), bool) {
	s.transcodeMu.Lock()
	if s.transcodeSem == nil {
		s.transcodeSem = make(chan struct{}, maxConcurrentFFmpeg)
	}
	sem := s.transcodeSem
	s.transcodeMu.Unlock()
	select {
	case sem <- struct{}{}:
		return func() { <-sem }, true
	default:
		s.emit("warn", "transcode", "transcode.busy", "转码并发已满，请求被拒绝", map[string]any{"max": maxConcurrentFFmpeg})
		return nil, false
	}
}

type codecInfo struct {
	vcodec string
	acodec string
	tag    string
	at     time.Time
}

var codecCache = struct {
	sync.Mutex
	m map[string]codecInfo
}{m: map[string]codecInfo{}}

func ffprobeBin() string {
	if v := strings.TrimSpace(os.Getenv("MMA_FFPROBE")); v != "" {
		return v
	}
	return "ffprobe"
}

func ffmpegBin() string {
	if v := strings.TrimSpace(os.Getenv("MMA_FFMPEG")); v != "" {
		return v
	}
	return "ffmpeg"
}

// probeMediaCodec reads video/audio codec names. .strm remote sources are not
// probed to avoid delaying player startup.
func probeMediaCodec(hostFile string) (vcodec, acodec, tag string) {
	if hostFile == "" || strings.HasSuffix(strings.ToLower(hostFile), ".strm") {
		return "", "", ""
	}
	key := hostFile
	if st, err := os.Stat(hostFile); err == nil {
		key = fmt.Sprintf("%s|%d|%d", hostFile, st.Size(), st.ModTime().Unix())
	}
	codecCache.Lock()
	if c, ok := codecCache.m[key]; ok && time.Since(c.at) < 10*time.Minute {
		codecCache.Unlock()
		return c.vcodec, c.acodec, c.tag
	}
	codecCache.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffprobeBin(), "-v", "error", "-show_entries", "stream=codec_type,codec_name,codec_tag_string", "-of", "json", hostFile)
	out, err := cmd.Output()
	info := codecInfo{at: time.Now()}
	if err == nil {
		var res struct {
			Streams []struct {
				CodecType      string `json:"codec_type"`
				CodecName      string `json:"codec_name"`
				CodecTagString string `json:"codec_tag_string"`
			} `json:"streams"`
		}
		if json.Unmarshal(out, &res) == nil {
			for _, st := range res.Streams {
				if st.CodecType == "video" && info.vcodec == "" {
					info.vcodec = st.CodecName
					info.tag = st.CodecTagString
				}
				if st.CodecType == "audio" && info.acodec == "" {
					info.acodec = st.CodecName
				}
			}
		}
	}
	codecCache.Lock()
	if len(codecCache.m) > 500 {
		codecCache.m = map[string]codecInfo{}
	}
	codecCache.m[key] = info
	codecCache.Unlock()
	return info.vcodec, info.acodec, info.tag
}

func (s *Server) transcodeSource(r *http.Request) (input string, isURL bool, err error) {
	q := r.URL.Query()
	if lib := strings.TrimSpace(q.Get("lib")); lib != "" {
		_, _, _, _, it, ok := s.folderLibLookup(lib, q.Get("rel"))
		if !ok || it == nil {
			return "", false, errors.New("未找到该条目")
		}
		hp := it.Path
		folder := it.Folder
		if vf := q.Get("ver"); vf != "" {
			cand := filepath.Join(folder, filepath.Base(vf))
			if fileExists(cand) {
				hp = cand
			}
		}
		if hp == "" || !fileExists(hp) {
			return "", false, errors.New("文件不存在")
		}
		if strings.HasSuffix(strings.ToLower(hp), ".strm") {
			u := readStrm(hp)
			if u == "" {
				return "", false, errors.New("strm 为空")
			}
			return u, true, nil
		}
		return hp, false, nil
	}
	pub := q.Get("id")
	ver := q.Get("ver")
	hp := ""
	if s.catUsable() != nil {
		hp = s.catHostFile(pub, ver)
	}
	if hp == "" {
		row := s.itemRow(pub)
		if row == nil {
			return "", false, errors.New("item not found")
		}
		hp = s.mediaHostFile(mapStr(row, "Path"))
		if ver != "" {
			cand := filepath.Join(filepath.Dir(hp), filepath.Base(ver))
			if fileExists(cand) {
				hp = cand
			}
		}
	}
	if hp == "" {
		return "", false, errors.New("no file")
	}
	if strings.HasSuffix(strings.ToLower(hp), ".strm") {
		u := readStrm(hp)
		if u == "" {
			return "", false, errors.New("strm 为空")
		}
		return u, true, nil
	}
	if !fileExists(hp) {
		return "", false, errors.New("文件不存在")
	}
	return hp, false, nil
}

// handleTranscode converts any codec to H.264/AAC fragmented MP4 as a browser fallback.
func (s *Server) handleTranscode(w http.ResponseWriter, r *http.Request) {
	if u := currentAuthUser(r); u != nil && !u.IsAdmin && !u.IsOwner {
		q := r.URL.Query()
		lib := strings.TrimSpace(q.Get("lib"))
		if lib == "" {
			if it := s.catItemByPublic(q.Get("id")); it != nil {
				lib = mapStr(it, "lib")
			}
		}
		if lib == "" || !s.canPlayLibrary(u, lib) {
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "forbidden"})
			return
		}
	}
	input, isURL, err := s.transcodeSource(r)
	if err != nil {
		writeJSON(w, 404, map[string]any{"error": err.Error()})
		return
	}
	release, ok := s.acquireFFmpegSlot()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "服务器繁忙，请稍后再试"})
		return
	}
	defer release()
	start, _ := strconv.ParseFloat(r.URL.Query().Get("start"), 64)
	args := []string{"-hide_banner", "-loglevel", "error"}
	if start > 0 {
		args = append(args, "-ss", fmt.Sprintf("%.3f", start))
	}
	if isURL {
		if ua := r.Header.Get("User-Agent"); ua != "" {
			args = append(args, "-user_agent", ua)
		}
		args = append(args, "-reconnect", "1", "-reconnect_streamed", "1", "-reconnect_delay_max", "2")
	}
	args = append(args, "-i", input,
		"-map", "0:v:0", "-map", "0:a:0?",
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "23", "-pix_fmt", "yuv420p",
		"-vf", "scale='min(1920,iw)':-2",
		"-c:a", "aac", "-b:a", "128k", "-ac", "2",
		"-movflags", "frag_keyframe+empty_moov+default_base_moof",
		"-f", "mp4", "pipe:1")
	ctx := r.Context()
	cmd := exec.CommandContext(ctx, ffmpegBin(), args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	if err := cmd.Start(); err != nil {
		writeJSON(w, 500, map[string]any{"error": "ffmpeg: " + err.Error()})
		return
	}
	defer func() {
		_ = cmd.Wait()
	}()
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-MMA-Transcode", "1")
	w.WriteHeader(200)
	_, _ = io.Copy(w, stdout)
}
