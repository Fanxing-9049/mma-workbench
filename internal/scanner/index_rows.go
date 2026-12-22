package scanner

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ArtworkRow is one artwork table row to insert for an item.
type ArtworkRow struct {
	Kind, RelPath string
	Mtime         int64
}

// ArtworkRows builds the artwork rows for poster/backdrop paths. RelPath is
// relative to folder when possible, else the base name; empty paths skipped.
func ArtworkRows(folder, poster, backdrop string) []ArtworkRow {
	out := []ArtworkRow{}
	for _, art := range []struct{ kind, path string }{{"poster", poster}, {"backdrop", backdrop}} {
		if art.path == "" {
			continue
		}
		rel := filepath.Base(art.path)
		if r, e := filepath.Rel(folder, art.path); e == nil {
			rel = filepath.ToSlash(r)
		}
		var mt int64
		if st, e := os.Stat(art.path); e == nil {
			mt = st.ModTime().Unix()
		}
		out = append(out, ArtworkRow{Kind: art.kind, RelPath: rel, Mtime: mt})
	}
	return out
}

// SubtitleRow is one subtitle table row for a media file.
type SubtitleRow struct {
	RelPath, Lang, Label, Format string
	Mtime                        int64
}

// SubtitleRows converts external subtitle files into subtitle rows.
func SubtitleRows(subs []SubFile) []SubtitleRow {
	out := make([]SubtitleRow, 0, len(subs))
	for _, s := range subs {
		var smt int64
		if st, e := os.Stat(s.Path); e == nil {
			smt = st.ModTime().Unix()
		}
		out = append(out, SubtitleRow{
			RelPath: s.Name, Lang: s.Lang, Label: s.Label,
			Format: strings.TrimPrefix(filepath.Ext(s.Name), "."), Mtime: smt,
		})
	}
	return out
}

// StaleFile is a media_file row no longer present in its folder.
type StaleFile struct {
	Rel string
	ID  int64
}

// StaleFiles returns oldByRel entries missing from keep, sorted by rel path.
func StaleFiles(oldByRel map[string]int64, keep map[string]bool) []StaleFile {
	out := []StaleFile{}
	for rel, id := range oldByRel {
		if keep[rel] {
			continue
		}
		out = append(out, StaleFile{Rel: rel, ID: id})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Rel < out[j].Rel })
	return out
}
