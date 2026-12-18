package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ---------------- 入库通知（后端设置 + Telegram） ----------------

func notifyConfig() (enabled bool, token, chat, proxy, apiBase string) {
	m := sysCfgSnapshot()
	v := strings.ToLower(strings.TrimSpace(str(m["notify_enabled"])))
	enabled = v == "1" || v == "true" || v == "on"
	token = strings.TrimSpace(str(m["tg_token"]))
	chat = strings.TrimSpace(str(m["tg_chat_id"]))
	proxy = strings.TrimSpace(str(m["tg_proxy"]))
	apiBase = strings.TrimRight(strings.TrimSpace(str(m["tg_api_base"])), "/")
	if apiBase == "" {
		apiBase = "https://api.telegram.org"
	}
	return
}

func notifyHTTPClient(proxy string) *http.Client {
	tr := &http.Transport{Proxy: nil}
	if proxy != "" {
		if pu, err := url.Parse(proxy); err == nil {
			tr.Proxy = http.ProxyURL(pu)
		}
	}
	return &http.Client{Transport: tr, Timeout: 25 * time.Second}
}

func notifySanitize(s, token string) string {
	if token != "" {
		s = strings.ReplaceAll(s, token, "***")
	}
	return s
}

func sendTGText(token, chat, proxy, apiBase, text string) error {
	form := url.Values{}
	form.Set("chat_id", chat)
	form.Set("text", text)
	form.Set("parse_mode", "HTML")
	form.Set("disable_web_page_preview", "true")
	endpoint := apiBase + "/bot" + token + "/sendMessage"
	req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("build request: %s", notifySanitize(err.Error(), token))
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := notifyHTTPClient(proxy).Do(req)
	if err != nil {
		return fmt.Errorf("telegram request: %s", notifySanitize(err.Error(), token))
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("telegram http %d: %s", resp.StatusCode, notifySanitize(string(body), token))
	}
	var out struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	if json.Unmarshal(body, &out) == nil && !out.OK {
		return fmt.Errorf("telegram: %s", out.Description)
	}
	return nil
}

