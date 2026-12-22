package scanner

import (
	nfopkg "mma/internal/nfo"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func IsExtraDir(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "trailer", "trailers", "extra", "extras", "sample", "samples", "featurette", "featurettes", "bonus", "behind the scenes":
		return true
	}
	return false
}

func IsSubtitleFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".srt", ".ass", ".ssa", ".vtt":
		return true
	}
	return false
}

func SubLangOf(s string) string {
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

func SubLabelOf(stem, subName string) string {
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

type SubFile struct {
	Name  string
	Label string
	Lang  string
	Path  string
}

// catalogListSubs returns external subtitle files belonging to videoPath.
func ListSubs(videoPath string) []SubFile {
	dir := filepath.Dir(videoPath)
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	stem := strings.TrimSuffix(filepath.Base(videoPath), filepath.Ext(videoPath))
	lowStem := strings.ToLower(stem)
	videoStems := []string{}
	subs := []SubFile{}
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		nm := e.Name()
		if nfopkg.HasVideoExt(nm) {
			videoStems = append(videoStems, strings.ToLower(strings.TrimSuffix(nm, filepath.Ext(nm))))
			continue
		}
		if !IsSubtitleFile(nm) {
			continue
		}
		st, err := e.Info()
		if err != nil || st.Size() == 0 {
			continue
		}
		subs = append(subs, SubFile{
			Name: nm, Path: filepath.Join(dir, nm),
			Lang: SubLangOf(nm), Label: SubLabelOf(stem, nm),
		})
	}
	out := []SubFile{}
	for _, s := range subs {
		ss := strings.ToLower(strings.TrimSuffix(s.Name, filepath.Ext(s.Name)))
		best := ""
		for _, vs := range videoStems {
			if ss == vs || strings.HasPrefix(ss, vs) {
				if len(vs) > len(best) {
					best = vs
				}
			}
		}
		if best == lowStem || strings.HasPrefix(ss, lowStem) && best == "" {
			out = append(out, s)
		}
	}
	return out
}

func FindNfoFile(folder string) string {
	ents, err := os.ReadDir(folder)
	if err != nil {
		return ""
	}
	for _, e := range ents {
		if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".nfo") {
			return filepath.Join(folder, e.Name())
		}
	}
	return ""
}

func ParsePremiereValue(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(x)
	case string:
		s := strings.TrimSpace(x)
		if s == "" || s == "0000-00-00" {
			return 0
		}
		for _, layout := range []string{"2006-01-02", time.RFC3339, "2006-01-02 15:04:05"} {
			if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
				return t.Unix()
			}
		}
	}
	return 0
}

// DirHasVideo reports whether dir directly contains a video file.
func DirHasVideo(dir string) bool {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range ents {
		if !e.IsDir() && nfopkg.HasVideoExt(e.Name()) {
			return true
		}
	}
	return false
}

// WalkVideoDirs walks root and reports every directory that directly holds a
// video file, descending at most maxDepth levels below root. Hidden and
// extra directories (Trailers, extras, ...) are skipped. onDir receives the
// absolute directory path, its slash-separated path relative to root ("." for
// root itself) and its modification time. seen holds every reported rel path.
// aborted is true when stopped() asked to stop mid-walk.
func WalkVideoDirs(root string, maxDepth int, stopped func() bool, onDir func(dirpath, rel string, modTime int64)) (seen map[string]bool, aborted bool) {
	seen = map[string]bool{}
	baseDepth := strings.Count(filepath.ToSlash(root), "/")
	filepath.Walk(root, func(dirpath string, info os.FileInfo, err error) error {
		if stopped != nil && stopped() {
			aborted = true
			return filepath.SkipAll
		}
		if err != nil || info == nil || !info.IsDir() {
			return nil
		}
		if dirpath != root {
			base := filepath.Base(dirpath)
			if strings.HasPrefix(base, ".") || IsExtraDir(base) {
				return filepath.SkipDir
			}
		}
		depth := strings.Count(filepath.ToSlash(dirpath), "/") - baseDepth
		if depth > maxDepth {
			return filepath.SkipDir
		}
		if !DirHasVideo(dirpath) {
			return nil
		}
		rel, rerr := filepath.Rel(root, dirpath)
		if rerr != nil {
			return nil
		}
		if rel == "" {
			rel = "."
		}
		rel = filepath.ToSlash(rel)
		seen[rel] = true
		if onDir != nil {
			onDir(dirpath, rel, info.ModTime().Unix())
		}
		return nil
	})
	return seen, aborted
}

// DirHasNfoPoster reports whether dir directly contains any .nfo file and any
// file whose lower-case name contains "poster".
func DirHasNfoPoster(dir string) (hasNfo, hasPoster bool) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return false, false
	}
	for _, e := range ents {
		low := strings.ToLower(e.Name())
		if strings.HasSuffix(low, ".nfo") {
			hasNfo = true
		}
		if strings.Contains(low, "poster") {
			hasPoster = true
		}
	}
	return hasNfo, hasPoster
}
