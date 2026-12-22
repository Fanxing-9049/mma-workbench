package server

import (
	"crypto/sha1"
	"encoding/hex"
	"net/http"
	"path"
	"strings"
	"time"
)

const embyCompatVersion = "4.8.11.0"

// normalizeEmbyPath strips /emby prefixes and reports whether the request is
// an Emby compatibility path (either /emby/... or a root-level Emby route).

func normalizeEmbyPath(raw string) (string, bool) {
	p := path.Clean("/" + strings.TrimLeft(raw, "/"))
	was := false
	for len(p) >= 5 && strings.EqualFold(p[:5], "/emby") && (len(p) == 5 || p[5] == '/') {
		was = true
		p = p[5:]
		if p == "" {
			p = "/"
		}
	}
	if !was {
		pl := strings.ToLower(p)
		switch {
		case pl == "/items", strings.HasPrefix(pl, "/items/"),
			strings.HasPrefix(pl, "/users/"), strings.HasPrefix(pl, "/system/"),
			strings.HasPrefix(pl, "/videos/"), strings.HasPrefix(pl, "/shows/"),
			strings.HasPrefix(pl, "/sessions/"), strings.HasPrefix(pl, "/web/"):
			was = true
		}
	}
	return p, was
}

func embyPublicPath(p string) bool {
	switch strings.ToLower(p) {
	case "/", "/system/ping", "/system/info/public", "/system/configuration/public", "/users/public", "/users/authenticatebyname",
		"/web/manifest.json", "/web/index.html", "/web/strings/en-us.json":
		return true
	}
	return false
}

func setEmbyAuthCookie(w http.ResponseWriter, tok string) {
	if tok == "" {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     embyCookieName,
		Value:    tok,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionTTL / time.Second),
	})
}

func (s *Server) embyUserByToken(tok string) *AuthUser {
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return nil
	}
	st := s.ensureAuthStore()
	if st == nil || st.db == nil {
		return nil
	}
	now := time.Now().Unix()
	hash := sessionHash(tok)
	row := st.db.QueryRow(`select u.id,u.username,u.display_name,u.role_id,r.name,r.is_admin,u.enabled,u.max_devices,u.is_owner,u.must_change_pw
		from session_token t join users u on u.id=t.user_id left join role r on r.id=u.role_id
		where t.token_hash=? and t.revoked_at=0 and t.expires_at>? and u.enabled=1 limit 1`, hash, now)
	u, err := scanAuthUser(st.db, row)
	if err != nil {
		return nil
	}
	s.touchSession(st.db, hash, now)
	return u
}

func (s *Server) embyCompatServerID() string {
	// Derived from the catalog path so splitting the state db keeps the same
	// Emby ServerId that existing clients already know.
	sum := sha1.Sum([]byte("mma|" + s.catalogDBPath()))
	return hex.EncodeToString(sum[:])
}

func (s *Server) embyUserDTO(u *AuthUser) map[string]any {
	if u == nil {
		return map[string]any{}
	}
	admin := u.IsOwner || u.IsAdmin
	return map[string]any{
		"Id": u.ID, "Name": u.Username, "DisplayName": catFirst(u.DisplayName, u.Username),
		"HasPassword": true, "ServerId": s.embyCompatServerID(),
		"PrimaryImageTag": "",
		"Policy": map[string]any{
			"IsAdministrator": admin, "IsHidden": false, "IsDisabled": !u.Enabled,
			"EnableAllFolders": admin, "EnabledFolders": []string{},
			"EnableRemoteControlOfOtherUsers": false, "EnableSharedDeviceControl": false,
			"EnableAllDevices": true, "EnableContentDownloading": true,
			"EnableMediaPlayback": true, "EnableAudioPlayback": true, "EnableVideoPlayback": true,
		},
		"Configuration": map[string]any{
			"PlayDefaultAudioTrack": true, "SubtitleLanguagePreference": "chi",
			"LatestItemsExcludes": []string{}, "MyMediaExcludes": []string{},
			"GroupedFolders": []string{}, "OrderedViews": []string{},
			"HidePlayedInLatest": false, "DisplayMissingEpisodes": false,
		},
	}
}

func embyCORS(w http.ResponseWriter, r *http.Request) bool {
	origin := r.Header.Get("Origin")
	allowed := false
	if origin != "" {
		// Only same-origin pages and the native emby-local://app shell may read
		// credentialed responses. Reflecting arbitrary origins allowed any site
		// to read API responses with the emby token cookie attached.
		allowed = origin == "emby-local://app" ||
			origin == "http://"+r.Host || origin == "https://"+r.Host
		if allowed {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Private-Network", "true")
		}
	}
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS, HEAD")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Emby-Token, X-Emby-Authorization, X-MediaBrowser-Token, X-Emby-Api-Key, Authorization, Range")
	if r.Method == http.MethodOptions {
		if origin != "" && !allowed {
			w.WriteHeader(http.StatusForbidden)
			return true
		}
		w.WriteHeader(http.StatusNoContent)
		return true
	}
	return false
}

