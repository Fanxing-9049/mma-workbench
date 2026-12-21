package server

import (
	"crypto/sha1"
	"encoding/hex"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const embyCompatVersion = "4.8.11.0"

type embyListCacheEntry struct {
	at   time.Time
	rows []map[string]any
}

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

func (s *Server) embySystemInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{
		"Id": s.embyCompatServerID(), "ServerName": "MMA", "Version": embyCompatVersion,
		"ProductName": "Emby Server", "OperatingSystem": "Linux", "StartupWizardCompleted": true,
		"LocalAddress": "", "WanAddress": "", "HasPendingRestart": false,
	})
}

func (s *Server) embyAuthenticate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method not allowed")
		return
	}
	body, tooBig := readBody(r, 8192)
	if tooBig {
		writeErr(w, 413, "too large")
		return
	}
	username, pw := "", ""
	ctype := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.Contains(ctype, "application/x-www-form-urlencoded") {
		vals, _ := url.ParseQuery(string(body))
		username = catFirst(vals.Get("Username"), vals.Get("username"), vals.Get("user"))
		pw = catFirst(vals.Get("Pw"), vals.Get("pw"), vals.Get("Password"), vals.Get("pass"))
	} else {
		m, ok := parseJSONBody(body)
		if !ok {
			m = map[string]any{}
		}
		pick := func(keys ...string) string {
			for _, k := range keys {
				if v, ok := m[k].(string); ok && v != "" {
					return v
				}
			}
			return ""
		}
		username = pick("Username", "username", "user")
		pw = pick("Pw", "pw", "Password", "password", "pass")
	}
	if username == "" {
		username = catFirst(r.URL.Query().Get("Username"), r.URL.Query().Get("user"))
		pw = catFirst(pw, r.URL.Query().Get("Pw"), r.URL.Query().Get("pass"))
	}
	if s.writeLoginBlocked(w, r, username) {
		return
	}
	st := s.ensureAuthStore()
	if st == nil || st.db == nil {
		writeErr(w, 500, "state db unavailable")
		return
	}
	u, hash, err := s.userByUsername(st.db, username)
	if err != nil || u == nil || !u.Enabled {
		time.Sleep(150 * time.Millisecond)
		s.loginFailed(r, username)
		s.audit(r, nil, "login_failed", "user", strings.TrimSpace(username), "emby unknown or disabled user")
		writeErr(w, http.StatusUnauthorized, "Invalid username or password")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) != nil {
		time.Sleep(150 * time.Millisecond)
		s.loginFailed(r, username)
		s.audit(r, nil, "login_failed", "user", u.ID, "emby bad password")
		writeErr(w, http.StatusUnauthorized, "Invalid username or password")
		return
	}
	s.loginSucceeded(r, username)
	devID := catFirst(r.Header.Get("X-Emby-Device-Id"), r.Header.Get("X-Emby-DeviceId"))
	devName := catFirst(r.Header.Get("X-Emby-Device-Name"), r.Header.Get("X-Emby-Device"), r.UserAgent())
	client := catFirst(r.Header.Get("X-Emby-Client"), "Emby Compat")
	tok, err := s.createSession(st.db, u, "emby", devID, devName, client)
	if err != nil {
		writeErr(w, 500, "session create failed")
		return
	}
	now := time.Now().Unix()
	_, _ = st.db.Exec(`update users set last_login_at=?, updated_at=? where id=?`, now, now, u.ID)
	s.audit(r, u, "login", "user", u.ID, "emby login")
	setEmbyAuthCookie(w, tok)
	writeJSON(w, 200, map[string]any{
		"AccessToken": tok,
		"ServerId":    s.embyCompatServerID(),
		"User":        s.embyUserDTO(u),
		"SessionInfo": map[string]any{
			"Id": newOpaqueID(), "UserId": u.ID, "UserName": u.Username,
			"DeviceId": devID, "DeviceName": devName, "Client": client,
			"PlayableMediaTypes": []string{"Video"}, "SupportedCommands": []string{"Play", "Pause", "Stop", "Seek"},
		},
	})
}

func (s *Server) embyRequireAuth(w http.ResponseWriter, r *http.Request) bool {
	if !s.authEnabled() {
		return true
	}
	u := currentAuthUser(r)
	if u == nil {
		writeErr(w, http.StatusUnauthorized, "Unauthorized")
		return false
	}
	if !u.Can(permEmbyAccess) {
		writeErr(w, http.StatusForbidden, "Forbidden")
		return false
	}
	return true
}

