// Package emby holds Emby-compat primitives that do not touch server state:
// opaque id encoding/decoding, token extraction from requests and person ids.
package emby

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// CookieName is the Emby-compat auth cookie.
const CookieName = "mma_emby_token"

var (
	PlaylistPrefixRe = regexp.MustCompile(`^([A-Za-z0-9]+)-`)
	HexIDRe          = regexp.MustCompile(`^[0-9a-fA-F]{4,64}$`)
	DigitIDRe        = regexp.MustCompile(`^\d{1,12}$`)
)

// LibID returns the short hex id for a library name.
func LibID(name string) string {
	sum := sha1.Sum([]byte("lib|" + name))
	return hex.EncodeToString(sum[:8])
}

func SeriesID(lib, key string) string {
	return "sr_" + base64.RawURLEncoding.EncodeToString([]byte(lib+"\x00"+key))
}

func ParseSeriesID(id string) (lib, key string, ok bool) {
	if !strings.HasPrefix(id, "sr_") {
		return "", "", false
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(id, "sr_"))
	if err != nil {
		return "", "", false
	}
	parts := strings.SplitN(string(b), "\x00", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	return parts[0], parts[1], true
}

func SeasonID(lib, key string, season int) string {
	return "se_" + base64.RawURLEncoding.EncodeToString([]byte(lib+"\x00"+key)) + "." + strconv.Itoa(season)
}

func ParseSeasonID(id string) (lib, key string, season int, ok bool) {
	if !strings.HasPrefix(id, "se_") {
		return "", "", 0, false
	}
	rest := strings.TrimPrefix(id, "se_")
	i := strings.LastIndex(rest, ".")
	if i <= 0 {
		return "", "", 0, false
	}
	n, err := strconv.Atoi(rest[i+1:])
	if err != nil || n < 0 {
		return "", "", 0, false
	}
	b, err := base64.RawURLEncoding.DecodeString(rest[:i])
	if err != nil {
		return "", "", 0, false
	}
	parts := strings.SplitN(string(b), "\x00", 2)
	if len(parts) != 2 {
		return "", "", 0, false
	}
	return parts[0], parts[1], n, true
}

func ParseEpisodeID(id string) (pub string, fid int64, ok bool) {
	rest := strings.TrimPrefix(id, "ep_")
	i := strings.LastIndex(rest, "_")
	if i <= 0 {
		return "", 0, false
	}
	fid, err := strconv.ParseInt(rest[i+1:], 10, 64)
	if err != nil || fid <= 0 {
		return "", 0, false
	}
	return rest[:i], fid, true
}

func PersonID(name string) string {
	return "person-" + base64.RawURLEncoding.EncodeToString([]byte(name))
}

func PersonName(id string) string {
	if !strings.HasPrefix(id, "person-") {
		return ""
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(id, "person-"))
	if err != nil {
		return ""
	}
	return string(b)
}

func PersonJunk(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || name == "未知演员" {
		return true
	}
	for _, p := range []string{"▼", "▲", "※", "その他"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// SubtitleIndex parses tails after /Videos/{id}/ for a subtitle stream request.
func SubtitleIndex(tail string) (fidStr, idxStr string, ok bool) {
	parts := strings.Split(strings.Trim(tail, "/"), "/")
	if len(parts) != 4 || !strings.EqualFold(parts[1], "Subtitles") || !strings.EqualFold(parts[3], "Stream.vtt") {
		return "", "", false
	}
	return parts[0], parts[2], true
}

// TokenFromRequest extracts the Emby token from headers, query or cookie.
func TokenFromRequest(r *http.Request) string {
	for _, h := range []string{"X-Emby-Token", "X-MediaBrowser-Token", "X-Emby-Api-Key"} {
		if v := strings.TrimSpace(r.Header.Get(h)); v != "" {
			return v
		}
	}
	for _, h := range []string{"X-Emby-Authorization", "Authorization"} {
		v := strings.TrimSpace(r.Header.Get(h))
		if v == "" {
			continue
		}
		low := strings.ToLower(v)
		if i := strings.Index(low, "token="); i >= 0 {
			rest := strings.TrimLeft(v[i+len("token="):], " \"")
			if j := strings.IndexAny(rest, "\","); j >= 0 {
				rest = rest[:j]
			}
			rest = strings.TrimSpace(rest)
			if rest != "" {
				return rest
			}
		}
	}
	q := r.URL.Query()
	for _, k := range []string{"api_key", "X-Emby-Token", "x-emby-token"} {
		if v := strings.TrimSpace(q.Get(k)); v != "" {
			return v
		}
	}
	if c, err := r.Cookie(CookieName); err == nil && c.Value != "" {
		return c.Value
	}
	return ""
}
