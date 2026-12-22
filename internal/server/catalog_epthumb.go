package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"mma/internal/store"
)

// catalogFileThumbFile returns the existing per-episode image stored next to
// the media file in the local library. It never generates or copies images:
// when the library has no per-episode image it returns "" and callers fall
// back to the item poster/backdrop.
func (s *Server) catalogFileThumbFile(pub string, fid int64) string {
	if pub == "" || fid <= 0 {
		return ""
	}
	it := s.catItemByPublic(pub)
	if it == nil {
		return ""
	}
	files := s.catQueryMaps("select id, host_path, coalesce(ep_still,'') as ep_still from media_file where id=? and item_id=? limit 1", fid, mapInt64Must(it, "id"))
	if len(files) == 0 {
		return ""
	}
	hp := mapStr(files[0], "host_path")
	if hp != "" && store.FileExists(hp) {
		if p := localEpisodeThumb(hp); p != "" {
			return p
		}
	}
	if still := strings.TrimSpace(mapStr(files[0], "ep_still")); still != "" {
		p := filepath.Join(s.scrapeDataDir(), "artwork", filepath.Base(still))
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Size() > 0 {
			return p
		}
	}
	return ""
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
// "<stem>-thumb.jpg" (Emby/Kodi convention), "<stem>.jpg", "<stem>-poster.jpg",
// or "<stem>-still.jpg". Case-insensitive fallback scans the directory.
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
