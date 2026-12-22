package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mma/internal/store"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// statusError carries a non-2xx HTTP status from an upstream service.
type statusError struct {
	Code int
	Body []byte
}

func (e *statusError) Error() string { return fmt.Sprintf("HTTP %d", e.Code) }

func newHTTPClient(followRedirects bool, headerTimeout time.Duration) *http.Client {
	tr := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: headerTimeout,
		DisableCompression:    true,
	}
	cl := &http.Client{Transport: tr}
	if !followRedirects {
		cl.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		}
	}
	return cl
}

// initHTTPClients is called from New; kept separate so tests can swap clients.
func (s *Server) initHTTPClients() {
	s.apiClient = newHTTPClient(true, 60*time.Second)
	s.rawClient = newHTTPClient(false, 30*time.Second)
	s.mediaClient = newHTTPClient(false, 60*time.Second)
	s.webhookClient = newWebhookClient()
}

// fetch performs a request and reads the whole body, bounded by timeout (0 = no timeout).
func (s *Server) fetch(method, rawURL string, body []byte, hdr map[string]string, timeout time.Duration, client *http.Client) (int, http.Header, []byte, error) {
	return s.fetchCtx(context.Background(), method, rawURL, body, hdr, timeout, client)
}

// fetchCtx is fetch bound to the caller's context so client disconnects abort
// the upstream request.
func (s *Server) fetchCtx(parent context.Context, method, rawURL string, body []byte, hdr map[string]string, timeout time.Duration, client *http.Client) (int, http.Header, []byte, error) {
	if client == nil {
		client = s.apiClient
	}
	if parent == nil {
		parent = context.Background()
	}
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	ctx := parent
	var cancel context.CancelFunc
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, rdr)
	if err != nil {
		return 0, nil, nil, err
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, resp.Header, nil, err
	}
	return resp.StatusCode, resp.Header, b, nil
}

// doRequest is a convenience wrapper for GET/POST with timeout on the API client.
func (s *Server) doRequest(method, rawURL string, body []byte, hdr map[string]string, timeout time.Duration) (*http.Response, error) {
	return s.doRequestCtx(context.Background(), method, rawURL, body, hdr, timeout)
}

func (s *Server) doRequestCtx(parent context.Context, method, rawURL string, body []byte, hdr map[string]string, timeout time.Duration) (*http.Response, error) {
	if parent == nil {
		parent = context.Background()
	}
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	ctx := parent
	var cancel context.CancelFunc
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, rdr)
	if err != nil {
		return nil, err
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	return s.apiClient.Do(req)
}

// embyAPI calls the Emby REST API. Non-2xx responses yield *statusError.
func (s *Server) embyAPI(method, path string, params url.Values, body any, timeout time.Duration) (int, []byte, error) {
	u := strings.TrimRight(s.cfg.EmbyURL, "/") + path
	if len(params) > 0 {
		u += "?" + params.Encode()
	}
	var data []byte
	hdr := map[string]string{"X-Emby-Token": s.embyToken()}
	if body != nil {
		data = store.JSONBytes(body)
		hdr["Content-Type"] = "application/json"
	}
	status, _, respBody, err := s.fetch(method, u, data, hdr, timeout, s.apiClient)
	if err != nil {
		s.emit("error", "emby", "emby.api_error", "Emby API 不可达: "+err.Error(), map[string]any{"method": method, "path": path})
		return 0, nil, err
	}
	if status < 200 || status >= 300 {
		if status >= 500 {
			s.emit("warn", "emby", "emby.api_error", fmt.Sprintf("Emby API 返回 %d: %s", status, path), map[string]any{"method": method, "path": path, "status": status})
		}
		return status, respBody, &statusError{Code: status, Body: respBody}
	}
	return status, respBody, nil
}

// embyJSON calls the Emby API and decodes the JSON response (nil when body is empty).
func (s *Server) embyJSON(method, path string, params url.Values, body any, timeout time.Duration) (int, any, error) {
	status, b, err := s.embyAPI(method, path, params, body, timeout)
	if err != nil {
		return status, nil, err
	}
	if len(b) == 0 {
		return status, nil, nil
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return status, nil, err
	}
	return status, v, nil
}

// mdcRequest calls the MDC backend (9207). Returns (status, text); network errors map to 502.
func (s *Server) mdcRequest(path string, payload any, method string) (int, string) {
	var data []byte
	hdr := map[string]string{}
	if payload != nil {
		data = store.JSONBytes(payload)
		hdr["Content-Type"] = "application/json"
	}
	status, _, b, err := s.fetch(method, strings.TrimRight(s.cfg.MdcAPI, "/")+path, data, hdr, 30*time.Second, s.apiClient)
	if err != nil {
		return 502, string(store.JSONBytes(map[string]any{"error": "MDC 后端不可达: " + err.Error()}))
	}
	return status, string(b)
}
