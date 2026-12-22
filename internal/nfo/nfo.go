package nfo

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"mma/internal/store"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var videoExt = []string{".strm", ".mp4", ".mkv", ".avi", ".wmv", ".mov", ".ts", ".m2ts", ".flv", ".rmvb"}

var (
	brRe    = regexp.MustCompile(`<br\s*/?>`)
	parenRe = regexp.MustCompile(`\s*\([^)]*\)`)
	verRe   = regexp.MustCompile(`^[A-Za-z0-9]+-\d+[-_ ]+(.+)$`)
	plotRe  = regexp.MustCompile(`(?s)<plot>(.*?)</plot>`)
	titleRe = regexp.MustCompile(`(?s)<title>(.*?)</title>`)
	genreRe = regexp.MustCompile(`<genre>([^<]+)</genre>`)
	premRe  = regexp.MustCompile(`<premiered>(\d{4}-\d{2}-\d{2})`)
	yearRe  = regexp.MustCompile(`<year>(\d{4})</year>`)
)

// NfoText reproduces xml.etree's Element.text semantics: only the character data
// before the first child element is captured (tail text of nested elements is ignored).
type NfoText string

func (t *NfoText) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	var buf strings.Builder
	depth := 0
	seenChild := false
	for {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		switch v := tok.(type) {
		case xml.CharData:
			if depth == 0 && !seenChild {
				buf.Write([]byte(v))
			}
		case xml.StartElement:
			if depth == 0 {
				seenChild = true
			}
			depth++
		case xml.EndElement:
			if depth == 0 {
				*t = NfoText(buf.String())
				return nil
			}
			depth--
		}
	}
}

type NfoXML struct {
	Title       NfoText   `xml:"title"`
	Plot        NfoText   `xml:"plot"`
	Outline     NfoText   `xml:"outline"`
	Overview    NfoText   `xml:"overview"`
	Studio      NfoText   `xml:"studio"`
	Year        NfoText   `xml:"year"`
	Premiered   NfoText   `xml:"premiered"`
	ReleaseDate NfoText   `xml:"releasedate"`
	Runtime     NfoText   `xml:"runtime"`
	Num         NfoText   `xml:"num"`
	Tags        []NfoText `xml:"tag"`
	Genres      []NfoText `xml:"genre"`
	Actors      []struct {
		Name NfoText `xml:"name"`
	} `xml:"actor"`
}

func ParseNfoFile(p string) (*NfoXML, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var doc NfoXML
	if err := xml.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	return &doc, nil
}

// EpisodeMeta reads the sibling "<stem>.nfo" next to a media file (episode NFO
// scraped alongside the .strm/.mkv) and returns its cleaned title and plot.
func EpisodeMeta(hostPath string) (string, string) {
	if hostPath == "" {
		return "", ""
	}
	stem := strings.TrimSuffix(hostPath, filepath.Ext(hostPath))
	p := stem + ".nfo"
	if st, err := os.Stat(p); err != nil || st.IsDir() || st.Size() == 0 {
		return "", ""
	}
	doc, err := ParseNfoFile(p)
	if err != nil {
		return "", ""
	}
	title := strings.TrimSpace(string(doc.Title))
	plot := strings.TrimSpace(string(doc.Plot))
	if plot == "" {
		plot = strings.TrimSpace(string(doc.Overview))
	}
	if plot == "" {
		plot = strings.TrimSpace(string(doc.Outline))
	}
	return title, store.CleanPlot(plot)
}

// pickFolderNfo chooses the folder-level NFO. tvshow.nfo/movie.nfo win;
// otherwise the first non-episode NFO is used. Per-episode <episodedetails>
// files must never become the show/movie metadata (they are read via
// EpisodeMeta instead).
func pickFolderNfo(dir string, files []string) string {
	for _, f := range files {
		l := strings.ToLower(f)
		if l == "tvshow.nfo" || l == "movie.nfo" {
			return f
		}
	}
	for _, f := range files {
		if !strings.HasSuffix(strings.ToLower(f), ".nfo") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			continue
		}
		head := string(b)
		if len(head) > 1024 {
			head = head[:1024]
		}
		if strings.Contains(strings.ToLower(head), "<episodedetails") {
			continue
		}
		return f
	}
	return ""
}

