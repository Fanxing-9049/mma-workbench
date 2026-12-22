package server

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"mma/internal/store"
)

// catalogFileThumbFile returns a cached 16:9 thumbnail frame for one media
// file of an item, extracting it with ffmpeg on first use. Returns "" when
// unavailable.
func (s *Server) catalogFileThumbFile(pub string, fid int64) string {
	if pub == "" || fid <= 0 {
		return ""
	}
	it := s.catItemByPublic(pub)
	if it == nil {
		return ""
	}
	base := s.cfg.DataDir
	if base == "" {
		base = os.TempDir()
	}
	dir := filepath.Join(base, "shots")
	cache := filepath.Join(dir, fmt.Sprintf("%s_f%d.jpg", pub, fid))
	if st, err := os.Stat(cache); err == nil && st.Size() > 0 {
		return cache
	}
	files := s.catQueryMaps("select id, host_path from media_file where id=? and item_id=? limit 1", fid, mapInt64Must(it, "id"))
	if len(files) == 0 {
		return ""
	}
	hp := mapStr(files[0], "host_path")
	if hp == "" || !store.FileExists(hp) {
		return ""
	}
	if lt := localEpisodeThumb(hp); lt != "" {
		return lt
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
	sec := float64(info.DurationMs) / 1000.0 * 0.25
	if sec < 5 {
		sec = 5
	}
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
		"-frames:v", "1", "-vf", "scale=640:-2", "-q:v", "4", "-y", tmp)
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

func (s *Server) handleCatalogEpThumb(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	pub := q.Get("id")
	if s.denyItemAccess(w, r, pub, false) {
		return
	}
	fid, _ := strconv.ParseInt(q.Get("fid"), 10, 64)
	if p := s.catalogFileThumbFile(pub, fid); p != "" {
		s.serveFile(w, r, p)
		return
	}
	writeText(w, 404, "not found")
}

// localEpisodeThumb finds a scraped per-episode image next to the media file:
// "<stem>-thumb.jpg" (Emby/Kodi convention), "<stem>.jpg", or "<stem>-poster.jpg".
func localEpisodeThumb(hostPath string) string {
	dir := filepath.Dir(hostPath)
	base := filepath.Base(hostPath)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	exts := []string{".jpg", ".jpeg", ".png", ".webp"}
	for _, suf := range []string{"-thumb", "", "-poster", "-still"} {
		for _, ext := range exts {
			p := filepath.Join(dir, stem+suf+ext)
			if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Size() > 0 {
				return p
			}
		}
	}
	// Case-insensitive fallback scan of the directory.
	ents, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	low := strings.ToLower(stem)
	for _, suf := range []string{"-thumb", "", "-poster", "-still"} {
		for _, ext := range exts {
			want := low + suf + ext
			for _, e := range ents {
				if e.IsDir() {
					continue
				}
				if strings.ToLower(e.Name()) == want {
					p := filepath.Join(dir, e.Name())
					if st, err := os.Stat(p); err == nil && st.Size() > 0 {
						return p
					}
				}
			}
		}
	}
	return ""
}
