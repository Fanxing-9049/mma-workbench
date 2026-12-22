package emby

import (
	"path/filepath"
	"strconv"
	"strings"

	"mma/internal/catalog"
)

// SubtitleStreams builds Emby MediaStream entries for subtitle rows (rel_path,
// lang, label, format) registered against media file fid. Returns nil when
// there are no rows. Index starts at 2; the first track is default; language
// falls back to "chi", display title to rel_path; codec falls back to srt.
func SubtitleStreams(rows []map[string]any, fid int64, embyID, tok string) []map[string]any {
	if len(rows) == 0 {
		return nil
	}
	out := []map[string]any{}
	for i, row := range rows {
		rel := catalog.MapStr(row, "rel_path")
		codec := strings.ToLower(catalog.MapStr(row, "format"))
		if codec == "" {
			codec = strings.TrimPrefix(strings.ToLower(filepath.Ext(rel)), ".")
		}
		if codec != "vtt" && codec != "ass" && codec != "ssa" {
			codec = "srt"
		}
		u := "/emby/Videos/" + embyID + "/" + strconv.FormatInt(fid, 10) + "/Subtitles/" + strconv.Itoa(i) + "/Stream.vtt"
		if tok != "" {
			u += "?api_key=" + tok
		}
		lang := catalog.MapStr(row, "lang")
		if lang == "" {
			lang = "chi"
		}
		disp := catalog.MapStr(row, "label")
		if disp == "" {
			disp = rel
		}
		out = append(out, map[string]any{
			"Type": "Subtitle", "Index": 2 + i, "Codec": codec, "Language": lang,
			"DisplayTitle": disp, "IsExternal": true,
			"DeliveryUrl": u,
			"IsDefault":   i == 0, "IsForced": false,
		})
	}
	return out
}
