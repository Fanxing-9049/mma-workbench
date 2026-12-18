package server

import (
	"bytes"
	"fmt"
	"html"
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

func subVideoExt(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	for _, v := range videoExt {
		if ext == v {
			return true
		}
	}
	return false
}

// listSubFiles finds external subtitles next to a video, attributing each to
// the longest matching video stem so multi-version folders don't cross-link.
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
		if subVideoExt(nm) {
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
	srtTimeRe = regexp.MustCompile(`(\d{1,2}):(\d{2}):(\d{2})[,. ](\d{1,3})`)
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
