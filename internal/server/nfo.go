package server

import (
	"encoding/xml"
	"html"
	"mma/internal/store"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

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

// nfoText reproduces xml.etree's Element.text semantics: only the character data
// before the first child element is captured (tail text of nested elements is ignored).
type nfoText string

func (t *nfoText) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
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
				*t = nfoText(buf.String())
				return nil
			}
			depth--
		}
	}
}

type nfoXML struct {
	Title       nfoText   `xml:"title"`
	Plot        nfoText   `xml:"plot"`
	Outline     nfoText   `xml:"outline"`
	Overview    nfoText   `xml:"overview"`
	Studio      nfoText   `xml:"studio"`
	Year        nfoText   `xml:"year"`
	Premiered   nfoText   `xml:"premiered"`
	ReleaseDate nfoText   `xml:"releasedate"`
	Runtime     nfoText   `xml:"runtime"`
	Num         nfoText   `xml:"num"`
	Tags        []nfoText `xml:"tag"`
	Genres      []nfoText `xml:"genre"`
	Actors      []struct {
		Name nfoText `xml:"name"`
	} `xml:"actor"`
}

func parseNfoFile(p string) (*nfoXML, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var doc nfoXML
	if err := xml.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	return &doc, nil
}

// nfoInfo returns (title, plot) of the first .nfo in files (for folder scanning).
func nfoInfo(dir string, files []string) (string, string) {
	for _, f := range files {
		if !strings.HasSuffix(strings.ToLower(f), ".nfo") {
			continue
		}
		doc, err := parseNfoFile(filepath.Join(dir, f))
		if err != nil {
			return "", ""
		}
		return strings.TrimSpace(string(doc.Title)), strings.TrimSpace(string(doc.Plot))
	}
	return "", ""
}

// nfoFull mirrors _nfo_full(folder): returns {} when there is no readable .nfo.
func nfoFull(folder string) map[string]any {
	ents, err := os.ReadDir(folder)
	if err != nil {
		return map[string]any{}
	}
	for _, e := range ents {
		name := e.Name()
		if !strings.HasSuffix(strings.ToLower(name), ".nfo") {
			continue
		}
		doc, err := parseNfoFile(filepath.Join(folder, name))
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
	return map[string]any{}
}

func nfoClean(s string) string {
	s = strings.ReplaceAll(s, "<![CDATA[", "")
	s = strings.ReplaceAll(s, "]]>", "")
	s = store.StripTags(s)
	return strings.TrimSpace(html.UnescapeString(s))
}

// parseNfoFolder mirrors parse_nfo_folder(folder, stem): regex-based NFO reader used by nfo_push.
func parseNfoFolder(folder, stem string) map[string]any {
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
			out["plot"] = nfoClean(m[1])
		}
		genres := []string{}
		for _, g := range genreRe.FindAllStringSubmatch(t, -1) {
			if g[1] = strings.TrimSpace(g[1]); g[1] != "" {
				genres = append(genres, g[1])
			}
		}
		out["genres"] = genres
		if m := titleRe.FindStringSubmatch(t); m != nil {
			out["title"] = nfoClean(m[1])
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
		if pyTruthy(o["plot"]) {
			best = o
			break
		}
	}
	out := best
	if out == nil {
		out = first
	}
	if best != nil && first != nil && !sameNfo(best, first) {
		if g, _ := out["genres"].([]string); len(g) == 0 {
			if fg, ok := first["genres"].([]string); ok && len(fg) > 0 {
				out["genres"] = fg
			}
		}
		if !pyTruthy(out["premiered"]) && pyTruthy(first["premiered"]) {
			out["premiered"] = first["premiered"]
		}
		if !pyTruthy(out["year"]) && pyTruthy(first["year"]) {
			out["year"] = first["year"]
		}
	}
	return out
}

func sameNfo(a, b map[string]any) bool {
	return a["file"] == b["file"]
}

// findPoster mirrors _find_poster(dirpath, files).
func findPoster(dir string, files []string) string {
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

// findArt mirrors _find_art(folder, keys): sorted directory listing.
func findArt(folder string, keys []string) string {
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

// verLabel mirrors _ver_label(fn, w, h).
func verLabel(fn string, w, h int) string {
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

func hasVideoExt(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	for _, v := range videoExt {
		if ext == v {
			return true
		}
	}
	return false
}
