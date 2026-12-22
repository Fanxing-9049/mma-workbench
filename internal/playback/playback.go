package playback

import (
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"mma/internal/catalog"
	"mma/internal/emby"
	"mma/internal/media"
)

// File pairs a catalog item row with one of its media_file rows.
type File struct {
	Item map[string]any
	File map[string]any
}

// Deps supplies probing and subtitle lookup callbacks.
type Deps struct {
	Probe           func(mediaFileID int64, hostFile string) media.ProbeInfo
	ProbeStrm       func(mediaFileID int64, hostFile string) media.ProbeInfo
	SubtitleStreams func(mediaFileID int64, embyID, tok string) []map[string]any
}

// Service builds Emby MediaSources payloads.
type Service struct{ d Deps }

// New builds a playback service.
func New(d Deps) *Service { return &Service{d: d} }

// SourcesForFilesProfile builds one MediaSource per file, choosing direct play
// or HLS transcoding based on the client DeviceProfile.
func (s *Service) SourcesForFilesProfile(embyID string, files []File, prof *emby.DeviceProfile, startTicks int64, tok string) []map[string]any {
	out := []map[string]any{}
	for _, ef := range files {
		f := ef.File
		fid := catalog.MapInt64Must(f, "id")
		host := catalog.MapStr(f, "host_path")
		pr := s.d.Probe(fid, host)
		if strings.HasSuffix(strings.ToLower(host), ".strm") {
			pr = s.d.ProbeStrm(fid, host)
		}
		container := strings.TrimPrefix(filepath.Ext(host), ".")
		if container == "" {
			container = pr.Container
		}
		streams := []map[string]any{}
		if pr.VCodec != "" {
			streams = append(streams, map[string]any{
				"Type": "Video", "Index": 0, "Codec": pr.VCodec, "Tag": pr.CodecTag,
				"Width": pr.Width, "Height": pr.Height, "DisplayTitle": pr.VCodec,
				"IsDefault": true,
			})
		}
		if pr.ACodec != "" {
			streams = append(streams, map[string]any{
				"Type": "Audio", "Index": 1, "Codec": pr.ACodec, "DisplayTitle": pr.ACodec,
				"IsDefault": true,
			})
		}
		if s.d.SubtitleStreams != nil {
			streams = append(streams, s.d.SubtitleStreams(fid, embyID, tok)...)
		}
		streamURL := "/emby/Videos/" + url.PathEscape(embyID) + "/stream?Static=true&MediaSourceId=" + strconv.FormatInt(fid, 10)
		if tok != "" {
			streamURL += "&api_key=" + url.QueryEscape(tok)
		}
		direct := emby.ProfileDirectPlay(prof, container, pr.VCodec, pr.ACodec)
		src := map[string]any{
			"Id": strconv.FormatInt(fid, 10), "Name": filepath.Base(host), "Path": streamURL,
			"Protocol": "Http", "Type": "Default", "Container": container,
			"RequiredHttpHeaders": map[string]string{},
			"Size":                catalog.MapInt64Must(f, "size"), "Bitrate": pr.Bitrate,
			"SupportsDirectPlay": direct, "SupportsDirectStream": direct, "SupportsTranscoding": false,
			"DirectStreamUrl": streamURL,
			"RunTimeTicks":    pr.DurationMs * 10000,
			"MediaStreams":    streams,
		}
		if !direct {
			// apiClient.getUrl prepends /emby to relative names, so keep this
			// relative path free of the /emby prefix. HLS playlists cover the
			// whole timeline; clients seek to the resume position themselves.
			transURL := "/Videos/" + url.PathEscape(embyID) + "/master.m3u8?MediaSourceId=" + strconv.FormatInt(fid, 10)
			if startTicks > 0 {
				transURL += "&StartTimeTicks=" + strconv.FormatInt(startTicks, 10)
			}
			if tok != "" {
				transURL += "&api_key=" + url.QueryEscape(tok)
			}
			src["SupportsTranscoding"] = true
			src["TranscodingUrl"] = transURL
			src["TranscodingSubProtocol"] = "hls"
			src["TranscodingContainer"] = "ts"
			src["TranscodingMimeType"] = "application/x-mpegURL"
		}
		out = append(out, src)
	}
	return out
}