func sendTGPhoto(token, chat, proxy, apiBase, photoPath, caption string) error {
	st, err := os.Stat(photoPath)
	if err != nil || st.Size() < 1024 {
		return sendTGText(token, chat, proxy, apiBase, caption)
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("chat_id", chat)
	_ = mw.WriteField("caption", caption)
	_ = mw.WriteField("parse_mode", "HTML")
	part, err := mw.CreateFormFile("photo", filepath.Base(photoPath))
	if err != nil {
		return err
	}
	f, err := os.Open(photoPath)
	if err != nil {
		return sendTGText(token, chat, proxy, apiBase, caption)
	}
	_, copyErr := io.Copy(part, f)
	f.Close()
	if copyErr != nil {
		return sendTGText(token, chat, proxy, apiBase, caption)
	}
	mw.Close()
	endpoint := apiBase + "/bot" + token + "/sendPhoto"
	req, err := http.NewRequest(http.MethodPost, endpoint, &buf)
	if err != nil {
		return fmt.Errorf("build request: %s", notifySanitize(err.Error(), token))
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := notifyHTTPClient(proxy).Do(req)
	if err != nil {
		// 图片发送失败时回退纯文本
		if e2 := sendTGText(token, chat, proxy, apiBase, caption); e2 == nil {
			return nil
		}
		return fmt.Errorf("telegram photo request: %s", notifySanitize(err.Error(), token))
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if e2 := sendTGText(token, chat, proxy, apiBase, caption); e2 == nil {
			return nil
		}
		return fmt.Errorf("telegram photo http %d: %s", resp.StatusCode, notifySanitize(string(body), token))
	}
	return nil
}

func notifyEventEnabled(event string) bool {
	m := sysCfgSnapshot()
	key := "notify_new_item"
	label := "新入库"
	if event == "new_episode" {
		key = "notify_new_episode"
		label = "新增集"
	}
	if v, ok := m[key]; ok {
		s := strings.ToLower(strings.TrimSpace(str(v)))
		if s == "0" || s == "false" || s == "off" {
			return false
		}
	}
	_ = label
	return true
}

func notifyLog(itemID int64, pubID, event, title string, ok bool, errText string) {
	if catalogDB == nil {
		return
	}
	okInt := 0
	if ok {
		okInt = 1
	}
	catalogWriteMu.Lock()
	defer catalogWriteMu.Unlock()
	_, _ = catalogDB.Exec(`insert into notify_log(item_id,public_id,event,title,ok,error,created_at) values(?,?,?,?,?,?,?)`,
		itemID, pubID, event, title, okInt, errText, time.Now().Unix())
}

func notifyItemEvent(itemID int64, pubID, event, title, lib, num, posterPath, overview string) {
	enabled, token, chat, proxy, apiBase := notifyConfig()
	if !enabled || token == "" || chat == "" || !notifyEventEnabled(event) {
		return
	}
	label := "新入库"
	if event == "new_episode" {
		label = "新增集 / 新版本"
	}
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
	caption := strings.Join(lines, "\n")
	var err error
	m := sysCfgSnapshot()
	sendPoster := strings.ToLower(strings.TrimSpace(str(m["notify_send_poster"]))) != "0"
	if sendPoster && posterPath != "" {
		err = sendTGPhoto(token, chat, proxy, apiBase, posterPath, caption)
	} else {
		err = sendTGText(token, chat, proxy, apiBase, caption)
	}
	if err != nil {
		log.Printf("[notify] %s %s failed: %v", event, pubID, err)
		notifyLog(itemID, pubID, event, title, false, err.Error())
		return
	}
	log.Printf("[notify] %s %s sent", event, pubID)
	notifyLog(itemID, pubID, event, title, true, "")
}

func handleNotifyTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendErr(w, 405, "method not allowed")
		return
	}
	enabled, token, chat, proxy, apiBase := notifyConfig()
	if !enabled {
		sendJSON(w, 200, map[string]any{"ok": false, "error": "通知未启用"})
		return
	}
	if token == "" || chat == "" {
		sendJSON(w, 200, map[string]any{"ok": false, "error": "TG Token 或 Chat ID 未设置"})
		return
	}
	text := "🔔 <b>MMA 通知测试</b>\n独立媒体库平台通知已接通。"
	if err := sendTGText(token, chat, proxy, apiBase, text); err != nil {
		sendJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true})
}

func handleNotifyLog(w http.ResponseWriter, r *http.Request) {
	rows := []map[string]any{}
	if catalogDB != nil {
		rows = catalogQueryMaps("select id,item_id,public_id,event,title,ok,error,created_at from notify_log order by id desc limit 30")
	}
	sendJSON(w, 200, map[string]any{"items": rows})
}

func handleNotifyImportEmby(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendErr(w, 405, "method not allowed")
		return
	}
	confPath := EmbyNotifyConf
	if strings.TrimSpace(confPath) == "" {
		confPath = envOr("MMA_EMBY_NOTIFY_CONF", "/emby/emby_notify-main/user.conf")
	}
	b, err := os.ReadFile(confPath)
	if err != nil {
		sendJSON(w, 200, map[string]any{"ok": false, "error": "读取失败: " + err.Error()})
		return
	}
	token, chat := "", ""
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "TG_TOKEN=") {
			token = strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "TG_TOKEN=")), `"'`)
		}
		if strings.HasPrefix(line, "TG_CHAT_ID=") {
			chat = strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "TG_CHAT_ID=")), `"'`)
		}
	}
	if token == "" || chat == "" {
		sendJSON(w, 200, map[string]any{"ok": false, "error": "user.conf 里没有找到 TG_TOKEN / TG_CHAT_ID"})
		return
	}
	sysCfgMu.Lock()
	sysCfg["tg_token"] = token
	sysCfg["tg_chat_id"] = chat
	if strings.TrimSpace(str(sysCfg["tg_proxy"])) == "" {
		sysCfg["tg_proxy"] = "http://127.0.0.1:7890"
	}
	err = writeSysCfgLocked()
	sysCfgMu.Unlock()
	if err != nil {
		sendJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "tg_token_set": true, "tg_chat_id": chat})
}
