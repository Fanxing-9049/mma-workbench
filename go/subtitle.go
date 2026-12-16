package main

import (
	"bytes"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

type subFile struct {
	Name  string
	Label string
	Lang  string
	Path  string
}

func isSubtitleFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".srt", ".ass", ".ssa", ".vtt":
		return true
	}
	return false
}

func subLangOf(s string) string {
	l := strings.ToLower(s)
	switch {
	case strings.Contains(l, "zh") || strings.Contains(l, "chs") || strings.Contains(l, "cht") || strings.Contains(l, "chi") || strings.Contains(l, "sc") || strings.Contains(l, "tc") || strings.Contains(l, "中") || strings.Contains(l, "简") || strings.Contains(l, "繁"):
		return "zh"
	case strings.Contains(l, "en") || strings.Contains(l, "eng") || strings.Contains(l, "英"):
		return "en"
	case strings.Contains(l, "ja") || strings.Contains(l, "jp") || strings.Contains(l, "jpn") || strings.Contains(l, "日"):
		return "ja"
	}
	return "zh"
}

func subLabelOf(stem, subName string) string {
	s := strings.TrimSuffix(subName, filepath.Ext(subName))
	low := strings.ToLower(s)
	base := strings.ToLower(stem)
	suffix := low
	if strings.HasPrefix(low, base) {
		suffix = strings.TrimLeft(low[len(base):], " ._-")
	}
	switch {
	case suffix == "":
		return "外挂字幕"
	case strings.Contains(suffix, "chs") || strings.Contains(suffix, "sc") || strings.Contains(suffix, "简"):
		return "简体中文"
	case strings.Contains(suffix, "cht") || strings.Contains(suffix, "tc") || strings.Contains(suffix, "繁"):
		return "繁体中文"
	case strings.Contains(suffix, "zh") || strings.Contains(suffix, "chi") || strings.Contains(suffix, "中"):
		return "中文"
	case strings.Contains(suffix, "eng") || strings.Contains(suffix, "en") || strings.Contains(suffix, "英"):
		return "English"
	case strings.Contains(suffix, "jpn") || strings.Contains(suffix, "jp") || strings.Contains(suffix, "ja") || strings.Contains(suffix, "日"):
		return "日本語"
	}
	if len(suffix) > 16 {
		suffix = suffix[:16]
	}
	return "外挂字幕 · " + suffix
}

// listSubFiles 找与视频同目录的外挂字幕；多版本时按最长同名视频前缀归属，避免把 -C 版本字幕挂到主版本。
func listSubFiles(videoPath string) []subFile {
	dir := filepath.Dir(videoPath)
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	stem := strings.TrimSuffix(filepath.Base(videoPath), filepath.Ext(videoPath))
	lowStem := strings.ToLower(stem)
	type subCand struct {
		name    string
		subStem string
		sf      subFile
	}
	videoStems := []string{}
	subs := []subCand{}
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		nm := e.Name()
		if isVideo(nm) {
			videoStems = append(videoStems, strings.ToLower(strings.TrimSuffix(nm, filepath.Ext(nm))))
			continue
		}
		if !isSubtitleFile(nm) {
			continue
		}
		st, err := e.Info()
		if err != nil || st.Size() == 0 {
			continue
		}
		ss := strings.ToLower(strings.TrimSuffix(nm, filepath.Ext(nm)))
		subs = append(subs, subCand{name: nm, subStem: ss, sf: subFile{Name: nm, Path: filepath.Join(dir, nm), Lang: subLangOf(nm)}})
	}
	matched := []subFile{}
	for _, c := range subs {
		best := ""
		for _, vs := range videoStems {
			if c.subStem == vs || strings.HasPrefix(c.subStem, vs) {
				if len(vs) > len(best) {
					best = vs
				}
			}
		}
		if best == lowStem || (best == "" && len(videoStems) == 1) {
			sf := c.sf
			sf.Label = strings.ToValidUTF8(subLabelOf(stem, c.name), "")
			matched = append(matched, sf)
		}
	}
	sort.Slice(matched, func(i, j int) bool { return strings.ToLower(matched[i].Name) < strings.ToLower(matched[j].Name) })
	return matched
}

func hasExternalSub(videoPath string) bool {
	return len(listSubFiles(videoPath)) > 0
}

func subtitleListForPlay(hostFile, id, libname, rel string) []map[string]any {
	subs := listSubFiles(hostFile)
	out := make([]map[string]any, 0, len(subs))
	for i, sf := range subs {
		q := url.Values{}
		if id != "" {
			q.Set("id", id)
		} else {
			q.Set("lib", libname)
			q.Set("rel", rel)
		}
		q.Set("ver", filepath.Base(hostFile))
		q.Set("file", sf.Name)
		out = append(out, map[string]any{
			"file": sf.Name, "label": sf.Label, "lang": sf.Lang,
			"url": "/api/subtitle?" + q.Encode(), "default": i == 0,
		})
	}
	return out
}

func decodeSubtitleText(b []byte) string {
	b = bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF})
	if utf8.Valid(b) {
		return string(b)
	}
	if out, _, err := transform.Bytes(simplifiedchinese.GB18030.NewDecoder(), b); err == nil && utf8.Valid(out) {
		return string(out)
	}
	return string(b)
}

var (
	srtTimeRe = regexp.MustCompile(`(\d{1,2}):(\d{2}):(\d{2})[,.](\d{1,3})`)
	assTagRe  = regexp.MustCompile(`\{[^}]*\}`)
)

