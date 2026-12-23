package server

import (
	"context"
	"crypto/sha1"
	"fmt"
	"io"
	"mma/internal/store"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

func (s *Server) catalogShotFiles(pub string) []string {
	it := s.catItemByPublic(pub)
	if it == nil {
		return nil
	}
	files := s.catQueryMaps("select host_path from media_file where item_id=? order by is_primary desc, id limit 1", mapInt64Must(it, "id"))
	if len(files) == 0 {
		return nil
	}
	folder := filepath.Dir(mapStr(files[0], "host_path"))
	parent := filepath.Dir(folder)
	// 剧集条目的媒体文件常在 Season 子目录：只取剧集根目录的 fanart/backdrop，
	// 不把每集缩略图（S01E01-thumb.jpg）全当成剧照。
	if mapInt64Must(it, "season_no") > 0 && isSeasonFolderName(filepath.Base(folder)) && parent != folder && store.DirExists(parent) {
		folder = parent
		parent = filepath.Dir(folder)
	}
	dirs := []string{folder}
	if parent != folder && store.DirExists(parent) {
		if store.FileExists(filepath.Join(parent, "tvshow.nfo")) || store.FileExists(filepath.Join(parent, "fanart.jpg")) {
			dirs = append(dirs, parent)
		}
	}
	// Emby 风格额外剧照目录（extrafanart 等）：里面的图片全部当作剧照。
	extra := []string{"extrafanart", "backdrops", "stills", "screenshots", "extrathumbs", "thumbs"}
	extraDirs := map[string]bool{}
	for _, base := range []string{folder, parent} {
		if base == "" {
			continue
		}
		for _, sub := range extra {
			d := filepath.Join(base, sub)
			if store.DirExists(d) && !extraDirs[d] {
				extraDirs[d] = true
				dirs = append(dirs, d)
			}
		}
	}
	out := []string{}
	seen := map[[20]byte]bool{}
	for _, dir := range dirs {
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		names := []string{}
		for _, e := range ents {
			if e.IsDir() {
				continue
			}
			lf := strings.ToLower(e.Name())
			if !(strings.HasSuffix(lf, ".jpg") || strings.HasSuffix(lf, ".jpeg") || strings.HasSuffix(lf, ".png") || strings.HasSuffix(lf, ".webp")) {
				continue
			}
			if extraDirs[dir] {
				names = append(names, e.Name())
				continue
			}
			for _, k := range []string{"fanart", "backdrop", "thumb", "shot", "still", "scene", "screenshot"} {
				if strings.Contains(lf, k) {
					names = append(names, e.Name())
					break
				}
			}
		}
		sort.Strings(names)
		for _, n := range names {
			full := filepath.Join(dir, n)
			if h, ok := fileSHA1(full); ok {
				if seen[h] {
					continue // 跳过内容完全相同的重复剧照（如 poster/fanart/thumb 同一张图）
				}
				seen[h] = true
			}
			out = append(out, full)
		}
	}
	if len(out) > 24 {
		out = out[:24]
	}
	return out
}

func fileSHA1(path string) ([20]byte, bool) {
	var sum [20]byte
	f, err := os.Open(path)
	if err != nil {
		return sum, false
	}
	defer f.Close()
	h := sha1.New()
	if _, err := io.Copy(h, f); err != nil {
		return sum, false
	}
	copy(sum[:], h.Sum(nil))
	return sum, true
}

const shotFrameCount = 4

func (s *Server) shotGenSlot() func() {
	s.shotGenMu.Lock()
	if s.shotGenSem == nil {
		s.shotGenSem = make(chan struct{}, 2)
	}
	sem := s.shotGenSem
	s.shotGenMu.Unlock()
	sem <- struct{}{}
	return func() { <-sem }
}

// catalogShotFrameFile returns a cached video-frame still for pub at slot k,
// extracting it with ffmpeg on first use. Returns "" when unavailable.
func (s *Server) catalogShotFrameFile(pub string, k int) string {
	if pub == "" || k < 0 || k >= shotFrameCount {
		return ""
	}
	base := s.cfgSnap().DataDir
	if base == "" {
		base = os.TempDir()
	}
	dir := filepath.Join(base, "shots")
	cache := filepath.Join(dir, fmt.Sprintf("%s_%d.jpg", pub, k))
	if st, err := os.Stat(cache); err == nil && st.Size() > 0 {
		return cache
	}
	it := s.catItemByPublic(pub)
	if it == nil {
		return ""
	}
	files := s.catQueryMaps("select id, host_path from media_file where item_id=? order by is_primary desc, id limit 1", mapInt64Must(it, "id"))
	if len(files) == 0 {
		return ""
	}
	fid := mapInt64Must(files[0], "id")
	hp := mapStr(files[0], "host_path")
	if hp == "" || !store.FileExists(hp) {
		return ""
	}
	input := hp
	isStrm := strings.HasSuffix(strings.ToLower(hp), ".strm")
	if isStrm {
		input = readStrm(hp)
		if input == "" {
			return ""
		}
	}
	info := s.mediaProbeCached(fid, hp)
	if isStrm {
		info = s.mediaProbeStrmCached(fid, hp)
	}
	if info.DurationMs <= 0 {
		return ""
	}
	sec := float64(info.DurationMs) / 1000.0 * float64(k+1) / float64(shotFrameCount+1)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return ""
	}
	release := s.shotGenSlot()
	defer release()
	if st, err := os.Stat(cache); err == nil && st.Size() > 0 {
		return cache
	}
	tmp := fmt.Sprintf("%s.tmp%d.jpg", cache, time.Now().UnixNano())
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpegBin(), "-hide_banner", "-loglevel", "error",
		"-ss", strconv.FormatFloat(sec, 'f', 3, 64), "-i", input,
		"-frames:v", "1", "-vf", "scale=960:-2", "-q:v", "4", "-y", tmp)
	if err := cmd.Run(); err != nil {
		_ = os.Remove(tmp)
		return ""
	}
	if st, err := os.Stat(tmp); err != nil || st.Size() == 0 {
		_ = os.Remove(tmp)
		return ""
	}
	if err := os.Rename(tmp, cache); err != nil {
		_ = os.Remove(tmp)
		return ""
	}
	return cache
}

