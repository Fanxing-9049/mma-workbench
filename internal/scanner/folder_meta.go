package scanner

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"mma/internal/catalog"
	nfopkg "mma/internal/nfo"
	"mma/internal/store"
)

// FolderMeta is the derived metadata of one folder that directly holds videos.
type FolderMeta struct {
	Videos     []string
	Base       string
	MetaDir    string
	Title      string
	Num        string
	Ov         string
	PosterPath string
	Backdrop   string
	HasPoster  int
	HasOv      int
	Year       int64
	Premiere   int64
	NfoMtime   int64
	Newest     int64
	DirMtime   int64
	Tags       string
	Genres     string
	Actors     string
	ItemSeason int
	SeriesKey  string
	Nfo        map[string]any
}

func isDigitsStr(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// ReadFolderMeta inspects folder (inside root, slash rel path relDir): video
// list, NFO metadata (from the parent folder for season dirs), artwork paths,
// year/premiere dates and mtimes. Videos is empty when the folder has none.
func ReadFolderMeta(folder, root, relDir string) (*FolderMeta, error) {
	ents, err := os.ReadDir(folder)
	if err != nil {
		return nil, err
	}
	names := []string{}
	videos := []string{}
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		names = append(names, e.Name())
		if nfopkg.HasVideoExt(e.Name()) {
			videos = append(videos, e.Name())
		}
	}
	if len(videos) == 0 {
		return &FolderMeta{Videos: videos}, nil
	}
	sort.Strings(videos)
	base := filepath.Base(folder)
	metaDir := folder
	metaNames := names
	if catalog.IsSeasonFolderName(base) {
		parent := filepath.Dir(folder)
		if parent != folder && store.DirExists(parent) && strings.HasPrefix(filepath.Clean(parent), filepath.Clean(root)) {
			if pents, e := os.ReadDir(parent); e == nil {
				pn := []string{}
				for _, pe := range pents {
					if !pe.IsDir() {
						pn = append(pn, pe.Name())
					}
				}
				metaDir = parent
				metaNames = pn
			}
		}
	}
	nfo := nfopkg.NfoFull(metaDir)
	nfoPath := FindNfoFile(metaDir)
	title := strings.TrimSpace(catalog.MapStr(nfo, "title"))
	if title == "" {
		if catalog.IsSeasonFolderName(base) {
			title = filepath.Base(metaDir)
		} else {
			title = base
		}
	}
	num := strings.TrimSpace(catalog.MapStr(nfo, "num"))
	if num == "" {
		num = base
	}
	ov := strings.TrimSpace(catalog.MapStr(nfo, "plot"))
	if ov == "" {
		ov = strings.TrimSpace(catalog.MapStr(nfo, "outline"))
	}
	ov = store.CleanPlot(ov)
	posterPath := nfopkg.FindPoster(metaDir, metaNames)
	backdropPath := nfopkg.FindArt(metaDir, []string{"fanart", "backdrop", "thumb"})
	hasPoster := 0
	if posterPath != "" {
		hasPoster = 1
	}
	hasOv := 0
	if ov != "" {
		hasOv = 1
	}
	var year int64
	if y := strings.TrimSpace(catalog.MapStr(nfo, "year")); isDigitsStr(y) {
		year, _ = strconv.ParseInt(y, 10, 64)
	}
	premiere := ParsePremiereValue(nfo["premiered"])
	var nfoMtime int64
	if nfoPath != "" {
		if st, e := os.Stat(nfoPath); e == nil {
			nfoMtime = st.ModTime().Unix()
		}
	}
	var newest int64
	for _, v := range videos {
		if st, e := os.Stat(filepath.Join(folder, v)); e == nil && st.ModTime().Unix() > newest {
			newest = st.ModTime().Unix()
		}
	}
	if newest == 0 {
		newest = time.Now().Unix()
	}
	var dirMtime int64
	if st, e := os.Stat(folder); e == nil {
		dirMtime = st.ModTime().Unix()
	}
	itemSeason := 0
	if se, ok := catalog.FolderSeason(filepath.ToSlash(relDir) + "/x"); ok {
		itemSeason = se
	}
	return &FolderMeta{
		Videos: videos, Base: base, MetaDir: metaDir,
		Title: title, Num: num, Ov: ov, PosterPath: posterPath, Backdrop: backdropPath,
		HasPoster: hasPoster, HasOv: hasOv, Year: year, Premiere: premiere,
		NfoMtime: nfoMtime, Newest: newest, DirMtime: dirMtime,
		Tags:       nfopkg.JSONStringArray(nfopkg.Strings(nfo, "tags")),
		Genres:     nfopkg.JSONStringArray(nfopkg.Strings(nfo, "genres")),
		Actors:     nfopkg.JSONStringArray(nfopkg.Strings(nfo, "actors")),
		ItemSeason: itemSeason,
		SeriesKey:  catalog.SeriesKeyForItem(title, relDir),
		Nfo:        nfo,
	}, nil
}
