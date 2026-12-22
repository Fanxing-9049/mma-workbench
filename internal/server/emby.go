package server

import (
	"database/sql"
	"encoding/json"
	nfopkg "mma/internal/nfo"
	"mma/internal/store"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Version describes one playable variant (file or strm) of an Emby item.
type Version struct {
	ID      string `json:"id"`
	File    string `json:"file"`
	Label   string `json:"label"`
	Kind    string `json:"kind"`
	Size    int64  `json:"size"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Current bool   `json:"current"`
}

type homeLatestCache struct {
	at    time.Time
	ts    float64
	sid   string
	items []map[string]any
}

type homeLibCache struct {
	t     time.Time
	items []map[string]any
}

type homeMdcCache struct {
	at    time.Time
	ts    float64
	items []map[string]any
}

type verCacheEntry struct {
	at       time.Time
	seq      int64
	versions []Version
}

type embyOverviewCache struct {
	data map[string]any
}

func unixFloat(t time.Time) float64 {
	return float64(t.UnixNano()) / 1e9
}

func numInt(v any) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case int64:
		return int(t)
	case int:
		return t
	case json.Number:
		n, _ := t.Int64()
		return int(n)
	}
	return 0
}

func numInt64(v any) int64 {
	switch t := v.(type) {
	case float64:
		return int64(t)
	case int64:
		return t
	case int:
		return int64(t)
	case json.Number:
		n, _ := t.Int64()
		return n
	}
	return 0
}

// ---- Emby auth / API helpers ----

func (s *Server) embyToken() string {
	s.embyTokenMu.Lock()
	defer s.embyTokenMu.Unlock()
	if s.embyTokenSet && time.Since(s.embyTokenAt) < 600*time.Second {
		return s.embyTokenV
	}
	tok := ""
	if db, err := s.openRO(s.cfg.PsDB); err == nil {
		var v sql.NullString
		if err := db.QueryRow("select value from settings where key='emby_api_key'").Scan(&v); err == nil && v.Valid {
			tok = v.String
		}
	}
	s.embyTokenV, s.embyTokenAt, s.embyTokenSet = tok, time.Now(), true
	return tok
}

// embyUp probes /System/Info with a 2s timeout, cached for 30s.

func (s *Server) embyUp() bool {
	if s.cfg.NoEmby {
		return false
	}
	s.embyUpMu.Lock()
	defer s.embyUpMu.Unlock()
	if s.embyUpSet && time.Since(s.embyUpAt) < 30*time.Second {
		return s.embyUpV
	}
	ok := false
	if _, _, err := s.embyAPI("GET", "/System/Info", nil, nil, 2*time.Second); err == nil {
		ok = true
	}
	s.embyUpV, s.embyUpAt, s.embyUpSet = ok, time.Now(), true
	return ok
}

func (s *Server) embyServerID() string {
	if s.cfg.NoEmby {
		return ""
	}
	s.embySIDMu.Lock()
	defer s.embySIDMu.Unlock()
	if s.embySIDV != "" {
		return s.embySIDV
	}
	if s.embySIDSet && time.Since(s.embySIDAt) < 30*time.Second {
		return ""
	}
	v := ""
	if _, d, err := s.embyJSON("GET", "/System/Info", nil, nil, 2*time.Second); err == nil {
		if m, ok := d.(map[string]any); ok {
			v = orEmpty(m["Id"])
		}
	}
	s.embySIDV, s.embySIDAt, s.embySIDSet = v, time.Now(), true
	return v
}

func (s *Server) embyUserID() string {
	s.embyUIDMu.Lock()
	defer s.embyUIDMu.Unlock()
	if s.embyUIDV != "" {
		return s.embyUIDV
	}
	if _, d, err := s.embyJSON("GET", "/Users", nil, nil, 10*time.Second); err == nil {
		if arr, ok := d.([]any); ok && len(arr) > 0 {
			if m, ok := arr[0].(map[string]any); ok {
				s.embyUIDV = orEmpty(m["Id"])
			}
		}
	}
	return s.embyUIDV
}

// embyUserToken reads the active user session token from authentication.db
// (API keys cannot report playback progress).

func (s *Server) embyUserToken() string {
	s.embyUTokMu.Lock()
	defer s.embyUTokMu.Unlock()
	if s.embyUTokSet && time.Since(s.embyUTokAt) < 60*time.Second {
		return s.embyUTokV
	}
	tok := ""
	if db, err := s.openRO(s.cfg.EmbyAuthDB); err == nil {
		var v sql.NullString
		if err := db.QueryRow("select AccessToken from Tokens_2 where UserId=1 and IsActive=1 order by DateLastActivityInt desc limit 1").Scan(&v); err == nil && v.Valid {
			tok = v.String
		}
	}
	if tok == "" {
		tok = s.embyToken()
	}
	s.embyUTokV, s.embyUTokAt, s.embyUTokSet = tok, time.Now(), true
	return tok
}

// ---- Emby DB helpers ----

func (s *Server) itemRow(iid string) map[string]any {
	db, err := s.embyDB()
	if err != nil {
		return nil
	}
	rows, err := queryMaps(db, "select Id,Name,Path,Overview,ProductionYear,PremiereDate,RunTimeTicks,Images,Width,Height,Size,Container from MediaItems where Id=?", iid)
	if err != nil || len(rows) == 0 {
		return nil
	}
	return rows[0]
}

func (s *Server) mediaHostFile(p string) string {
	if p == "" {
		return ""
	}
	if strings.HasPrefix(p, "/Media/") {
		return s.embyHost(p)
	}
	if hp := s.hostPath(p); hp != "" {
		return hp
	}
	return p
}

// imagesLocal parses Emby's Images column ("path*...*Kind|...") and keeps existing local files.

func (s *Server) imagesLocal(row map[string]any) map[string]string {
	out := map[string]string{}
	for _, seg := range strings.Split(mapStr(row, "Images"), "|") {
		parts := strings.Split(seg, "*")
		if len(parts) < 3 {
			continue
		}
		p, kind := parts[0], parts[2]
		hp := s.mediaHostFile(p)
		if hp != "" && store.FileExists(hp) {
			if _, exists := out[kind]; !exists {
				out[kind] = hp
			}
		}
	}
	return out
}

// itemVersions mirrors item_versions(iid, row): same-dir videos/strm plus same-name copies elsewhere.

func (s *Server) itemVersions(iid string, row map[string]any) []Version {
	if cp, ok := s.verC.Get(iid); ok {
		return cp
	}
	if row == nil {
		row = s.itemRow(iid)
	}
	if row == nil {
		return []Version{}
	}
	out := []Version{}
	seen := map[string]bool{}
	primaryHP := s.mediaHostFile(mapStr(row, "Path"))
	add := func(vid, hp string, w, h int, size int64, labelHint string) {
		if hp == "" {
			return
		}
		rp := store.RealPath(hp)
		if seen[rp] || !store.FileExists(rp) {
			return
		}
		seen[rp] = true
		fn := pyBasename(rp)
		lab := labelHint
		if lab == "" {
			lab = nfopkg.VerLabel(fn, w, h)
		}
		low := strings.ToLower(fn)
		if size == 0 && !strings.HasSuffix(low, ".strm") {
			size = store.FileSize(rp)
		}
		kind := "local"
		if strings.HasSuffix(low, ".strm") {
			kind = "strm"
		}
		rec := Version{ID: vid, File: fn, Label: lab, Kind: kind, Size: size, Width: w, Height: h}
		for i, ex := range out {
			if ex.Label == lab {
				if ex.Kind == "strm" && kind != "strm" {
					out[i] = rec
				}
				return
			}
		}
		out = append(out, rec)
	}
	folder := pyDirname(primaryHP)
	primaryFn := pyBasename(primaryHP)
	if folder != "" && store.DirExists(folder) {
		if ents, err := os.ReadDir(folder); err == nil {
			names := make([]string, 0, len(ents))
			for _, e := range ents {
				names = append(names, e.Name())
			}
			sort.Strings(names)
			for _, f := range names {
				if !nfopkg.HasVideoExt(f) {
					continue
				}
				var sz int64
				if f == primaryFn {
					sz, _ = mapInt64(row, "Size")
				}
				add(mapStr(row, "Id"), filepath.Join(folder, f), numInt(row["Width"]), numInt(row["Height"]), sz, "")
			}
		}
	}
	if mapStr(row, "Name") != "" && s.embyDBOk() {
		if db, err := s.embyDB(); err == nil {
			if rows, err := queryMaps(db, "select Id,Path,Width,Height,Size from MediaItems where type=5 and Name=? and Id<>?",
				mapStr(row, "Name"), mapStr(row, "Id")); err == nil {
				for _, r := range rows {
					hp := s.mediaHostFile(mapStr(r, "Path"))
					if hp == "" {
						continue
					}
					lab := nfopkg.VerLabel(hp, numInt(r["Width"]), numInt(r["Height"]))
					parent := pyBasename(pyDirname(hp))
					if parent != "" && lab == "默认" {
						lab = "默认 · " + parent
					}
					add(mapStr(r, "Id"), hp, numInt(r["Width"]), numInt(r["Height"]), numInt64(r["Size"]), lab)
				}
			}
		}
	}
	curFn := pyBasename(primaryHP)
	for i := range out {
		out[i].Current = out[i].ID == iid && out[i].File == curFn
	}
	s.verC.Put(iid, out)
	return append([]Version(nil), out...)
}
