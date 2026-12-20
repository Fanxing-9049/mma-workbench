package server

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

// ---- 入库通知（后端设置 + Telegram） ----

func (s *Server) notifyConfig() (enabled bool, token, chat, proxy, apiBase string) {
	m := s.sysCfgSnapshot()
	v := strings.ToLower(strings.TrimSpace(pyStr(m["notify_enabled"])))
	enabled = v == "1" || v == "true" || v == "on"
	token = strings.TrimSpace(pyStr(m["tg_token"]))
	chat = strings.TrimSpace(pyStr(m["tg_chat_id"]))
	proxy = strings.TrimSpace(pyStr(m["tg_proxy"]))
	apiBase = strings.TrimRight(strings.TrimSpace(pyStr(m["tg_api_base"])), "/")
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

func (s *Server) notifyEventEnabled(event string) bool {
	m := s.sysCfgSnapshot()
	key := "notify_new_item"
	if event == "new_episode" {
		key = "notify_new_episode"
	}
	if v, ok := m[key]; ok {
		t := strings.ToLower(strings.TrimSpace(pyStr(v)))
		if t == "0" || t == "false" || t == "off" {
			return false
		}
	}
	return true
}

func (s *Server) notifyLog(itemID int64, pubID, event, title string, ok bool, errText string) {
	c := s.catUsable()
	if c == nil {
		return
	}
	okInt := 0
	if ok {
		okInt = 1
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, _ = c.db.Exec(`insert into notify_log(item_id,public_id,event,title,ok,error,created_at) values(?,?,?,?,?,?,?)`,
		itemID, pubID, event, title, okInt, errText, time.Now().Unix())
	if !ok {
		s.emit("error", "notify", "notify.failed", "TG 通知发送失败: "+errText,
			map[string]any{"event": event, "title": title, "public_id": pubID})
	}
}

func (s *Server) notifyItemEvent(itemID int64, pubID, event, title, lib, num, posterPath, overview string) {
	enabled, token, chat, proxy, apiBase := s.notifyConfig()
	if !enabled || token == "" || chat == "" || !s.notifyEventEnabled(event) {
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
	m := s.sysCfgSnapshot()
	sendPoster := strings.ToLower(strings.TrimSpace(pyStr(m["notify_send_poster"]))) != "0"
	if sendPoster && posterPath != "" {
		err = sendTGPhoto(token, chat, proxy, apiBase, posterPath, caption)
	} else {
		err = sendTGText(token, chat, proxy, apiBase, caption)
	}
	if err != nil {
		log.Printf("[notify] %s %s failed: %v", event, pubID, err)
		s.notifyLog(itemID, pubID, event, title, false, err.Error())
		return
	}
	log.Printf("[notify] %s %s sent", event, pubID)
	s.notifyLog(itemID, pubID, event, title, true, "")
}

func (s *Server) catalogInsertNotification(itemID int64, pubID, title, lib, num, poster string) {
	c := s.catUsable()
	if c == nil {
		return
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, _ = c.db.Exec(`insert into notification(item_id,public_id,title,lib,num,poster,created_at,read) values(?,?,?,?,?,?,?,0)`,
		itemID, pubID, title, lib, num, poster, time.Now().Unix())
}

// catalogNotifyAdded records an in-app notification and sends the TG push.
func (s *Server) catalogNotifyAdded(itemID int64, pubID, title, lib, num, overview, event string) {
	// indexFolder holds the catalog write lock while emitting; defer the DB
	// insert and network push so the watcher never blocks on itself.
	go func() {
		poster := "/api/emby/poster?id=" + pubID + "&v=2"
		s.catalogInsertNotification(itemID, pubID, title, lib, num, poster)
		act := "item.added"
		if event == "new_episode" {
			act = "item.episode_added"
		}
		s.emit("info", "item", act, title, map[string]any{"public_id": pubID, "lib": lib, "num": num, "event": event})
		posterPath := ""
		if c := s.catUsable(); c != nil {
			posterPath = s.catArtworkPath(pubID, "poster")
		}
		s.notifyItemEvent(itemID, pubID, event, title, lib, num, posterPath, overview)
	}()
}

func (s *Server) handleNotifyTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	enabled, token, chat, proxy, apiBase := s.notifyConfig()
	if !enabled {
		writeJSON(w, 200, map[string]any{"ok": false, "error": "通知未启用"})
		return
	}
	if token == "" || chat == "" {
		writeJSON(w, 200, map[string]any{"ok": false, "error": "TG Token 或 Chat ID 未设置"})
		return
	}
	text := "🔔 <b>MMA 通知测试</b>\n独立媒体库平台通知已接通。"
	if err := sendTGText(token, chat, proxy, apiBase, text); err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleNotifyLog(w http.ResponseWriter, r *http.Request) {
	rows := []map[string]any{}
	if s.catUsable() != nil {
		rows = s.catQueryMaps("select id,item_id,public_id,event,title,ok,error,created_at from notify_log order by id desc limit 30")
	}
	writeJSON(w, 200, map[string]any{"items": rows})
}

func (s *Server) handleNotifyImportEmby(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	confPath := strings.TrimSpace(os.Getenv("MMA_EMBY_NOTIFY_CONF"))
	if confPath == "" {
		confPath = "/emby/emby_notify-main/user.conf"
	}
	b, err := os.ReadFile(confPath)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": "读取失败: " + err.Error()})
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
		writeJSON(w, 200, map[string]any{"ok": false, "error": "user.conf 里没有找到 TG_TOKEN / TG_CHAT_ID"})
		return
	}
	err = s.cfgStore.update(func(d map[string]any) error {
		sys := asMap(d["system"])
		if sys == nil {
			sys = map[string]any{}
		}
		sys["tg_token"] = token
		sys["tg_chat_id"] = chat
		if strings.TrimSpace(pyStr(sys["tg_proxy"])) == "" {
			sys["tg_proxy"] = "http://127.0.0.1:7890"
		}
		d["system"] = sys
		return nil
	})
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "tg_token_set": true, "tg_chat_id": chat})
}

func (s *Server) handleNotifications(w http.ResponseWriter, r *http.Request) {
	c := s.catUsable()
	if c == nil {
		writeJSON(w, 200, map[string]any{"items": []any{}, "unread": 0})
		return
	}
	if r.Method == http.MethodPost {
		c.writeMu.Lock()
		_, _ = c.db.Exec("update notification set read=1 where read=0")
		c.writeMu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	}
	rows := s.catQueryMaps("select id,item_id,public_id,title,lib,num,poster,created_at,read from notification order by id desc limit 30")
	items := make([]map[string]any, 0, len(rows))
	for _, x := range rows {
		items = append(items, map[string]any{
			"id": mapInt64Must(x, "id"), "item_id": mapStr(x, "public_id"), "title": mapStr(x, "title"), "lib": mapStr(x, "lib"),
			"num": mapStr(x, "num"), "poster": mapStr(x, "poster"), "created_at": mapInt64Must(x, "created_at"), "read": mapInt64Must(x, "read") > 0,
		})
	}
	var unread int64
	_ = c.db.QueryRow("select count(*) from notification where read=0").Scan(&unread)
	writeJSON(w, 200, map[string]any{"items": items, "unread": unread})
}