func (s *Server) embyUsersRoute(w http.ResponseWriter, r *http.Request, rest string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeErr(w, 404, "not found")
		return
	}
	uid := parts[0]
	if strings.EqualFold(uid, "Me") {
		if u := currentAuthUser(r); u != nil {
			uid = u.ID
		}
	}
	if len(parts) == 1 {
		u := currentAuthUser(r)
		if u == nil || (u.ID != uid && !u.IsAdmin && !u.IsOwner) {
			writeErr(w, 404, "not found")
			return
		}
		writeJSON(w, 200, s.embyUserDTO(u))
		return
	}
	sub := strings.Join(parts[1:], "/")
	subL := strings.ToLower(sub)
	switch {
	case subL == "views":
		s.embyViews(w, r)
	case subL == "items":
		s.embyItemsList(w, r, "")
	case subL == "items/latest":
		s.embyLatest(w, r)
	case subL == "items/resume":
		s.embyResume(w, r)
	case subL == "items/nextup":
		s.embyNextUp(w, r)
	case subL == "groupingoptions":
		writeJSON(w, 200, []any{})
	case strings.HasPrefix(subL, "items/"):
		s.embyItemsRoute(w, r, sub[len("Items/"):])
	case subL == "favoriteitems":
		s.embyFavoriteItems(w, r)
	case strings.HasPrefix(subL, "playeditems/"):
		act := "played"
		if r.Method == http.MethodDelete {
			act = "unplayed"
		}
		s.embyUserItemAction(w, r, sub[len("PlayedItems/"):], act)
	case strings.HasPrefix(subL, "favoriteitems/"):
		act := "favorite"
		if r.Method == http.MethodDelete {
			act = "unfavorite"
		}
		s.embyUserItemAction(w, r, sub[len("FavoriteItems/"):], act)
	default:
		writeErr(w, 404, "not found")
	}
}

func (s *Server) embyViews(w http.ResponseWriter, r *http.Request) {
	c := s.catUsable()
	libs := s.filteredLibraries(r)
	out := []map[string]any{}
	for _, l := range libs {
		pid := ""
		if c != nil {
			if rows := c.queryMaps("select public_id from library where name=? limit 1", l.Name); len(rows) > 0 {
				pid = mapStr(rows[0], "public_id")
			}
		}
		if pid == "" {
			pid = embyLibID(l.Name)
		}
		out = append(out, map[string]any{
			"Name": l.Name, "Id": "lib_" + pid, "Guid": "",
			"Type": "CollectionFolder", "CollectionType": s.embyLibCollectionType(l.Name),
			"ServerId": s.embyCompatServerID(), "ImageTags": map[string]any{}, "BackdropImageTags": []string{},
		})
	}
	writeJSON(w, 200, map[string]any{"Items": out, "TotalRecordCount": len(out), "StartIndex": 0, "HasMore": false})
}

// embyLibCollectionType resolves a library's CollectionType ("tvshows"/"movies"/"").
// The classification requires an aggregate over item+media_file, so it is
// computed for all libraries in one grouped query and cached for 5 minutes;
// previously every /Views call ran one heavy aggregate per library.

func (s *Server) embyLibCollectionType(name string) string {
	s.embyCacheMu.Lock()
	if s.libTypes != nil && time.Since(s.libTypesAt) < 5*time.Minute {
		m := s.libTypes
		s.embyCacheMu.Unlock()
		if t, ok := m[name]; ok {
			return t
		}
		return "movies"
	}
	s.embyCacheMu.Unlock()
	m := map[string]string{}
	rows := s.catQueryMaps(`select l.name as name,
		coalesce(sum(case when coalesce(m.ec,0)>0 then 1 else 0 end),0) as sc,
		coalesce(sum(case when coalesce(m.ec,0)=0 then 1 else 0 end),0) as mc
		from item i join library l on l.id=i.library_id
		left join (select item_id, sum(case when episode_no>0 then 1 else 0 end) as ec from media_file group by item_id) m on m.item_id=i.id
		where i.deleted_at=0 and l.enabled=1 group by l.name`)
	for _, row := range rows {
		sc, mc := mapInt64Must(row, "sc"), mapInt64Must(row, "mc")
		t := "movies"
		if sc > 0 && mc == 0 {
			t = "tvshows"
		} else if sc > 0 && mc > 0 {
			t = ""
		}
		m[mapStr(row, "name")] = t
	}
	s.embyCacheMu.Lock()
	s.libTypes = m
	s.libTypesAt = time.Now()
	s.embyCacheMu.Unlock()
	if t, ok := m[name]; ok {
		return t
	}
	return "movies"
}

func (s *Server) embyLibNameByPublicID(pid string) string {
	c := s.catUsable()
	if c == nil || pid == "" {
		return ""
	}
	if rows := c.queryMaps("select name from library where public_id=? limit 1", pid); len(rows) > 0 {
		return mapStr(rows[0], "name")
	}
	return ""
}

func (s *Server) embyLibPublicID(name string) string {
	c := s.catUsable()
	if c == nil || name == "" {
		return ""
	}
	if rows := c.queryMaps("select public_id from library where name=? limit 1", name); len(rows) > 0 {
		return mapStr(rows[0], "public_id")
	}
	return ""
}

func (s *Server) embyUsersRoutePlaceholder() {}
