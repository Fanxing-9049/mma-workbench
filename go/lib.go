package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ---------------- 进度 ----------------

var progMu sync.Mutex

func progLoad() map[string]any {
	b, err := os.ReadFile(ProgressFile)
	if err != nil {
		return map[string]any{}
	}
	var d map[string]any
	if err := json.Unmarshal(b, &d); err != nil || d == nil {
		return map[string]any{}
	}
	return d
}

func progGet(iid, ver string) int64 {
	k := iid
	if ver != "" {
		k += "|" + ver
	}
	d := progLoad()
	return intval(d[k])
}

func progSet(iid, ver string, ticks int64) {
	k := iid
	if ver != "" {
		k += "|" + ver
	}
	progMu.Lock()
	defer progMu.Unlock()
	d := progLoad()
	if ticks > 0 {
		d[k] = ticks
	} else {
		delete(d, k)
	}
	if len(d) > 3000 {
		n := 0
		for kk := range d {
			delete(d, kk)
			n++
			if n > 500 {
				break
			}
		}
	}
	b, _ := json.Marshal(d)
	_ = writeAtomic(ProgressFile, b)
}

// ---------------- 文件夹库 ----------------

func scanFolderLibrary(lib Library, limit int) map[string]any {
	if limit < 4 {
		limit = 4
	}
	if limit > 30 {
		limit = 30
	}
	root := resolveHostPath(lib.Path)
	if root == "" || !dirExists(root) {
		return map[string]any{"items": []any{}, "lib": lib.Name, "ts": float64(time.Now().Unix()), "sid": "", "error": "路径不存在: " + root}
	}
	root = strings.TrimRight(root, "/")
	if root == "" {
		root = "/"
	}
	libScanMu.Lock()
	hit, ok := libScan[root]
	libScanMu.Unlock()
	var items []map[string]any
	if ok && time.Since(hit.at) < time.Minute {
		items = hit.items
	} else {
		items = []map[string]any{}
		baseDepth := strings.Count(root, "/")
		filepath.Walk(root, func(dirpath string, info os.FileInfo, err error) error {
			if err != nil || !info.IsDir() {
				return nil
			}
			if dirpath != root && strings.HasPrefix(filepath.Base(dirpath), ".") {
				return filepath.SkipDir
			}
			if strings.Count(dirpath, "/")-baseDepth > 4 {
				return filepath.SkipDir
			}
			ents, err := os.ReadDir(dirpath)
			if err != nil {
				return nil
			}
			files := []string{}
			for _, e := range ents {
				if !e.IsDir() {
					files = append(files, e.Name())
				}
			}
			vids := []string{}
			for _, f := range files {
				if isVideo(f) {
					vids = append(vids, f)
				}
			}
			if len(vids) == 0 {
				return nil
			}
			sort.Slice(vids, func(i, j int) bool {
				si := strings.HasSuffix(strings.ToLower(vids[i]), ".strm")
				sj := strings.HasSuffix(strings.ToLower(vids[j]), ".strm")
				if si != sj {
					return !si
				}
				return strings.ToLower(vids[i]) < strings.ToLower(vids[j])
			})
			title, plot := "", ""
			for _, f := range files {
				if strings.HasSuffix(strings.ToLower(f), ".nfo") {
					if m, ok := parseNfoFile(filepath.Join(dirpath, f)); ok {
						title = str(m["title"])
						plot = str(m["plot"])
					}
					break
				}
			}
			poster := findPoster(dirpath, files)
			var mt int64
			if st, err := os.Stat(filepath.Join(dirpath, vids[0])); err == nil {
				mt = st.ModTime().Unix()
			}
			rel, _ := filepath.Rel(root, dirpath)
			nm := title
			if nm == "" {
				if rel != "." {
					nm = filepath.Base(dirpath)
				} else {
					nm = filepath.Base(root)
				}
			}
			it := map[string]any{
				"id": "", "name": nm, "lib": lib.Name, "folder": dirpath,
				"path": filepath.Join(dirpath, vids[0]), "rel": rel, "mtime": mt,
				"has_poster": poster != "", "has_overview": plot != "", "plot": plot,
				"poster": "", "num": numOf(nm),
			}
			if poster != "" {
				it["poster"] = "/api/lib/poster?lib=" + urlQ(lib.Name) + "&d=" + urlQ(rel)
			}
			items = append(items, it)
			if len(items) >= 2000 {
				return errors.New("enough")
			}
			// 与 Python 一致：命中一个含视频的目录后不再下钻
			return filepath.SkipDir
		})
		sort.SliceStable(items, func(i, j int) bool { return intval(items[i]["mtime"]) > intval(items[j]["mtime"]) })
		libScanMu.Lock()
		libScan[root] = libScanEntry{at: time.Now(), items: items}
		libScanMu.Unlock()
	}
	out := items
	if len(out) > limit {
		out = out[:limit]
	}
	return map[string]any{"items": out, "lib": lib.Name, "ts": float64(time.Now().Unix()), "sid": ""}
}

