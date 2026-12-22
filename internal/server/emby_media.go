package server

import (
	nfopkg "mma/internal/nfo"
	"mma/internal/store"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

func (s *Server) embyDetail(iid string) map[string]any {
	if !s.embyDBOk() {
		return map[string]any{"error": "未配置 Emby 数据库（library.db），请使用文件夹库或配置 MMA_EMBY_DB"}
	}
	row := s.itemRow(iid)
	if row == nil {
		return map[string]any{"error": "not found"}
	}
	p := mapStr(row, "Path")
	hp := s.mediaHostFile(p)
	folder := pyDirname(hp)
	nfo := map[string]any{}
	if folder != "" {
		nfo = nfopkg.NfoFull(folder)
	}
	imgs := s.imagesLocal(row)
	plot := strings.TrimSpace(mapStr(row, "Overview"))
	if plot == "" {
		plot = orEmpty(nfo["plot"])
	}
	if plot == "" {
		plot = orEmpty(nfo["outline"])
	}
	plot = store.CleanPlot(plot)
	var year any = row["ProductionYear"]
	if !pyTruthy(year) {
		if ny := orEmpty(nfo["year"]); ny != "" && isDigits(ny) {
			year = ny
		} else {
			year = ""
		}
	}
	premiere := orEmpty(nfo["premiered"])
	if pd := row["PremiereDate"]; pd != nil {
		switch t := pd.(type) {
		case int64:
			if t != 0 {
				premiere = time.Unix(t, 0).Format("2006-01-02")
			}
		case float64:
			if t != 0 {
				premiere = time.Unix(int64(t), 0).Format("2006-01-02")
			}
		}
	}
	backdrop := ""
	if imgs["Backdrop"] != "" || nfopkg.FindArt(folder, []string{"fanart", "backdrop", "thumb"}) != "" {
		backdrop = "/api/emby/image?id=" + iid + "&kind=backdrop"
	}
	name := mapStr(row, "Name")
	if name == "" {
		name = orEmpty(nfo["title"])
	}
	tags, genres, actors := nfoList(nfo, "tags"), nfoList(nfo, "genres"), nfoList(nfo, "actors")
	return map[string]any{
		"id": iid, "name": name, "lib": s.embyLibName(p), "plot": plot,
		"year": year, "premiere": premiere, "studio": orEmpty(nfo["studio"]),
		"runtime": orEmpty(nfo["runtime"]), "num": orEmpty(nfo["num"]),
		"tags": tags, "genres": genres, "actors": actors,
		"path": hp, "folder": folder,
		"poster": "/api/emby/poster?id=" + iid, "backdrop": backdrop,
		"has_nfo": len(nfo) > 0, "width": numInt(row["Width"]), "height": numInt(row["Height"]),
		"size": numInt64(row["Size"]), "versions": s.itemVersions(iid, row),
	}
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// embyPlay mirrors emby_play(iid, ver): returns a browser-playable URL plus metadata.

func (s *Server) embyPlay(iid, ver string) (map[string]any, error) {
	if !s.embyDBOk() {
		return nil, store.ErrStr("未配置 Emby 数据库（library.db），请使用文件夹库或配置 MMA_EMBY_DB")
	}
	row := s.itemRow(iid)
	if row == nil {
		return nil, store.ErrStr("item not found")
	}
	baseHost := s.mediaHostFile(mapStr(row, "Path"))
	hostFile := baseHost
	if ver != "" {
		cand := filepath.Join(pyDirname(baseHost), pyBasename(ver))
		if store.FileExists(cand) {
			hostFile = cand
		}
	}
	src := s.srcForHostfile(hostFile)
	if src == "" {
		return nil, store.ErrStr("没有可播放的源: " + mapStr(row, "Path"))
	}
	up := s.embyUp()
	codec, acodec, msid, session := "", "", "", ""
	width := numInt(row["Width"])
	height := numInt(row["Height"])
	dur := numInt64(row["RunTimeTicks"])
	container := strings.TrimSpace(mapStr(row, "Container"))
	if container == "" {
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(hostFile)), ".")
		if ext == "strm" {
			ext = ""
		}
		container = ext
	}
	var embyPos int64
	if up {
		func() {
			defer func() { recover() }()
			uid := s.embyUserID()
			body := map[string]any{"DeviceProfile": map[string]any{
				"MaxStreamingBitrate": 120000000,
				"DirectPlayProfiles": []any{map[string]any{"Container": "mp4,m4v,ts,mkv,webm", "Type": "Video",
					"VideoCodec": "h264,hevc,vp9,av1", "AudioCodec": "aac,mp3,opus,flac"}},
				"TranscodingProfiles": []any{map[string]any{"Container": "ts", "Type": "Video", "VideoCodec": "h264",
					"AudioCodec": "aac", "Protocol": "hls"}},
			}}
			_, d, err := s.embyJSON("POST", "/Items/"+iid+"/PlaybackInfo", url.Values{"UserId": {uid}}, body, 6*time.Second)
			if err != nil {
				return
			}
			dm, _ := d.(map[string]any)
			ms := map[string]any{}
			if arr, ok := dm["MediaSources"].([]any); ok && len(arr) > 0 {
				ms, _ = arr[0].(map[string]any)
			}
			if ms == nil {
				ms = map[string]any{}
			}
			streams, _ := ms["MediaStreams"].([]any)
			v, a := map[string]any{}, map[string]any{}
			for _, st := range streams {
				sm, _ := st.(map[string]any)
				if sm == nil {
					continue
				}
				if sm["Type"] == "Video" && len(v) == 0 {
					v = sm
				}
				if sm["Type"] == "Audio" && len(a) == 0 {
					a = sm
				}
			}
			codec = orEmpty(v["Codec"])
			acodec = orEmpty(a["Codec"])
			if width == 0 {
				width = numInt(v["Width"])
			}
			if height == 0 {
				height = numInt(v["Height"])
			}
			if container == "" {
				container = orEmpty(ms["Container"])
			}
			msid = orEmpty(ms["Id"])
			session = orEmpty(dm["PlaySessionId"])
			if dur == 0 {
				dur = numInt64(ms["RunTimeTicks"])
			}
			if _, item, err := s.embyJSON("GET", "/Users/"+uid+"/Items/"+iid, nil, nil, 6*time.Second); err == nil {
				if im, ok := item.(map[string]any); ok {
					if ud, ok := im["UserData"].(map[string]any); ok {
						embyPos = numInt64(ud["PlaybackPositionTicks"])
					}
				}
			}
		}()
	}
	pos := s.prog.get(iid, ver)
	if pos == 0 {
		pos = embyPos
	}
	versions := s.itemVersions(iid, row)
	name := mapStr(row, "Name")
	return map[string]any{
		"ok": true, "id": iid, "name": name, "lib": s.embyLibName(mapStr(row, "Path")),
		"src": src, "codec": codec, "acodec": acodec, "width": width, "height": height,
		"container": container, "session": session, "msid": msid,
		"duration_ticks": dur, "position_ticks": pos, "file": pyBasename(hostFile),
		"versions": versions, "offline": !up,
	}, nil
}

