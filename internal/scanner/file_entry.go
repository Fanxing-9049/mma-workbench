package scanner

import (
	"os"
	"path/filepath"
	"strings"

	"mma/internal/catalog"
	"mma/internal/folder"
	nfopkg "mma/internal/nfo"
)

// FileEntry is the derived metadata of one video file inside a folder.
type FileEntry struct {
	Name, RelKey, HostPath string
	Size, Mtime            int64
	Kind, StrmURL          string
	Container              string
	EpSeason, EpNo         int
	IsPrimary, HasSub      int
	VersionLabel           string
	Subs                   []SubFile
}

// MediaFileFor inspects one video file name inside dir (slash relDir
// relative to the library root). itemSeason overrides the parsed season when
// positive; primary marks the first file of the folder.
func MediaFileFor(dir, relDir, name string, itemSeason int, primary bool) FileEntry {
	relKey := filepath.ToSlash(name)
	hostPath := filepath.Join(dir, name)
	var sz, mt int64
	if st, _ := os.Stat(hostPath); st != nil {
		sz = st.Size()
		mt = st.ModTime().Unix()
	}
	kind := "local"
	strmURL := ""
	if strings.HasSuffix(strings.ToLower(name), ".strm") {
		kind = "strm"
		strmURL = folder.ReadStrm(hostPath)
	}
	isPrimary := 0
	if primary {
		isPrimary = 1
	}
	subs := ListSubs(hostPath)
	hasSub := 0
	if len(subs) > 0 {
		hasSub = 1
	}
	container := strings.TrimPrefix(filepath.Ext(name), ".")
	epSeason, epNo := itemSeason, 0
	// A multi-part movie (cd1/cd2/Part 3) is not an episode, even when the
	// filename starts with a number like a date (27 07 2025 ... cd1).
	if _, isPart := catalog.PartInfo(name); isPart {
		if se, ep, ok := catalog.EpisodeInfo(filepath.ToSlash(filepath.Join(relDir, name))); ok {
			epSeason, epNo = se, ep
			if itemSeason > 0 {
				epSeason = itemSeason
			}
		}
	} else if se, ep, ok := catalog.EpisodeInfoLoose(filepath.ToSlash(filepath.Join(relDir, name))); ok {
		epSeason, epNo = se, ep
		if itemSeason > 0 {
			epSeason = itemSeason
		}
	}
	return FileEntry{
		Name: name, RelKey: relKey, HostPath: hostPath, Size: sz, Mtime: mt,
		Kind: kind, StrmURL: strmURL, Container: container,
		EpSeason: epSeason, EpNo: epNo, IsPrimary: isPrimary, HasSub: hasSub,
		VersionLabel: nfopkg.VerLabel(name, 0, 0), Subs: subs,
	}
}
