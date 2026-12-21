package media

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type ProbeInfo struct {
	Width      int64
	Height     int64
	DurationMs int64
	Bitrate    int64
	VCodec     string
	ACodec     string
	CodecTag   string
	Container  string
	Error      string
}

// FFprobeBin returns the ffprobe executable (MMA_FFPROBE overrides).
func FFprobeBin() string {
	if v := strings.TrimSpace(os.Getenv("MMA_FFPROBE")); v != "" {
		return v
	}
	return "ffprobe"
}

// FFmpegBin returns the ffmpeg executable (MMA_FFMPEG overrides).
func FFmpegBin() string {
	if v := strings.TrimSpace(os.Getenv("MMA_FFMPEG")); v != "" {
		return v
	}
	return "ffmpeg"
}

func ProbeFile(hostFile string) ProbeInfo {
	return ProbeInput(hostFile, "", 4*time.Second)
}

func ProbeInput(input, ua string, timeout time.Duration) ProbeInfo {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	args := []string{"-v", "error"}
	if ua != "" {
		args = append(args, "-user_agent", ua)
	}
	args = append(args, "-show_entries", "format=duration,bit_rate,format_name:stream=codec_type,codec_name,codec_tag_string,width,height",
		"-of", "json", input)
	cmd := exec.CommandContext(ctx, FFprobeBin(), args...)
	out, err := cmd.Output()
	if err != nil {
		msg := "ffprobe failed"
		if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
			msg = strings.TrimSpace(string(ee.Stderr))
		} else if err != nil {
			msg = err.Error()
		}
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return ProbeInfo{Error: msg}
	}
	var res struct {
		Format struct {
			Duration   string `json:"duration"`
			BitRate    string `json:"bit_rate"`
			FormatName string `json:"format_name"`
		} `json:"format"`
		Streams []struct {
			CodecType      string `json:"codec_type"`
			CodecName      string `json:"codec_name"`
			CodecTagString string `json:"codec_tag_string"`
			Width          int64  `json:"width"`
			Height         int64  `json:"height"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return ProbeInfo{Error: "ffprobe json: " + err.Error()}
	}
	info := ProbeInfo{Container: res.Format.FormatName}
	if f, err := strconv.ParseFloat(strings.TrimSpace(res.Format.Duration), 64); err == nil && f > 0 {
		info.DurationMs = int64(f * 1000)
	}
	if br, err := strconv.ParseInt(strings.TrimSpace(res.Format.BitRate), 10, 64); err == nil {
		info.Bitrate = br
	}
	for _, st := range res.Streams {
		if st.CodecType == "video" && info.VCodec == "" {
			info.VCodec = st.CodecName
			info.CodecTag = st.CodecTagString
			info.Width = st.Width
			info.Height = st.Height
		}
		if st.CodecType == "audio" && info.ACodec == "" {
			info.ACodec = st.CodecName
		}
	}
	if info.VCodec == "" && info.ACodec == "" {
		info.Error = "no media streams"
	}
	return info
}