// embyPlaylist mirrors emby_playlist(iid, limit=60): same series prefix in the same library.

func (s *Server) embyPlaylist(iid string) map[string]any {
	if !s.embyDBOk() {
		return map[string]any{"items": []any{}, "index": 0, "sid": ""}
	}
	db, err := s.embyDB()
	if err != nil {
		return map[string]any{"items": []any{}, "index": 0, "sid": ""}
	}
	rows, err := queryMaps(db, "select Name, Path from MediaItems where Id = ?", iid)
	if err != nil || len(rows) == 0 {
		return map[string]any{"items": []any{}, "index": 0, "sid": s.embyServerID()}
	}
	name := mapStr(rows[0], "Name")
	path := mapStr(rows[0], "Path")
	m := playlistPrefixRe.FindStringSubmatch(name)
	libs := s.embyPageLibraries()
	var lib *Library
	for i := range libs {
		if strings.HasPrefix(path, strings.TrimRight(libs[i].Path, "/")+"/") {
			lib = &libs[i]
			break
		}
	}
	if m != nil && lib != nil {
		pre := m[1] + "-"
		pathPat := strings.TrimRight(lib.Path, "/") + "/%"
		cntRows, cerr := queryMaps(db, "select count(*) as n from MediaItems where type=5 and Path like ? and Name like ?", pathPat, pre+"%")
		total := 0
		if cerr == nil && len(cntRows) > 0 {
			total = int(mapInt64Must(cntRows[0], "n"))
		}
		posRows, perr := queryMaps(db, "select count(*) as n from MediaItems where type=5 and Path like ? and Name like ? and (Name < ? or (Name = ? and Id < ?))",
			pathPat, pre+"%", name, name, iid)
		pos := -1
		if perr == nil && len(posRows) > 0 {
			pos = int(mapInt64Must(posRows[0], "n"))
		}
		if total > 0 && pos >= 0 && pos < total {
			start := pos - 60/3
			if start < 0 {
				start = 0
			}
			if start+60 > total {
				start = total - 60
				if start < 0 {
					start = 0
				}
			}
			rows, err := queryMaps(db, "select Id, Name from MediaItems where type=5 and Path like ? and Name like ? order by Name, Id limit 60 offset ?",
				pathPat, pre+"%", start)
			if err == nil && len(rows) > 0 {
				items := make([]map[string]any, 0, len(rows))
				for _, x := range rows {
					items = append(items, map[string]any{"id": mapStr(x, "Id"), "name": mapStr(x, "Name")})
				}
				idx := pos - start
				if idx < 0 || idx >= len(items) || items[idx]["id"] != iid {
					idx = -1
					for i, x := range items {
						if x["id"] == iid {
							idx = i
							break
						}
					}
				}
				if idx >= 0 {
					return map[string]any{"items": items, "index": idx, "sid": s.embyServerID()}
				}
			}
		}
	}
	return map[string]any{"items": []any{map[string]any{"id": iid, "name": name}}, "index": 0, "sid": s.embyServerID()}
}

// ---- Emby overview / items ----
