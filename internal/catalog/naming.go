// Package catalog holds catalog schema DDL, in-place schema migration and the
// pure naming/episode parsing helpers shared by scanning, media and Emby
// compatibility code.
package catalog

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var (
	catEpisodeRe   = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])s(\d{1,3})[ ._-]*e(\d{1,4})(?:[^0-9]|$)`)
	catEpisodeOnly = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])ep?[ ._-]*(\d{1,4})(?:[^0-9]|$)`)
	catEpisodeCnRe = regexp.MustCompile(`第\s*(\d{1,4})\s*集`)
	catEpisodeBare = regexp.MustCompile(`^(\d{1,4})(?:[^0-9]|$)`)
	catPartRe      = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:cd|disc|disk|part|pt)[ ._-]*(\d{1,3})(?:[^0-9]|$)`)
	catPartTokenRe = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])((?:cd|disc|disk|part|pt)[ ._-]*(\d{1,3}))(?:[^0-9]|$)`)
)

// EpisodeInfoOrPart falls back to multi-part movie markers when the file
// name carries no SxxExx/EPxx/第N集 episode pattern.
func EpisodeInfoOrPart(p string) (season, episode int, ok bool) {
	if s, e, ok := EpisodeInfoLoose(p); ok {
		return s, e, true
	}
	if n, ok := PartInfo(p); ok {
		return 1, n, true
	}
	return 0, 0, false
}

// PartLabel returns the original multi-part marker (cd1, Disc 2, Part 3)
// so the UI can show it instead of an episode label.
func PartLabel(p string) string {
	base := strings.TrimSpace(strings.TrimSuffix(filepath.Base(p), filepath.Ext(p)))
	if m := catPartTokenRe.FindStringSubmatch(base); len(m) > 1 {
		return strings.Join(strings.Fields(strings.TrimSpace(m[1])), " ")
	}
	return ""
}

// PartInfo recognizes multi-part movie markers (CD1, Disc 2, Part 3, PT4)
// in a file name. Returns the 1-based part number.
func PartInfo(p string) (int, bool) {
	base := strings.TrimSpace(strings.TrimSuffix(filepath.Base(p), filepath.Ext(p)))
	if m := catPartRe.FindStringSubmatch(base); len(m) > 1 {
		n, _ := strconv.Atoi(m[1])
		if n > 0 {
			return n, true
		}
	}
	return 0, false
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

func IsSeasonFolderName(s string) bool {
	l := strings.ToLower(strings.TrimSpace(s))
	if l == "specials" || l == "special" {
		return true
	}
	if strings.HasPrefix(l, "season") {
		rest := strings.TrimSpace(strings.TrimPrefix(l, "season"))
		i := 0
		for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
			i++
		}
		if i > 0 {
			return true
		}
	}
	if len(l) >= 2 && l[0] == 's' && isDigits(l[1:]) {
		return true
	}
	return false
}

func FolderSeason(p string) (int, bool) {
	dir := filepath.Dir(filepath.ToSlash(p))
	parts := strings.Split(dir, "/")
	for i := len(parts) - 1; i >= 0; i-- {
		part := strings.TrimSpace(parts[i])
		l := strings.ToLower(part)
		if l == "specials" || l == "special" {
			return 0, true
		}
		if strings.HasPrefix(l, "season") {
			rest := strings.TrimSpace(strings.TrimPrefix(l, "season"))
			j := 0
			for j < len(rest) && rest[j] >= '0' && rest[j] <= '9' {
				j++
			}
			if j > 0 {
				if n, err := strconv.Atoi(rest[:j]); err == nil {
					return n, true
				}
			}
		}
		if len(l) >= 2 && l[0] == 's' && isDigits(l[1:]) {
			if n, err := strconv.Atoi(l[1:]); err == nil {
				return n, true
			}
		}
	}
	return 0, false
}

func SeasonRank(s string) int {
	l := strings.ToLower(strings.TrimSpace(s))
	if strings.HasPrefix(l, "season") {
		rest := strings.TrimSpace(strings.TrimPrefix(l, "season"))
		j := 0
		for j < len(rest) && rest[j] >= '0' && rest[j] <= '9' {
			j++
		}
		if j > 0 {
			if n, err := strconv.Atoi(rest[:j]); err == nil {
				return n
			}
		}
	}
	return 0
}

func EpisodeInfoLoose(p string) (season, episode int, ok bool) {
	if s, e, ok := EpisodeInfo(p); ok {
		if fs, ok2 := FolderSeason(p); ok2 {
			s = fs
		}
		return s, e, true
	}
	base := strings.TrimSpace(strings.TrimSuffix(filepath.Base(p), filepath.Ext(p)))
	if m := catEpisodeBare.FindStringSubmatch(base); len(m) > 1 {
		e, _ := strconv.Atoi(m[1])
		if e > 0 {
			s := 1
			if fs, ok2 := FolderSeason(p); ok2 {
				s = fs
			}
			return s, e, true
		}
	}
	return 0, 0, false
}

// EpisodeInfo recognizes S01E02 / E02 / 第2集 in file names.
func EpisodeInfo(p string) (season, episode int, ok bool) {
	base := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
	if m := catEpisodeRe.FindStringSubmatch(base); len(m) > 2 {
		s, _ := strconv.Atoi(m[1])
		e, _ := strconv.Atoi(m[2])
		return s, e, e > 0
	}
	if m := catEpisodeCnRe.FindStringSubmatch(base); len(m) > 1 {
		e, _ := strconv.Atoi(m[1])
		return 1, e, e > 0
	}
	if m := catEpisodeOnly.FindStringSubmatch(base); len(m) > 1 {
		e, _ := strconv.Atoi(m[1])
		return 1, e, e > 0
	}
	return 0, 0, false
}

var numRe = regexp.MustCompile(`^([A-Za-z0-9]+-\d+)`)

// NumOf extracts the leading episode code (e.g. "S01E03") from a name.
func NumOf(name string) string {
	if m := numRe.FindStringSubmatch(strings.TrimSpace(name)); len(m) > 1 {
		return m[1]
	}
	return ""
}

// CatFirst returns the first non-empty string.
func CatFirst(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}
