package notify

import (
	"fmt"
	"strings"

	"mma/internal/store"
)

// Enabled reports whether Telegram notifications are switched on.
func Enabled(m map[string]any) bool {
	v := strings.ToLower(strings.TrimSpace(store.PyStr(m["notify_enabled"])))
	return v == "1" || v == "true" || v == "on"
}

// EventEnabled reports whether a given item event should be pushed.
func EventEnabled(m map[string]any, event string) bool {
	key := "notify_new_item"
	if event == "new_episode" {
		key = "notify_new_episode"
	}
	if v, ok := m[key]; ok {
		t := strings.ToLower(strings.TrimSpace(store.PyStr(v)))
		if t == "0" || t == "false" || t == "off" {
			return false
		}
	}
	return true
}

// ItemCaption renders the HTML caption for an item push.
func ItemCaption(label, title, lib, num, overview string) string {
	esc := func(s string) string {
		s = strings.ReplaceAll(s, "&", "&amp;")
		s = strings.ReplaceAll(s, "<", "&lt;")
		s = strings.ReplaceAll(s, ">", "&gt;")
		return s
	}
	lines := []string{fmt.Sprintf("🎬 <b>%s</b>", label), fmt.Sprintf("<b>标题</b>：%s", esc(title))}
	if lib != "" {
		lines = append(lines, fmt.Sprintf("<b>媒体库</b>：%s", esc(lib)))
	}
	if num != "" {
		lines = append(lines, fmt.Sprintf("<b>编号</b>：%s", esc(num)))
	}
	if overview != "" {
		overview = strings.TrimSpace(overview)
		if len([]rune(overview)) > 180 {
			overview = string([]rune(overview)[:180]) + "…"
		}
		lines = append(lines, esc(overview))
	}
	return strings.Join(lines, "\n")
}

// ParseEmbyUserConf extracts TG_TOKEN / TG_CHAT_ID from an emby_notify user.conf body.
func ParseEmbyUserConf(body string) (token, chat string) {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "TG_TOKEN=") {
			token = strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "TG_TOKEN=")), `"'`)
		}
		if strings.HasPrefix(line, "TG_CHAT_ID=") {
			chat = strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "TG_CHAT_ID=")), `"'`)
		}
	}
	return
}