// ---- handlers ----

func (s *Server) handleCatalogShots(w http.ResponseWriter, r *http.Request) {
	pub := r.URL.Query().Get("id")
	if s.denyItemAccess(w, r, pub, false) {
		return
	}
	files := s.catalogShotFiles(pub)
	items := []map[string]any{}
	for i, p := range files {
		items = append(items, map[string]any{"file": filepath.Base(p), "url": fmt.Sprintf("/api/emby/shot?id=%s&n=%d", urlQ(pub), i)})
	}
	it := s.catItemByPublic(pub)
	if it != nil && mapInt64Must(it, "season_no") == 0 && len(files) < shotFrameCount {
		for k := 0; k < shotFrameCount; k++ {
			items = append(items, map[string]any{
				"file":  fmt.Sprintf("frame-%d.jpg", k+1),
				"url":   fmt.Sprintf("/api/emby/shot?id=%s&n=%d", urlQ(pub), len(files)+k),
				"frame": true,
			})
		}
	}
	writeJSON(w, 200, map[string]any{"items": items, "total": len(items)})
}

func (s *Server) handleCatalogShot(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if s.denyItemAccess(w, r, q.Get("id"), false) {
		return
	}
	pub := q.Get("id")
	files := s.catalogShotFiles(pub)
	n, _ := strconv.Atoi(q.Get("n"))
	if n >= 0 && n < len(files) {
		s.serveFile(w, r, files[n])
		return
	}
	if n >= len(files) && n < len(files)+shotFrameCount {
		if p := s.catalogShotFrameFile(pub, n-len(files)); p != "" {
			s.serveFile(w, r, p)
			return
		}
	}
	writeText(w, 404, "not found")
}