// NfoInfo returns (title, plot) of the folder-level .nfo in files.
func NfoInfo(dir string, files []string) (string, string) {
	f := pickFolderNfo(dir, files)
	if f == "" {
		return "", ""
	}
	doc, err := ParseNfoFile(filepath.Join(dir, f))
	if err != nil {
		return "", ""
	}
	return strings.TrimSpace(string(doc.Title)), strings.TrimSpace(string(doc.Plot))
}

// NfoFull mirrors _nfo_full(folder): returns {} when there is no readable .nfo.
func NfoFull(folder string) map[string]any {
	ents, err := os.ReadDir(folder)
	if err != nil {
		return map[string]any{}
	}
	names := make([]string, 0, len(ents))
	for _, e := range ents {
		names = append(names, e.Name())
	}
	name := pickFolderNfo(folder, names)
	if name == "" {
		return map[string]any{}
	}
	{
		doc, err := ParseNfoFile(filepath.Join(folder, name))
		if err != nil {
			return map[string]any{}
		}
		tags := []string{}
		for _, t := range doc.Tags {
			if ts := strings.TrimSpace(string(t)); ts != "" {
				tags = append(tags, ts)
			}
		}
		genres := []string{}
		for _, g := range doc.Genres {
			if gs := strings.TrimSpace(string(g)); gs != "" {
				genres = append(genres, gs)
			}
		}
		actors := []string{}
		for _, a := range doc.Actors {
			if n := strings.TrimSpace(string(a.Name)); n != "" {
				actors = append(actors, n)
			}
		}
		premiered := strings.TrimSpace(string(doc.Premiered))
		if premiered == "" {
			premiered = strings.TrimSpace(string(doc.ReleaseDate))
		}
		plot := strings.TrimSpace(string(doc.Plot))
		if plot == "" {
			plot = strings.TrimSpace(string(doc.Overview))
		}
		return map[string]any{
			"title":     strings.TrimSpace(string(doc.Title)),
			"plot":      plot,
			"outline":   strings.TrimSpace(string(doc.Outline)),
			"studio":    strings.TrimSpace(string(doc.Studio)),
			"year":      strings.TrimSpace(string(doc.Year)),
			"premiered": premiered,
			"runtime":   strings.TrimSpace(string(doc.Runtime)),
			"num":       strings.TrimSpace(string(doc.Num)),
			"tags":      tags,
			"genres":    genres,
			"actors":    actors,
		}
	}
}

func NfoClean(s string) string {
	s = strings.ReplaceAll(s, "<![CDATA[", "")
	s = strings.ReplaceAll(s, "]]>", "")
	s = store.StripTags(s)
	return strings.TrimSpace(html.UnescapeString(s))
}

// ParseNfoFolder mirrors parse_nfo_folder(folder, stem): regex-based NFO reader used by nfo_push.
func ParseNfoFolder(folder, stem string) map[string]any {
	ents, err := os.ReadDir(folder)
	if err != nil {
		return nil
	}
	var all []string
	for _, e := range ents {
		all = append(all, e.Name())
	}
	sort.Strings(all)
	var nfos []string
	for _, x := range all {
		if strings.HasSuffix(strings.ToLower(x), ".nfo") {
			nfos = append(nfos, x)
		}
	}
	if len(nfos) == 0 {
		return nil
	}
	if stem != "" {
		var pref, rest []string
		for _, x := range nfos {
			if x[:len(x)-4] == stem {
				pref = append(pref, x)
			} else {
				rest = append(rest, x)
			}
		}
		nfos = append(pref, rest...)
	}
	one := func(fn string) map[string]any {
		out := map[string]any{"plot": "", "genres": []string{}, "title": "", "premiered": nil, "year": nil, "file": fn}
		b, err := os.ReadFile(filepath.Join(folder, fn))
		if err != nil {
			return out
		}
		t := strings.ToValidUTF8(string(b), "\uFFFD")
		if m := plotRe.FindStringSubmatch(t); m != nil {
			out["plot"] = NfoClean(m[1])
		}
		genres := []string{}
		for _, g := range genreRe.FindAllStringSubmatch(t, -1) {
			if g[1] = strings.TrimSpace(g[1]); g[1] != "" {
				genres = append(genres, g[1])
			}
		}
		out["genres"] = genres
		if m := titleRe.FindStringSubmatch(t); m != nil {
			out["title"] = NfoClean(m[1])
		}
		if m := premRe.FindStringSubmatch(t); m != nil {
			out["premiered"] = m[1]
		}
		if m := yearRe.FindStringSubmatch(t); m != nil {
			if n, err := strconv.Atoi(m[1]); err == nil {
				out["year"] = n
			}
		}
		return out
	}
	var best, first map[string]any
	for _, fn := range nfos {
		o := one(fn)
		if first == nil {
			first = o
		}
		if store.PyTruthy(o["plot"]) {
			best = o
			break
		}
	}
	out := best
	if out == nil {
		out = first
	}
	if best != nil && first != nil && !SameNfo(best, first) {
		if g, _ := out["genres"].([]string); len(g) == 0 {
			if fg, ok := first["genres"].([]string); ok && len(fg) > 0 {
				out["genres"] = fg
			}
		}
		if !store.PyTruthy(out["premiered"]) && store.PyTruthy(first["premiered"]) {
			out["premiered"] = first["premiered"]
		}
		if !store.PyTruthy(out["year"]) && store.PyTruthy(first["year"]) {
			out["year"] = first["year"]
		}
	}
	return out
}

