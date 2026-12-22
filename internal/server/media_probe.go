package server

import (
	"mma/internal/media"
	"os"
	"strings"
	"time"
)

type mediaProbeInfo = media.ProbeInfo

// mediaProbeCached returns cached ffprobe metadata for a media_file row and
// refreshes it when the file mtime changed. Remote .strm sources are skipped.
func (s *Server) mediaProbeCached(mediaFileID int64, hostFile string) mediaProbeInfo {
	if mediaFileID <= 0 || hostFile == "" || strings.HasSuffix(strings.ToLower(hostFile), ".strm") {
		return mediaProbeInfo{}
	}
	c := s.catUsable()
	if c == nil || c.db == nil {
		return mediaProbeInfo{}
	}
	st, err := os.Stat(hostFile)
	if err != nil {
		return mediaProbeInfo{}
	}
	mtime := st.ModTime().Unix()
	var cached mediaProbeInfo
	var probedAt int64
	err = c.db.QueryRow(`select width,height,duration_ms,bitrate,video_codec,audio_codec,codec_tag,container,probed_at,error from media_probe where media_file_id=? and probed_mtime=?`, mediaFileID, mtime).
		Scan(&cached.Width, &cached.Height, &cached.DurationMs, &cached.Bitrate, &cached.VCodec, &cached.ACodec, &cached.CodecTag, &cached.Container, &probedAt, &cached.Error)
	if err == nil {
		if cached.Error == "" || time.Since(time.Unix(probedAt, 0)) < 10*time.Minute {
			return cached
		}
	}
	info := probeMediaFile(hostFile)
	probedAt = time.Now().Unix()
	_, _ = c.db.Exec(`insert into media_probe(media_file_id,width,height,duration_ms,bitrate,video_codec,audio_codec,codec_tag,container,probed_mtime,probed_at,error)
		values(?,?,?,?,?,?,?,?,?,?,?,?)
		on conflict(media_file_id) do update set width=excluded.width,height=excluded.height,duration_ms=excluded.duration_ms,bitrate=excluded.bitrate,
			video_codec=excluded.video_codec,audio_codec=excluded.audio_codec,codec_tag=excluded.codec_tag,container=excluded.container,
			probed_mtime=excluded.probed_mtime,probed_at=excluded.probed_at,error=excluded.error`,
		mediaFileID, info.Width, info.Height, info.DurationMs, info.Bitrate, info.VCodec, info.ACodec, info.CodecTag, info.Container, mtime, probedAt, info.Error)
	if info.Error == "" {
		c.wq.Lock()
		_, _ = c.db.Exec("update media_file set width=?,height=? where id=? and (width=0 or height=0)", info.Width, info.Height, mediaFileID)
		c.wq.Unlock()
	}
	return info
}

// mediaProbeStrmCached probes a .strm target over HTTP and caches the result
// against the .strm file mtime. Emby needs the codec before deciding direct
// play vs transcode, while the regular scanner intentionally skips .strm.
func (s *Server) mediaProbeStrmCached(mediaFileID int64, hostFile string) mediaProbeInfo {
	return s.mediaProbeStrmCachedTimeout(mediaFileID, hostFile, 12*time.Second)
}

// mediaProbeStrmCachedTimeout is the bounded variant used on the playback hot
// path: a missing probe must not stall the player for the full 12s probe.
func (s *Server) mediaProbeStrmCachedTimeout(mediaFileID int64, hostFile string, timeout time.Duration) mediaProbeInfo {
	if mediaFileID <= 0 || hostFile == "" || !strings.HasSuffix(strings.ToLower(hostFile), ".strm") {
		return mediaProbeInfo{}
	}
	c := s.catUsable()
	if c == nil || c.db == nil {
		return mediaProbeInfo{}
	}
	st, err := os.Stat(hostFile)
	if err != nil {
		return mediaProbeInfo{}
	}
	mtime := st.ModTime().Unix()
	var cached mediaProbeInfo
	var probedAt int64
	err = c.db.QueryRow(`select width,height,duration_ms,bitrate,video_codec,audio_codec,codec_tag,container,probed_at,error from media_probe where media_file_id=? and probed_mtime=?`, mediaFileID, mtime).
		Scan(&cached.Width, &cached.Height, &cached.DurationMs, &cached.Bitrate, &cached.VCodec, &cached.ACodec, &cached.CodecTag, &cached.Container, &probedAt, &cached.Error)
	if err == nil {
		if cached.Error == "" || time.Since(time.Unix(probedAt, 0)) < 10*time.Minute {
			return cached
		}
	}
	raw := readStrm(hostFile)
	if raw == "" {
		return mediaProbeInfo{}
	}
	input := raw
	if strings.Contains(raw, "/api/strm302/") {
		if loc := s.strm302LocationCached(raw, false, 20*time.Second); loc != "" {
			input = loc
		}
	}
	info := probeMediaInput(input, cdnUA, timeout)
	probedAt = time.Now().Unix()
	_, _ = c.db.Exec(`insert into media_probe(media_file_id,width,height,duration_ms,bitrate,video_codec,audio_codec,codec_tag,container,probed_mtime,probed_at,error)
		values(?,?,?,?,?,?,?,?,?,?,?,?)
		on conflict(media_file_id) do update set width=excluded.width,height=excluded.height,duration_ms=excluded.duration_ms,bitrate=excluded.bitrate,
			video_codec=excluded.video_codec,audio_codec=excluded.audio_codec,codec_tag=excluded.codec_tag,container=excluded.container,
			probed_mtime=excluded.probed_mtime,probed_at=excluded.probed_at,error=excluded.error`,
		mediaFileID, info.Width, info.Height, info.DurationMs, info.Bitrate, info.VCodec, info.ACodec, info.CodecTag, info.Container, mtime, probedAt, info.Error)
	return info
}

func probeMediaFile(hostFile string) mediaProbeInfo { return media.ProbeFile(hostFile) }

func probeMediaInput(input, ua string, timeout time.Duration) mediaProbeInfo {
	return media.ProbeInput(input, ua, timeout)
}

// mediaProbesForFiles loads probe rows for a detail page in one query.
func (s *Server) mediaProbesForFiles(files []map[string]any) map[int64]mediaProbeInfo {
	out := map[int64]mediaProbeInfo{}
	c := s.catUsable()
	if c == nil || len(files) == 0 {
		return out
	}
	ids := make([]any, 0, len(files))
	ph := make([]string, 0, len(files))
	for _, f := range files {
		ids = append(ids, mapInt64Must(f, "id"))
		ph = append(ph, "?")
	}
	for _, r := range c.queryMaps("select * from media_probe where media_file_id in ("+strings.Join(ph, ",")+")", ids...) {
		out[mapInt64Must(r, "media_file_id")] = mediaProbeInfo{
			Width: mapInt64Must(r, "width"), Height: mapInt64Must(r, "height"),
			DurationMs: mapInt64Must(r, "duration_ms"), Bitrate: mapInt64Must(r, "bitrate"),
			VCodec: mapStr(r, "video_codec"), ACodec: mapStr(r, "audio_codec"),
			CodecTag: mapStr(r, "codec_tag"), Container: mapStr(r, "container"), Error: mapStr(r, "error"),
		}
	}
	return out
}
