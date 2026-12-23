package server

import (
	"mma/internal/store"
	"os"
	"strings"
	"time"
)

// ---- MDC feature detection ----

func (s *Server) mdcDetect() map[string]bool {
	dbOK := false
	if db, err := s.mdcDB(); err == nil {
		var one int
		if db.QueryRow("select 1 from task limit 1").Scan(&one) == nil {
			dbOK = true
		}
	}
	apiOK := false
	if resp, err := s.httpGet(s.cfgSnap().MdcAPI+"/api/tasks?limit=1", 1200*time.Millisecond, nil); err == nil {
		apiOK = resp.StatusCode == 200
		resp.Body.Close()
	}
	return map[string]bool{"db": dbOK, "api": apiOK, "ok": dbOK && apiOK}
}

// resolveFeatures applies the precedence env MMA_MDC > config features.mdc > auto detection.
func (s *Server) resolveFeatures() map[string]any {
	cfg := s.cfgStore.Load()
	env := strings.ToLower(strings.TrimSpace(os.Getenv("MMA_MDC")))
	det := s.mdcDetect()
	var val *bool
	src := "auto"
	switch env {
	case "1", "true", "on", "yes":
		v := true
		val, src = &v, "env"
	case "0", "false", "off", "no":
		v := false
		val, src = &v, "env"
	default:
		if fm := store.AsMap(cfg["features"]); fm != nil {
			if b, ok := fm["mdc"].(bool); ok {
				v := b
				val, src = &v, "config"
			}
		}
	}
	var reason string
	if val == nil {
		v := det["ok"]
		val = &v
		if v {
			reason = "检测到 MDCNG（db + 9207 可用）"
		} else if !det["db"] {
			reason = "未找到 mdc_ng.db"
		} else {
			reason = "MDC 后端 9207 不可达"
		}
	} else if src == "env" {
		reason = "由环境变量 MMA_MDC 指定"
	} else {
		reason = "由配置文件指定"
	}
	s.setFeatures(Features{Mdc: *val, Source: src, Detected: det, Reason: reason})
	return s.featuresInfo()
}

func (s *Server) featuresInfo() map[string]any {
	libs := s.getLibraries()
	embyDBOK := s.embyDBOk()
	mediaRoots := []map[string]any{}
	for _, d := range s.cfgSnap().Disks {
		if store.DirExists(d.Host) {
			mediaRoots = append(mediaRoots, map[string]any{"name": d.Name, "path": d.Host})
		}
	}
	for _, m := range s.cfgSnap().PathMap {
		h := strings.TrimRight(m.Host, "/")
		if store.DirExists(h) && !containsPath(mediaRoots, h) {
			seg := h
			if i := strings.LastIndex(h, "/"); i >= 0 && h[i+1:] != "" {
				seg = h[i+1:]
			}
			if seg == "" {
				seg = h
			}
			mediaRoots = append(mediaRoots, map[string]any{"name": seg, "path": h})
		}
	}
	f := s.featuresSnapshot()
	embyUp := false
	if embyDBOK {
		embyUp = s.embyUp()
	}
	folder, emby, local := 0, 0, 0
	for _, l := range libs {
		switch l.Source {
		case "folder":
			folder++
		case "local":
			local++
			folder++
		case "emby":
			emby++
		}
	}
	watchEnabled := false
	if c := s.ensureCatalog(); c != nil {
		watchEnabled = c.watchRunning()
	}
	cfg := s.cfgStore.Load()
	return map[string]any{
		"lib_card_fields": store.PyStr(cfg["lib_card_fields"]),
		"version":         s.cfgSnap().Version, "mdc": f.Mdc, "mdc_source": f.Source,
		"mdc_detected": f.Detected, "mdc_reason": f.Reason,
		"emby": embyDBOK, "emby_db": embyDBOK, "emby_url": s.cfgSnap().EmbyURL,
		"emby_up": embyUp, "emby_db_path": s.cfgSnap().EmbyDB,
		"config_file": s.cfgSnap().ConfigFile, "progress_file": s.cfgSnap().ProgressFile,
		"data_dir": s.cfgSnap().DataDir, "libraries": len(libs),
		"libraries_folder": folder, "libraries_emby": emby, "libraries_local": local,
		"watch_enabled": watchEnabled,
		"first_run":     len(libs) == 0, "media_roots": mediaRoots,
		"path_map": s.pathMapJSON(),
	}
}

func containsPath(list []map[string]any, p string) bool {
	for _, x := range list {
		if x["path"] == p {
			return true
		}
	}
	return false
}

func (s *Server) pathMapJSON() []map[string]any {
	out := make([]map[string]any, 0, len(s.cfgSnap().PathMap))
	for _, m := range s.cfgSnap().PathMap {
		out = append(out, map[string]any{"container": m.Container, "host": m.Host})
	}
	return out
}
