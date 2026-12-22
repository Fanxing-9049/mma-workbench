package server

import (
	"errors"
	"fmt"
	"io"
	"mma/internal/media"
	"mma/internal/store"
	"net/http"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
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

func ffprobeBin() string { return media.FFprobeBin() }

func ffmpegBin() string { return media.FFmpegBin() }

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
			if store.FileExists(cand) {
				hp = cand
			}
		}
		if hp == "" || !store.FileExists(hp) {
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
			if store.FileExists(cand) {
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
	if !store.FileExists(hp) {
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
		writeErr(w, 404, err.Error())
		return
	}
	release, ok := s.acquireFFmpegSlot()
	if !ok {
		writeErr(w, http.StatusServiceUnavailable, "服务器繁忙，请稍后再试")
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
		"-c:v", "libx264", "-preset", "ultrafast", "-crf", "26", "-pix_fmt", "yuv420p",
		"-g", "48", "-keyint_min", "48", "-sc_threshold", "0", "-tune", "zerolatency",
		"-vf", "setpts=PTS-STARTPTS,scale='min(1920,iw)':-2",
		"-c:a", "aac", "-b:a", "128k", "-ar", "48000", "-ac", "2",
		"-movflags", "frag_keyframe+empty_moov+default_base_moof",
		"-flush_packets", "1",
		"-f", "mp4", "pipe:1")
	ctx := r.Context()
	cmd := exec.CommandContext(ctx, ffmpegBin(), args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if err := cmd.Start(); err != nil {
		writeErr(w, 500, "ffmpeg: "+err.Error())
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