func folderLibraryItems(libname string, page, size int) map[string]any {
	var lib *Library
	for _, l := range getLibraries() {
		if l.Name == libname {
			ll := l
			lib = &ll
			break
		}
	}
	if lib == nil || lib.Source != "folder" {
		return nil
	}
	scanFolderLibrary(*lib, 30)
	root := resolveHostPath(lib.Path)
	if root == "" {
		return map[string]any{"total": 0, "page": 1, "size": size, "items": []any{}}
	}
	root = strings.TrimRight(root, "/")
	if root == "" {
		root = "/"
	}
	libScanMu.Lock()
	hit := libScan[root]
	libScanMu.Unlock()
	items := hit.items
	if items == nil {
		items = []map[string]any{}
	}
	if size < 1 {
		size = 1
	}
	if size > 60 {
		size = 60
	}
	if page < 1 {
		page = 1
	}
	start := (page - 1) * size
	if start > len(items) {
		start = len(items)
	}
	end := start + size
	if end > len(items) {
		end = len(items)
	}
	return map[string]any{"total": len(items), "page": page, "size": size, "items": items[start:end]}
}

func folderLookup(libname, rel string) (*Library, string, []map[string]any, int, map[string]any) {
	var lib *Library
	for _, l := range getLibraries() {
		if l.Name == libname {
			ll := l
			lib = &ll
			break
		}
	}
	if lib == nil || lib.Source != "folder" {
		return nil, "", nil, -1, nil
	}
	scanFolderLibrary(*lib, 30)
	root := strings.TrimRight(resolveHostPath(lib.Path), "/")
	libScanMu.Lock()
	hit := libScan[root]
	libScanMu.Unlock()
	items := hit.items
	for i, it := range items {
		if str(it["rel"]) == rel {
			return lib, root, items, i, it
		}
	}
	return nil, "", nil, -1, nil
}

