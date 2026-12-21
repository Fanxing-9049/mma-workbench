package server

import (
	"net/http"

	"mma/internal/emby"
)

// Thin aliases over internal/emby so existing call sites stay put.
const embyCookieName = emby.CookieName

var (
	playlistPrefixRe = emby.PlaylistPrefixRe
	hexIDRe          = emby.HexIDRe
	digitIDRe        = emby.DigitIDRe
)

func embyTokenFromRequest(r *http.Request) string { return emby.TokenFromRequest(r) }

func embyLibID(name string) string { return emby.LibID(name) }

func embySeriesID(lib, key string) string { return emby.SeriesID(lib, key) }

func embyParseSeriesID(id string) (lib, key string, ok bool) { return emby.ParseSeriesID(id) }

func embySeasonID(lib, key string, season int) string { return emby.SeasonID(lib, key, season) }

func embyParseSeasonID(id string) (lib, key string, season int, ok bool) {
	return emby.ParseSeasonID(id)
}

func embyParseEpisodeID(id string) (pub string, fid int64, ok bool) {
	return emby.ParseEpisodeID(id)
}

func embyPersonID(name string) string { return emby.PersonID(name) }

func embyPersonName(id string) string { return emby.PersonName(id) }

func embyPersonJunk(name string) bool { return emby.PersonJunk(name) }

func embySubtitleIndex(tail string) (fidStr, idxStr string, ok bool) {
	return emby.SubtitleIndex(tail)
}