func SameNfo(a, b map[string]any) bool {
	return a["file"] == b["file"]
}

// FindPoster mirrors _find_poster(dirpath, files).
func FindPoster(dir string, files []string) string {
	lower := make(map[string]string, len(files))
	for _, f := range files {
		lower[strings.ToLower(f)] = f
	}
	for _, cand := range []string{"poster.jpg", "poster.png", "poster.jpeg", "folder.jpg", "folder.png", "cover.jpg", "cover.png"} {
		if f, ok := lower[cand]; ok {
			return filepath.Join(dir, f)
		}
	}
	// Prefer the vertical poster over the landscape fanart/full jacket.
	// os.ReadDir sorts names, so "xxx-fanart.jpg" can come before
	// "xxx-poster.jpg" and must not win the fallback.
	for _, f := range files {
		lf := strings.ToLower(f)
		if (strings.HasSuffix(lf, ".jpg") || strings.HasSuffix(lf, ".jpeg") || strings.HasSuffix(lf, ".png")) && strings.Contains(lf, "poster") {
			return filepath.Join(dir, f)
		}
	}
	for _, f := range files {
		lf := strings.ToLower(f)
		if (strings.HasSuffix(lf, ".jpg") || strings.HasSuffix(lf, ".jpeg") || strings.HasSuffix(lf, ".png")) && strings.Contains(lf, "fanart") {
			return filepath.Join(dir, f)
		}
	}
	return ""
}

// FindArt mirrors _find_art(folder, keys): sorted directory listing.
func FindArt(folder string, keys []string) string {
	ents, err := os.ReadDir(folder)
	if err != nil {
		return ""
	}
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for _, f := range names {
		lf := strings.ToLower(f)
		if !(strings.HasSuffix(lf, ".jpg") || strings.HasSuffix(lf, ".jpeg") || strings.HasSuffix(lf, ".png") || strings.HasSuffix(lf, ".webp")) {
			continue
		}
		for _, k := range keys {
			if strings.Contains(lf, k) {
				return filepath.Join(folder, f)
			}
		}
	}
	return ""
}

// VerLabel mirrors _ver_label(fn, w, h).
func VerLabel(fn string, w, h int) string {
	base := strings.TrimSuffix(filepath.Base(fn), filepath.Ext(fn))
	base = strings.TrimSpace(parenRe.ReplaceAllString(base, ""))
	if m := verRe.FindStringSubmatch(base); m != nil {
		return strings.Trim(m[1], " -_")
	}
	if h > 0 {
		if h >= 2000 {
			return "4K"
		}
		if h >= 1000 {
			return "1080p"
		}
		if h >= 700 {
			return "720p"
		}
	}
	return "默认"
}

func HasVideoExt(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	for _, v := range videoExt {
		if ext == v {
			return true
		}
	}
	return false
}

// Strings extracts a string-list NFO field (tags/genres/actors), accepting
// []string, []any or a single string.
func Strings(m map[string]any, key string) []string {
	raw, ok := m[key]
	if !ok || raw == nil {
		return []string{}
	}
	switch t := raw.(type) {
	case []string:
		return t
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			if s := strings.TrimSpace(fmt.Sprint(x)); s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		if strings.TrimSpace(t) == "" {
			return []string{}
		}
		return []string{t}
	}
	return []string{}
}

// JSONStringArray marshals a string slice as a JSON array (nil -> []).
func JSONStringArray(v any) string {
	arr, _ := v.([]string)
	if arr == nil {
		arr = []string{}
	}
	b, _ := json.Marshal(arr)
	return string(b)
}
