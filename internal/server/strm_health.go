package server

import (
	"bytes"
	"io"
	"os"
	"strings"
	"time"
)

type strmBadEntry struct {
	bad    bool
	reason string
	at     time.Time
}

// mediaHeaderLooksValid recognizes common media container signatures in the
// first bytes of a stream. Remote .strm targets that start with zero padding or
// garbage will fail every demuxer with a generic error; catching it here lets
// callers return a clear message instead of making the client hang.
func mediaHeaderLooksValid(b []byte) bool {
	if len(b) < 8 {
		return false
	}
	allZero := true
	for _, c := range b {
		if c != 0 {
			allZero = false
			break
		}
	}
	if allZero {
		return false
	}
	// Matroska / WebM EBML
	if bytes.Equal(b[:4], []byte{0x1a, 0x45, 0xdf, 0xa3}) {
		return true
	}
	// FLV
	if bytes.Equal(b[:3], []byte("FLV")) {
		return true
	}
	// RIFF (AVI/WAV)
	if bytes.Equal(b[:4], []byte("RIFF")) {
		return true
	}
	// MPEG-TS sync byte
	if b[0] == 0x47 {
		return true
	}
	// MPEG-PS / MPEG video start code
	if b[0] == 0 && b[1] == 0 && b[2] == 1 && (b[3] == 0xba || b[3] == 0xb3) {
		return true
	}
	// ISO BMFF (MP4/MOV/M4V/fMP4): box type at offset 4.
	if len(b) >= 8 {
		switch string(b[4:8]) {
		case "ftyp", "styp", "moov", "mdat", "free", "wide", "skip", "uuid", "sidx":
			return true
		}
	}
	// Some MP4 variants put a small leading box before ftyp.
	if bytes.Contains(b, []byte("ftyp")) {
		return true
	}
	return false
}

// strmBadSource performs a cheap 64-byte Range preflight for a .strm file and
// caches the verdict for 10 minutes keyed by host path + mtime.
func (s *Server) strmBadSource(hostFile string) (bool, string) {
	if !strings.HasSuffix(strings.ToLower(hostFile), ".strm") {
		return false, ""
	}
	st, err := os.Stat(hostFile)
	if err != nil {
		return true, "源文件不存在"
	}
	key := hostFile + "|" + time.Unix(st.ModTime().Unix(), 0).Format("20060102150405")
	now := time.Now()
	s.strmBadMu.Lock()
	if e := s.strmBad[key]; e != nil && now.Sub(e.at) < 10*time.Minute {
		bad, reason := e.bad, e.reason
		s.strmBadMu.Unlock()
		return bad, reason
	}
	s.strmBadMu.Unlock()

	bad, reason := false, ""
	raw := readStrm(hostFile)
	if raw == "" {
		bad, reason = true, "strm 文件为空"
	} else {
		target := raw
		resolved := true
		if strings.Contains(raw, "/api/strm302/") {
			loc := s.strm302LocationCached(raw, false, 10*time.Second)
			if loc == "" {
				resolved = false
			} else {
				target = loc
			}
		}
		if resolved {
			resp, err := s.cdnOpen(target, "bytes=0-63")
			if err == nil {
				defer resp.Body.Close()
				if resp.StatusCode == 200 || resp.StatusCode == 206 {
					buf := make([]byte, 64)
					n, _ := io.ReadFull(resp.Body, buf)
					if n > 0 && !mediaHeaderLooksValid(buf[:n]) {
						bad, reason = true, "媒体头无效（前 64 字节不是可识别的视频容器）"
					}
				}
			}
		}
	}
	s.strmBadMu.Lock()
	if s.strmBad == nil {
		s.strmBad = map[string]*strmBadEntry{}
	}
	s.strmBad[key] = &strmBadEntry{bad: bad, reason: reason, at: now}
	if len(s.strmBad) > 512 {
		for k, e := range s.strmBad {
			if now.Sub(e.at) > 10*time.Minute {
				delete(s.strmBad, k)
			}
		}
	}
	s.strmBadMu.Unlock()
	return bad, reason
}