func vttTime(h, m, s, ms string) string {
	hh, mm, ss := 0, 0, 0
	fmt.Sscanf(h, "%d", &hh)
	fmt.Sscanf(m, "%d", &mm)
	fmt.Sscanf(s, "%d", &ss)
	for len(ms) < 3 {
		ms += "0"
	}
	if len(ms) > 3 {
		ms = ms[:3]
	}
	return fmt.Sprintf("%02d:%02d:%02d.%s", hh, mm, ss, ms)
}

func srtToVTT(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = srtTimeRe.ReplaceAllStringFunc(text, func(m string) string {
		x := srtTimeRe.FindStringSubmatch(m)
		return vttTime(x[1], x[2], x[3], x[4])
	})
	if !strings.HasPrefix(strings.TrimSpace(text), "WEBVTT") {
		text = "WEBVTT\n\n" + text
	}
	return text
}

func assTimeToVTT(t string) string {
	t = strings.TrimSpace(t)
	parts := strings.Split(t, ":")
	if len(parts) != 3 {
		return "00:00:00.000"
	}
	sec := parts[2]
	frac := "000"
	if i := strings.Index(sec, "."); i >= 0 {
		frac = sec[i+1:]
		sec = sec[:i]
	}
	return vttTime(parts[0], parts[1], sec, frac)
}

func assToVTT(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(text, "\n")
	var b strings.Builder
	b.WriteString("WEBVTT\n\n")
	inEvents := false
	idxStart, idxEnd, idxText := 1, 2, 9
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "[") {
			inEvents = strings.EqualFold(t, "[Events]")
			continue
		}
		if !inEvents {
			continue
		}
		if strings.HasPrefix(t, "Format:") {
			fields := strings.Split(strings.TrimSpace(strings.TrimPrefix(t, "Format:")), ",")
			for i, f := range fields {
				switch strings.ToLower(strings.TrimSpace(f)) {
				case "start":
					idxStart = i
				case "end":
					idxEnd = i
				case "text":
					idxText = i
				}
			}
			continue
		}
		if !strings.HasPrefix(t, "Dialogue:") {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(t, "Dialogue:"))
		parts := strings.Split(rest, ",")
		max := idxStart
		if idxEnd > max {
			max = idxEnd
		}
		if idxText > max {
			max = idxText
		}
		if len(parts) <= max {
			continue
		}
		st := assTimeToVTT(parts[idxStart])
		et := assTimeToVTT(parts[idxEnd])
		txt := strings.Join(parts[idxText:], ",")
		txt = assTagRe.ReplaceAllString(txt, "")
		txt = strings.ReplaceAll(txt, `\N`, "\n")
		txt = strings.ReplaceAll(txt, `\n`, "\n")
		txt = strings.ReplaceAll(txt, `\h`, " ")
		txt = html.UnescapeString(txt)
		txt = strings.TrimSpace(txt)
		if txt == "" {
			continue
		}
		fmt.Fprintf(&b, "%s --> %s\n%s\n\n", st, et, txt)
	}
	return b.String()
}

func subtitleToVTT(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	text := decodeSubtitleText(b)
	switch strings.ToLower(filepath.Ext(path)) {
	case ".srt":
		text = srtToVTT(text)
	case ".ass", ".ssa":
		text = assToVTT(text)
	case ".vtt":
		if !strings.HasPrefix(strings.TrimSpace(text), "WEBVTT") {
			text = "WEBVTT\n\n" + text
		}
	}
	return []byte(text), nil
}

func handleSubtitle(w http.ResponseWriter, r *http.Request) {
	file := filepath.Base(strings.TrimSpace(queryParam(r, "file", "")))
	if file == "" || !isSubtitleFile(file) {
		sendErr(w, 400, "bad subtitle")
		return
	}
	libname := strings.TrimSpace(queryParam(r, "lib", ""))
	iid := strings.TrimSpace(queryParam(r, "id", ""))
	ver := strings.TrimSpace(queryParam(r, "ver", ""))
	var hp string
	if libname != "" {
		lib, _, _, _, it := folderLookup(libname, queryParam(r, "rel", ""))
		if lib == nil || it == nil {
			sendErr(w, 404, "item not found")
			return
		}
		folder := str(it["folder"])
		hp = str(it["path"])
		if ver != "" {
			cand := filepath.Join(folder, filepath.Base(ver))
			if fileExists(cand) {
				hp = cand
			}
		}
	} else {
		if !idRe.MatchString(iid) {
			sendErr(w, 400, "bad id")
			return
		}
		row := itemRow(iid)
		if row == nil {
			sendErr(w, 404, "item not found")
			return
		}
		baseHost := mediaHostFile(str(row["Path"]))
		hp = baseHost
		if ver != "" {
			cand := filepath.Join(filepath.Dir(baseHost), filepath.Base(ver))
			if fileExists(cand) {
				hp = cand
			}
		}
	}
	if hp == "" {
		sendErr(w, 404, "video not found")
		return
	}
	found := false
	for _, sf := range listSubFiles(hp) {
		if sf.Name == file {
			found = true
			break
		}
	}
	if !found {
		sendErr(w, 404, "subtitle not found")
		return
	}
	vtt, err := subtitleToVTT(filepath.Join(filepath.Dir(hp), file))
	if err != nil {
		sendErr(w, 500, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(vtt)))
	w.Write(vtt)
}
