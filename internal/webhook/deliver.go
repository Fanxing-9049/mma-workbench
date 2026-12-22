package webhook

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"mma/internal/media"
)

// Deps are the runtime hooks the delivery engine needs from the server.
type Deps struct {
	// Config returns whether delivery is enabled, whether private targets are
	// allowed, and the current endpoint list.
	Config       func() (enabled bool, allowPrivate bool, eps []Endpoint)
	AllowPrivate func(host string) bool
	Client       *http.Client
	// Record persists one delivery attempt (server wires this to the state db).
	Record func(ev Event, epName, epURL string, ok bool, status int, errText string, attempts int, durMs int64)
}

// Service owns the webhook delivery queue, dedupe window and retry workers.
type Service struct {
	deps Deps

	once   sync.Once
	q      chan Event
	sem    chan struct{}
	stop   chan struct{}
	mu     sync.Mutex
	dedupe map[string]int64
}

// NewService builds a delivery engine bound to deps.
func NewService(d Deps) *Service { return &Service{deps: d} }

// Close stops the delivery worker.
func (s *Service) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	stop := s.stop
	s.mu.Unlock()
	if stop != nil {
		select {
		case <-stop:
		default:
			close(stop)
		}
	}
}

func (s *Service) duplicate(ev Event) bool {
	key := ev.Category + "|" + ev.Action + "|" + ev.Message
	now := time.Now().Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dedupe == nil {
		s.dedupe = map[string]int64{}
	}
	if len(s.dedupe) > 512 {
		for k, t := range s.dedupe {
			if now-t > 120 {
				delete(s.dedupe, k)
			}
		}
	}
	if t, ok := s.dedupe[key]; ok && now-t < 60 {
		return true
	}
	s.dedupe[key] = now
	return false
}

func (s *Service) ensureWorker() {
	s.once.Do(func() {
		q := make(chan Event, 512)
		sem := make(chan struct{}, 8)
		stop := make(chan struct{})
		s.mu.Lock()
		s.q, s.sem, s.stop = q, sem, stop
		s.mu.Unlock()
		go s.loop(q, sem, stop)
	})
}

// Deliver enqueues an event for matched endpoints (with a 60s dedupe window).
func (s *Service) Deliver(ev Event) {
	if s == nil || s.duplicate(ev) {
		return
	}
	s.ensureWorker()
	s.mu.Lock()
	q := s.q
	s.mu.Unlock()
	select {
	case q <- ev:
	default:
		s.record(ev, "-", "", false, 0, "queue full, event dropped", 0, 0)
	}
}

func (s *Service) record(ev Event, epName, epURL string, ok bool, status int, errText string, attempts int, durMs int64) {
	if s.deps.Record != nil {
		s.deps.Record(ev, epName, epURL, ok, status, errText, attempts, durMs)
	}
}

func (s *Service) loop(q chan Event, sem chan struct{}, stop chan struct{}) {
	for {
		select {
		case <-stop:
			return
		case ev := <-q:
			if s.deps.Config == nil {
				continue
			}
			enabled, _, eps := s.deps.Config()
			if !enabled {
				continue
			}
			for _, ep := range eps {
				if !EndpointMatches(ep, ev.Level, ev.Category, ev.Action) {
					continue
				}
				ep := ep
				select {
				case sem <- struct{}{}:
					go func() {
						defer func() { <-sem }()
						s.deliverWithRetry(ep, ev, stop)
					}()
				default:
					s.record(ev, ep.Name, ep.URL, false, 0, "too many concurrent deliveries, dropped", 0, 0)
				}
			}
		}
	}
}

func (s *Service) deliverWithRetry(ep Endpoint, ev Event, stop chan struct{}) {
	body, err := json.Marshal(ev)
	if err != nil {
		return
	}
	attempts := 0
	for {
		attempts++
		ok, status, errText, dur := s.Post(ep, ev, body)
		if ok {
			s.record(ev, ep.Name, ep.URL, true, status, "", attempts, dur)
			return
		}
		if attempts > len(RetryDelays) {
			s.record(ev, ep.Name, ep.URL, false, status, errText, attempts, dur)
			log.Printf("[webhook] %s -> %s failed after %d attempts: %s", ev.Action, ep.Name, attempts, errText)
			return
		}
		select {
		case <-time.After(RetryDelays[attempts-1]):
		case <-stop:
			s.record(ev, ep.Name, ep.URL, false, status, "stopped: "+errText, attempts, dur)
			return
		}
	}
}

// Post sends one signed delivery. It validates the target URL (scheme,
// private-address policy) on every attempt.
func (s *Service) Post(ep Endpoint, ev Event, body []byte) (ok bool, status int, errText string, durMs int64) {
	allowPrivate := false
	if s.deps.Config != nil {
		_, allowPrivate, _ = s.deps.Config()
	}
	pu, err := url.Parse(ep.URL)
	if err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Hostname() == "" {
		return false, 0, "invalid endpoint url", 0
	}
	if media.IsPrivateHost(pu.Hostname()) && !allowPrivate && (s.deps.AllowPrivate == nil || !s.deps.AllowPrivate(pu.Hostname())) {
		return false, 0, "private address not allowed (enable allow_private)", 0
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	req, err := http.NewRequest(http.MethodPost, ep.URL, bytes.NewReader(body))
	if err != nil {
		return false, 0, err.Error(), 0
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "MMA-Webhook/1.0")
	req.Header.Set("X-MMA-Event", ev.Action)
	req.Header.Set("X-MMA-Delivery", ev.ID)
	req.Header.Set("X-MMA-Timestamp", ts)
	if ep.Secret != "" {
		mac := hmac.New(sha256.New, []byte(ep.Secret))
		mac.Write([]byte(ts + "."))
		mac.Write(body)
		req.Header.Set("X-MMA-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	start := time.Now()
	client := s.deps.Client
	if client == nil {
		client = NewClient()
	}
	resp, err := client.Do(req)
	durMs = time.Since(start).Milliseconds()
	if err != nil {
		return false, 0, err.Error(), durMs
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false, resp.StatusCode, fmt.Sprintf("http %d", resp.StatusCode), durMs
	}
	return true, resp.StatusCode, "", durMs
}

var _ = strings.TrimSpace
