package notify

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func HTTPClient(proxy string) *http.Client {
	tr := &http.Transport{Proxy: nil}
	if proxy != "" {
		if pu, err := url.Parse(proxy); err == nil {
			tr.Proxy = http.ProxyURL(pu)
		}
	}
	return &http.Client{Transport: tr, Timeout: 25 * time.Second}
}

func Sanitize(s, token string) string {
	if token != "" {
		s = strings.ReplaceAll(s, token, "***")
	}
	return s
}

func SendText(token, chat, proxy, apiBase, text string) error {
	form := url.Values{}
	form.Set("chat_id", chat)
	form.Set("text", text)
	form.Set("parse_mode", "HTML")
	form.Set("disable_web_page_preview", "true")
	endpoint := apiBase + "/bot" + token + "/sendMessage"
	req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("build request: %s", Sanitize(err.Error(), token))
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := HTTPClient(proxy).Do(req)
	if err != nil {
		return fmt.Errorf("telegram request: %s", Sanitize(err.Error(), token))
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("telegram http %d: %s", resp.StatusCode, Sanitize(string(body), token))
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

func SendPhoto(token, chat, proxy, apiBase, photoPath, caption string) error {
	st, err := os.Stat(photoPath)
	if err != nil || st.Size() < 1024 {
		return SendText(token, chat, proxy, apiBase, caption)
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
		return SendText(token, chat, proxy, apiBase, caption)
	}
	_, copyErr := io.Copy(part, f)
	f.Close()
	if copyErr != nil {
		return SendText(token, chat, proxy, apiBase, caption)
	}
	mw.Close()
	endpoint := apiBase + "/bot" + token + "/sendPhoto"
	req, err := http.NewRequest(http.MethodPost, endpoint, &buf)
	if err != nil {
		return fmt.Errorf("build request: %s", Sanitize(err.Error(), token))
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := HTTPClient(proxy).Do(req)
	if err != nil {
		if e2 := SendText(token, chat, proxy, apiBase, caption); e2 == nil {
			return nil
		}
		return fmt.Errorf("telegram photo request: %s", Sanitize(err.Error(), token))
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if e2 := SendText(token, chat, proxy, apiBase, caption); e2 == nil {
			return nil
		}
		return fmt.Errorf("telegram photo http %d: %s", resp.StatusCode, Sanitize(string(body), token))
	}
	return nil
}