func (s *Server) handleEmbyCompat(w http.ResponseWriter, r *http.Request, ep string) {
	if embyCORS(w, r) {
		return
	}
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !s.authEnabled() {
		// no auth: handlers behave as owner
	}
	epL := strings.ToLower(ep)
	switch {
	case epL == "/":
		writeJSON(w, 200, map[string]any{
			"Server": "MMA Emby Compat", "Version": embyCompatVersion,
			"BaseUrl": "/emby", "Hint": "Use an Emby client with server http://HOST:PORT/emby",
		})
		return
	case epL == "/web/manifest.json":
		writeJSON(w, 200, map[string]any{"name": "Emby", "short_name": "Emby", "start_url": "/web/index.html", "display": "standalone"})
		return
	case epL == "/web/index.html":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(200)
		_, _ = w.Write([]byte("<!doctype html><html><head><title>Emby</title></head><body>Emby Server</body></html>"))
		return
	case epL == "/web/strings/en-us.json":
		writeJSON(w, 200, map[string]any{})
		return
	case epL == "/system/ping":
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			writeErr(w, 405, "method not allowed")
			return
		}
		writeText(w, 200, "Emby Server")
		return
	case epL == "/system/info/public" || epL == "/system/info":
		s.embySystemInfo(w, r)
		return
	case epL == "/system/configuration" || epL == "/system/configuration/public":
		writeJSON(w, 200, map[string]any{"IsStartupWizardCompleted": true, "EnableUPnP": false, "PreferredMetadataLanguage": "zh", "MetadataCountryCode": "CN"})
		return
	case epL == "/system/endpoint":
		if !s.embyRequireAuth(w, r) {
			return
		}
		writeJSON(w, 200, map[string]any{"IsLocal": true, "IsInNetwork": true})
		return
	case epL == "/users/public":
		writeJSON(w, 200, []any{})
		return
	case epL == "/users/authenticatebyname":
		s.embyAuthenticate(w, r)
		return
	case epL == "/sessions/playing" || epL == "/sessions/playing/progress" || epL == "/sessions/playing/stopped":
		s.embySessionProgress(w, r, epL)
		return
	case epL == "/sessions/playing/ping":
		if r.Method == http.MethodPost || r.Method == http.MethodGet {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeErr(w, 405, "method not allowed")
		return
	case epL == "/sessions" || strings.HasPrefix(epL, "/sessions?"):
		if !s.embyRequireAuth(w, r) {
			return
		}
		s.embySessionsList(w, r)
		return
	case epL == "/library/virtualfolders":
		s.embyVirtualFolders(w, r)
		return
	case epL == "/genres":
		if !s.embyRequireAuth(w, r) {
			return
		}
		s.embyGenres(w, r)
		return
	case epL == "/movies/recommendations":
		s.embyRecommendations(w, r)
		return
	case epL == "/persons" || strings.HasPrefix(epL, "/persons/"):
		s.embyPersonsRoute(w, r, ep[len("/Persons"):])
		return
	case epL == "/search/hints":
		s.embySearchHints(w, r)
		return
	case strings.HasPrefix(epL, "/displaypreferences"):
		s.embyDisplayPreferences(w, r, ep[len("/DisplayPreferences"):])
		return
	case epL == "/sessions/logout":
		if !s.embyRequireAuth(w, r) {
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	case strings.HasPrefix(epL, "/sessions/capabilities"):
		if r.Method != http.MethodPost && r.Method != http.MethodGet {
			writeErr(w, 405, "method not allowed")
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	case epL == "/items":
		s.embyItemsList(w, r, "")
		return
	case strings.HasPrefix(epL, "/items/"):
		s.embyItemsRoute(w, r, ep[len("/Items/"):])
		return
	case strings.HasPrefix(epL, "/videos/"):
		s.embyVideosRoute(w, r, ep[len("/Videos/"):])
		return
	case strings.HasPrefix(epL, "/users/"):
		s.embyUsersRoute(w, r, ep[len("/Users/"):])
		return
	case strings.HasPrefix(epL, "/shows/"):
		s.embyShowsRoute(w, r, ep[len("/Shows/"):])
		return
	}
	writeErr(w, 404, "not found")
}