func folderItemVersions(it map[string]any) []map[string]any {
	folder := str(it["folder"])
	cur := filepath.Base(str(it["path"]))
	out := []map[string]any{}
	ents, _ := os.ReadDir(folder)
	names := []string{}
	for _, e := range ents {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for _, f := range names {
		if !isVideo(f) {
			continue
		}
		hp := filepath.Join(folder, f)
		if !fileExists(hp) {
			continue
		}
		lab := verLabel(f, 0, 0)
		kind := "local"
		var size int64
		if strings.HasSuffix(strings.ToLower(f), ".strm") {
			kind = "strm"
		} else if st, err := os.Stat(hp); err == nil {
			size = st.Size()
		}
		rec := map[string]any{"id": "", "file": f, "label": lab, "kind": kind, "size": size, "width": 0, "height": 0, "current": f == cur, "path": hp, "extZh": hasExternalSub(hp)}
		replaced := false
		for i, ex := range out {
			if str(ex["label"]) == lab {
				if str(ex["kind"]) == "strm" && kind != "strm" {
					out[i] = rec
				}
				replaced = true
				break
			}
		}
		if !replaced {
			out = append(out, rec)
		}
	}
	hasCur := false
	for _, v := range out {
		if b, _ := v["current"].(bool); b {
			hasCur = true
		}
	}
	if len(out) > 0 && !hasCur {
		out[0]["current"] = true
	}
	return out
}

func folderPlay(libname, rel, verFile string) (map[string]any, error) {
	lib, _, items, idx, it := folderLookup(libname, rel)
	if lib == nil {
		return nil, errors.New("未找到该条目")
	}
	folder := str(it["folder"])
	hp := str(it["path"])
	if verFile != "" {
		cand := filepath.Join(folder, filepath.Base(verFile))
		if fileExists(cand) {
			hp = cand
		}
	}
	if hp == "" || !fileExists(hp) {
		return nil, errors.New("文件不存在: " + hp)
	}
	src := srcForHostFile(hp)
	if src == "" {
		return nil, errors.New("没有可播放的源")
	}
	key := "f:" + libname + ":" + rel
	pos := progGet(key, filepath.Base(hp))
	playlist := []map[string]any{}
	for i, x := range items {
		if i >= 300 {
			break
		}
		playlist = append(playlist, map[string]any{
			"id": "f:" + urlQ(libname) + ":" + urlQ(str(x["rel"])), "rel": str(x["rel"]), "name": str(x["name"]), "lib": libname,
		})
	}
	curID := "f:" + urlQ(libname) + ":" + urlQ(rel)
	name := str(it["name"])
	if name == "" {
		name = filepath.Base(folder)
	}
	vcodec, acodec, tag := probeMediaCodec(hp)
	return map[string]any{
		"ok": true, "id": curID, "kind": "folder", "lib": libname, "rel": rel,
		"name": name, "src": src, "codec": vcodec, "acodec": acodec, "codec_tag": tag, "width": 0, "height": 0,
		"container":      strings.TrimPrefix(strings.ToLower(filepath.Ext(hp)), "."),
		"duration_ticks": 0, "position_ticks": pos, "file": filepath.Base(hp),
		"versions": folderItemVersions(it), "offline": true, "playlist": playlist, "index": idx,
		"subtitles": subtitleListForPlay(hp, "", libname, rel),
	}, nil
}

func folderDetail(libname, rel string) map[string]any {
	lib, _, _, _, it := folderLookup(libname, rel)
	if lib == nil {
		return map[string]any{"error": "not found"}
	}
	folder := str(it["folder"])
	nfo := nfoFull(folder)
	ents, _ := os.ReadDir(folder)
	files := []string{}
	for _, e := range ents {
		files = append(files, e.Name())
	}
	poster := findPoster(folder, files)
	backdrop := findArt(folder, []string{"fanart", "backdrop", "thumb"})
	if backdrop == "" {
		backdrop = poster
	}
	var size int64
	if st, err := os.Stat(str(it["path"])); err == nil {
		size = st.Size()
	}
	q := func(p string) string { return "/api/lib/file?p=" + urlQ(p) }
	plot := str(nfo["plot"])
	if plot == "" {
		plot = str(nfo["outline"])
	}
	if plot == "" {
		plot = str(it["plot"])
	}
	plot = cleanPlot(plot)
	title := str(nfo["title"])
	if title == "" {
		title = str(it["name"])
	}
	posterURL, backdropURL := "", ""
	if poster != "" {
		posterURL = q(poster)
	}
	if backdrop != "" {
		backdropURL = q(backdrop)
	}
	libObj := map[string]any{"name": libname}
	_ = libObj
	return map[string]any{
		"id": "f:" + urlQ(libname) + ":" + urlQ(rel), "kind": "folder", "lib": libname, "rel": rel,
		"name": title, "plot": plot, "year": str(nfo["year"]), "premiere": str(nfo["premiered"]),
		"studio": str(nfo["studio"]), "runtime": str(nfo["runtime"]), "num": firstNonEmpty(str(nfo["num"]), numOf(title)),
		"tags": nfoArr(nfo, "tags"), "genres": nfoArr(nfo, "genres"), "actors": nfoArr(nfo, "actors"),
		"path": str(it["path"]), "folder": folder,
		"poster": posterURL, "backdrop": backdropURL,
		"has_nfo": len(nfo) > 0, "width": 0, "height": 0, "size": size,
		"versions": folderItemVersions(it),
	}
}

func folderFileBytes(libname, rel, p string) ([]byte, string) {
	var lib *Library
	for _, l := range getLibraries() {
		if l.Name == libname {
			ll := l
			lib = &ll
			break
		}
	}
	if lib == nil || lib.Source != "folder" {
		return nil, ""
	}
	root := resolveHostPath(lib.Path)
	if root == "" || !dirExists(root) {
		return nil, ""
	}
	rr, _ := filepath.EvalSymlinks(root)
	rp, _ := filepath.EvalSymlinks(p)
	if rp == "" || !(rp == rr || strings.HasPrefix(rp, rr+"/")) || !fileExists(rp) {
		return nil, ""
	}
	lower := strings.ToLower(rp)
	if !(strings.HasSuffix(lower, ".jpg") || strings.HasSuffix(lower, ".jpeg") || strings.HasSuffix(lower, ".png") || strings.HasSuffix(lower, ".webp")) {
		return nil, ""
	}
	b, err := os.ReadFile(rp)
	if err != nil {
		return nil, ""
	}
	return b, guessType(rp)
}

func libPosterBytes(libname, rel string) []byte {
	var lib *Library
	for _, l := range getLibraries() {
		if l.Name == libname {
			ll := l
			lib = &ll
			break
		}
	}
	if lib == nil || lib.Source != "folder" {
		return nil
	}
	root := resolveHostPath(lib.Path)
	if root == "" || !dirExists(root) {
		return nil
	}
	rr, _ := filepath.EvalSymlinks(root)
	if rel == "" {
		rel = "."
	}
	d, _ := filepath.EvalSymlinks(filepath.Join(rr, rel))
	if d == "" || !(d == rr || strings.HasPrefix(d, rr+"/")) {
		return nil
	}
	ents, err := os.ReadDir(d)
	if err != nil {
		return nil
	}
	files := []string{}
	for _, e := range ents {
		files = append(files, e.Name())
	}
	p := findPoster(d, files)
	if p == "" {
		return nil
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	return b
}

// ---------------- handlers ----------------

func handleLibPoster(w http.ResponseWriter, r *http.Request) {
	b := libPosterBytes(queryParam(r, "lib", ""), queryParam(r, "d", ""))
	if b == nil {
		sendErr(w, 404, "no poster")
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "max-age=3600")
	w.Write(b)
}

func handleLibItems(w http.ResponseWriter, r *http.Request) {
	lib := strings.TrimSpace(queryParam(r, "lib", ""))
	page := intParam(r, "page", 1, 1, 100000)
	size := intParam(r, "size", 60, 1, 60)
	res := folderLibraryItems(lib, page, size)
	if res == nil {
		sendErr(w, 400, "not a folder lib")
		return
	}
	sendJSON(w, 200, res)
}

func handleLibDetail(w http.ResponseWriter, r *http.Request) {
	d := folderDetail(strings.TrimSpace(queryParam(r, "lib", "")), queryParam(r, "rel", ""))
	if _, ok := d["error"]; ok {
		sendJSON(w, 404, d)
		return
	}
	sendJSON(w, 200, d)
}

func handleLibPlay(w http.ResponseWriter, r *http.Request) {
	d, err := folderPlay(strings.TrimSpace(queryParam(r, "lib", "")), queryParam(r, "rel", ""), queryParam(r, "ver", ""))
	if err != nil {
		sendErr(w, 404, err.Error())
		return
	}
	sendJSON(w, 200, d)
}

func handleLibFile(w http.ResponseWriter, r *http.Request) {
	b, ct := folderFileBytes(strings.TrimSpace(queryParam(r, "lib", "")), queryParam(r, "rel", ""), queryParam(r, "p", ""))
	if b == nil {
		sendErr(w, 404, "not found")
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Write(b)
}
