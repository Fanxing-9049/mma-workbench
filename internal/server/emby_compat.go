package server

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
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

const embyCookieName = "mma_emby_token"

func embyPublicPath(p string) bool {
	switch strings.ToLower(p) {
	case "/", "/system/ping", "/system/info/public", "/system/configuration/public", "/users/public", "/users/authenticatebyname",
		"/web/manifest.json", "/web/index.html", "/web/strings/en-us.json":
		return true
	}
	return false
}

func embyTokenFromRequest(r *http.Request) string {
	for _, h := range []string{"X-Emby-Token", "X-MediaBrowser-Token", "X-Emby-Api-Key"} {
		if v := strings.TrimSpace(r.Header.Get(h)); v != "" {
			return v
		}
	}
	for _, h := range []string{"X-Emby-Authorization", "Authorization"} {
		v := strings.TrimSpace(r.Header.Get(h))
		if v == "" {
			continue
		}
		low := strings.ToLower(v)
		if i := strings.Index(low, "token="); i >= 0 {
			rest := strings.TrimLeft(v[i+len("token="):], " \"")
			if j := strings.IndexAny(rest, "\","); j >= 0 {
				rest = rest[:j]
			}
			rest = strings.TrimSpace(rest)
			if rest != "" {
				return rest
			}
		}
	}
	q := r.URL.Query()
	for _, k := range []string{"api_key", "X-Emby-Token", "x-emby-token"} {
		if v := strings.TrimSpace(q.Get(k)); v != "" {
			return v
		}
	}
	if c, err := r.Cookie(embyCookieName); err == nil && c.Value != "" {
		return c.Value
	}
	return ""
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
			writeJSON(w, 405, map[string]any{"error": "method not allowed"})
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
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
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
			writeJSON(w, 405, map[string]any{"error": "method not allowed"})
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
	writeJSON(w, 404, map[string]any{"error": "not found"})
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
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	body, tooBig := readBody(r, 8192)
	if tooBig {
		writeJSON(w, 413, map[string]any{"error": "too large"})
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
		writeJSON(w, 500, map[string]any{"error": "state db unavailable"})
		return
	}
	u, hash, err := s.userByUsername(st.db, username)
	if err != nil || u == nil || !u.Enabled {
		time.Sleep(150 * time.Millisecond)
		s.loginFailed(r, username)
		s.audit(r, nil, "login_failed", "user", strings.TrimSpace(username), "emby unknown or disabled user")
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Invalid username or password"})
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) != nil {
		time.Sleep(150 * time.Millisecond)
		s.loginFailed(r, username)
		s.audit(r, nil, "login_failed", "user", u.ID, "emby bad password")
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Invalid username or password"})
		return
	}
	s.loginSucceeded(r, username)
	devID := catFirst(r.Header.Get("X-Emby-Device-Id"), r.Header.Get("X-Emby-DeviceId"))
	devName := catFirst(r.Header.Get("X-Emby-Device-Name"), r.Header.Get("X-Emby-Device"), r.UserAgent())
	client := catFirst(r.Header.Get("X-Emby-Client"), "Emby Compat")
	tok, err := s.createSession(st.db, u, "emby", devID, devName, client)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": "session create failed"})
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
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Unauthorized"})
		return false
	}
	if !u.Can(permEmbyAccess) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Forbidden"})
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
		writeJSON(w, 404, map[string]any{"error": "not found"})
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
			writeJSON(w, 404, map[string]any{"error": "not found"})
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
		writeJSON(w, 404, map[string]any{"error": "not found"})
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

func embyLibID(name string) string {
	sum := sha1.Sum([]byte("lib|" + name))
	return hex.EncodeToString(sum[:8])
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

func (s *Server) embyItemsList(w http.ResponseWriter, r *http.Request, parent string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	q := r.URL.Query()
	if parent == "" {
		parent = q.Get("ParentId")
	}
	start := parseLimit(q.Get("StartIndex"), 0)
	if start < 0 {
		start = 0
	}
	limit := parseLimit(q.Get("Limit"), 50)
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	types := strings.ToLower(q.Get("IncludeItemTypes"))
	term := strings.TrimSpace(catFirst(q.Get("SearchTerm"), q.Get("NameStartsWith"), q.Get("q")))
	libName := ""
	if strings.HasPrefix(parent, "lib_") {
		libName = s.embyLibNameByPublicID(strings.TrimPrefix(parent, "lib_"))
	}
	if strings.HasPrefix(parent, "sr_") {
		s.embySeriesChildren(w, r, parent, start, limit)
		return
	}
	if strings.HasPrefix(parent, "se_") {
		s.embySeasonEpisodes(w, r, parent, start, limit)
		return
	}
	if types != "" && embyTypesUnsupported(types) {
		writeJSON(w, 200, map[string]any{"Items": []map[string]any{}, "TotalRecordCount": 0, "StartIndex": start, "HasMore": false})
		return
	}
	rows := s.embyQueryRows(r, libName, term, "", "i.sort_title, i.id")
	if g := strings.TrimSpace(catFirst(q.Get("GenreIds"), q.Get("Genres"))); g != "" {
		want := map[string]bool{}
		for _, x := range strings.Split(g, ",") {
			if x = strings.ToLower(strings.TrimSpace(x)); x != "" {
				want[x] = true
			}
		}
		kept := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			for _, rg := range jsonStrArr(mapStr(row, "genres")) {
				if want[strings.ToLower(strings.TrimSpace(rg))] {
					kept = append(kept, row)
					break
				}
			}
		}
		rows = kept
	}
	if y := strings.TrimSpace(catFirst(q.Get("Years"), q.Get("Year"))); y != "" {
		want := map[string]bool{}
		for _, x := range strings.Split(y, ",") {
			if x = strings.TrimSpace(x); x != "" {
				want[x] = true
			}
		}
		kept := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			if want[strings.TrimSpace(mapStr(row, "year"))] {
				kept = append(kept, row)
			}
		}
		rows = kept
	}
	if strings.Contains(types, "episode") {
		eps := s.embyEpisodesForRows(r, rows)
		sort.SliceStable(eps, func(i, j int) bool {
			ni, _ := eps[i]["Name"].(string)
			nj, _ := eps[j]["Name"].(string)
			return strings.ToLower(ni) < strings.ToLower(nj)
		})
		writeJSON(w, 200, embyPage(eps, start, limit))
		return
	}
	// Sort lightweight entries first and materialise DTOs only for the page:
	// building a DTO per row runs per-item user-data queries (2 SQL calls each),
	// which made a full-library request take over a minute on large catalogs.
	type listEntry struct {
		sortName, name string
		row            map[string]any
		grp            *embySeriesGroup
	}
	all := []listEntry{}
	if types == "" || strings.Contains(types, "movie") {
		for _, row := range rows {
			if mapInt64Must(row, "ec") == 0 {
				title := mapStr(row, "title")
				all = append(all, listEntry{sortName: catFirst(mapStr(row, "sort_title"), title), name: title, row: row})
			}
		}
	}
	if types == "" || strings.Contains(types, "series") {
		groups := embyGroupSeries(rows)
		for i := range groups {
			g := groups[i]
			var rep map[string]any
			if len(g.rows) > 0 {
				rep = g.rows[0]
			}
			name := ""
			if rep != nil {
				name = embySeriesNameOf(rep)
			}
			all = append(all, listEntry{sortName: name, name: name, grp: &g})
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		ni, nj := strings.ToLower(all[i].sortName), strings.ToLower(all[j].sortName)
		if ni == nj {
			ni, nj = strings.ToLower(all[i].name), strings.ToLower(all[j].name)
		}
		return ni < nj
	})
	total := len(all)
	if start > total {
		start = total
	}
	end := start + limit
	if end > total {
		end = total
	}
	page := []map[string]any{}
	for _, e := range all[start:end] {
		if e.grp != nil {
			page = append(page, s.embySeriesDTO(*e.grp, r))
		} else {
			page = append(page, s.embyMovieDTO(e.row, r))
		}
	}
	writeJSON(w, 200, map[string]any{"Items": page, "TotalRecordCount": total, "StartIndex": start, "HasMore": end < total})
}

func embyPage(items []map[string]any, start, limit int) map[string]any {
	total := len(items)
	if start > total {
		start = total
	}
	end := start + limit
	if end > total {
		end = total
	}
	page := items[start:end]
	if page == nil {
		page = []map[string]any{}
	}
	return map[string]any{"Items": page, "TotalRecordCount": total, "StartIndex": start, "HasMore": end < total}
}

// embyTypesUnsupported reports IncludeItemTypes values MMA never returns
// (BoxSet/Playlist/Audio/...). Emby Web queries these on home; answering them
// directly avoids a full-catalog scan for an empty result.
func embyTypesUnsupported(types string) bool {
	for _, t := range strings.Split(types, ",") {
		switch strings.TrimSpace(t) {
		case "boxset", "playlist", "musicalbum", "audio", "musicvideo", "photo":
		default:
			return false
		}
	}
	return true
}

func (s *Server) embyQueryRows(r *http.Request, libName, term, only, order string) []map[string]any {
	return s.embyQueryRowsN(r, libName, term, only, order, 0)
}

// embyQueryRowsN is embyQueryRows with an optional SQL LIMIT (0 = unlimited).
func (s *Server) embyQueryRowsN(r *http.Request, libName, term, only, order string, sqlLimit int) []map[string]any {
	c := s.catUsable()
	if c == nil || c.db == nil {
		return nil
	}
	cacheKey := fmt.Sprintf("%s|%s|%s|%s|%s|%d", s.reqUserKey(r), libName, term, only, order, sqlLimit)
	for {
		s.embyCacheMu.Lock()
		if e, ok := s.embyCache[cacheKey]; ok && time.Since(e.at) < 60*time.Second {
			rows := e.rows
			s.embyCacheMu.Unlock()
			return rows
		}
		// Single-flight: if another request is already running this exact
		// query, wait for it instead of launching a duplicate full scan.
		if ch, ok := s.embyInflight[cacheKey]; ok {
			s.embyCacheMu.Unlock()
			<-ch
			continue
		}
		if s.embyInflight == nil {
			s.embyInflight = map[string]chan struct{}{}
		}
		done := make(chan struct{})
		s.embyInflight[cacheKey] = done
		s.embyCacheMu.Unlock()
		defer func() {
			s.embyCacheMu.Lock()
			delete(s.embyInflight, cacheKey)
			s.embyCacheMu.Unlock()
			close(done)
		}()
		break
	}
	where := []string{"i.deleted_at=0", "l.enabled=1"}
	args := []any{}
	if libName != "" {
		where = append(where, "l.name=?")
		args = append(args, libName)
	}
	where, args = appendAllowedLibFilter(where, args, "l.name", s.allowedLibraries(r))
	if term != "" {
		like := "%" + strings.NewReplacer("%", "", "_", "").Replace(term) + "%"
		where = append(where, "(i.title like ? or i.num like ? or i.series_key like ? or i.rel_dir like ?)")
		args = append(args, like, like, like, like)
	}
	if only == "movie" {
		where = append(where, "coalesce(m.ec,0)=0")
	} else if only == "series" {
		where = append(where, "coalesce(m.ec,0)>0")
	}
	if order == "" {
		order = "i.sort_title, i.id"
	}
	// Whitelist ORDER BY: the clause is concatenated into SQL.
	switch order {
	case "i.sort_title, i.id", "i.date_created desc, i.id desc":
	default:
		order = "i.sort_title, i.id"
	}
	q := `select i.id,i.public_id,i.title,i.sort_title,i.num,i.year,i.premiere_date,i.overview,i.genres,i.has_poster,i.poster_ver,i.rel_dir,i.series_key,i.season_no,i.nfo_mtime,
		l.name as lib, l.public_id as lib_pid, coalesce(m.mc,0) as mc, coalesce(m.ec,0) as ec
		from item i join library l on l.id=i.library_id
		left join (select item_id,count(*) as mc,sum(case when episode_no>0 then 1 else 0 end) as ec from media_file group by item_id) m on m.item_id=i.id
		where ` + strings.Join(where, " and ") + ` order by ` + order
	if sqlLimit > 0 {
		q += " limit ?"
		args = append(args, sqlLimit)
	}
	rows := c.queryMaps(q, args...)
	s.embyCacheMu.Lock()
	if s.embyCache == nil {
		s.embyCache = map[string]*embyListCacheEntry{}
	}
	if len(s.embyCache) > 20 {
		s.embyCache = map[string]*embyListCacheEntry{}
	}
	s.embyCache[cacheKey] = &embyListCacheEntry{at: time.Now(), rows: rows}
	s.embyCacheMu.Unlock()
	return rows
}

func (s *Server) embyRowByPublic(pub string) map[string]any {
	c := s.catUsable()
	if c == nil || pub == "" {
		return nil
	}
	rows := c.queryMaps(`select i.*, l.name as lib, l.public_id as lib_pid,
		(select count(*) from media_file mf where mf.item_id=i.id) as mc,
		(select coalesce(sum(case when mf.episode_no>0 then 1 else 0 end),0) from media_file mf where mf.item_id=i.id) as ec
		from item i join library l on l.id=i.library_id where i.public_id=? and i.deleted_at=0 limit 1`, pub)
	if len(rows) == 0 {
		return nil
	}
	return rows[0]
}

func embySeriesKeyOf(row map[string]any) string {
	if k := strings.TrimSpace(mapStr(row, "series_key")); k != "" {
		return k
	}
	return catalogSeriesKeyForItem(mapStr(row, "title"), mapStr(row, "rel_dir"))
}

func embySeriesNameOf(row map[string]any) string {
	return catalogSeriesTitle(mapStr(row, "title"), mapStr(row, "rel_dir"))
}

func embySeriesID(lib, key string) string {
	return "sr_" + base64.RawURLEncoding.EncodeToString([]byte(lib+"\x00"+key))
}

func embyParseSeriesID(id string) (lib, key string, ok bool) {
	if !strings.HasPrefix(id, "sr_") {
		return "", "", false
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(id, "sr_"))
	if err != nil {
		return "", "", false
	}
	parts := strings.SplitN(string(b), "\x00", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	return parts[0], parts[1], true
}

func embySeasonNo(row map[string]any) int {
	return int(mapInt64Must(row, "season_no"))
}

func embySeasonName(season int) string {
	if season <= 0 {
		return "Specials"
	}
	return fmt.Sprintf("Season %d", season)
}

func embySeasonID(lib, key string, season int) string {
	return "se_" + base64.RawURLEncoding.EncodeToString([]byte(lib+"\x00"+key)) + "." + strconv.Itoa(season)
}

func embyParseSeasonID(id string) (lib, key string, season int, ok bool) {
	if !strings.HasPrefix(id, "se_") {
		return "", "", 0, false
	}
	rest := strings.TrimPrefix(id, "se_")
	i := strings.LastIndex(rest, ".")
	if i <= 0 {
		return "", "", 0, false
	}
	n, err := strconv.Atoi(rest[i+1:])
	if err != nil || n < 0 {
		return "", "", 0, false
	}
	b, err := base64.RawURLEncoding.DecodeString(rest[:i])
	if err != nil {
		return "", "", 0, false
	}
	parts := strings.SplitN(string(b), "\x00", 2)
	if len(parts) != 2 {
		return "", "", 0, false
	}
	return parts[0], parts[1], n, true
}

func (s *Server) embySeriesRows(r *http.Request, lib, key string) []map[string]any {
	c := s.catUsable()
	if c == nil || key == "" {
		return nil
	}
	where := []string{"i.deleted_at=0", "l.enabled=1", "i.series_key=?", "l.name=?"}
	args := []any{key, lib}
	where, args = appendAllowedLibFilter(where, args, "l.name", s.allowedLibraries(r))
	rows := c.queryMaps(`select i.*, l.name as lib, l.public_id as lib_pid,
		(select count(*) from media_file mf where mf.item_id=i.id) as mc,
		(select coalesce(sum(case when mf.episode_no>0 then 1 else 0 end),0) from media_file mf where mf.item_id=i.id) as ec
		from item i join library l on l.id=i.library_id where `+strings.Join(where, " and ")+` order by i.season_no, i.id`, args...)
	return rows
}

type embySeriesGroup struct {
	key  string
	rows []map[string]any
}

func embyGroupSeries(rows []map[string]any) []embySeriesGroup {
	idx := map[string]int{}
	out := []embySeriesGroup{}
	for _, row := range rows {
		if mapInt64Must(row, "ec") == 0 {
			continue
		}
		lib := mapStr(row, "lib")
		key := embySeriesKeyOf(row)
		gk := lib + "\x00" + key
		if i, ok := idx[gk]; ok {
			out[i].rows = append(out[i].rows, row)
			continue
		}
		idx[gk] = len(out)
		out = append(out, embySeriesGroup{key: gk, rows: []map[string]any{row}})
	}
	return out
}

func (s *Server) embyImageTag(row map[string]any) string {
	v := mapInt64Must(row, "poster_ver")
	if v == 0 {
		v = 1
	}
	return strconv.FormatInt(v, 10)
}

func (s *Server) embySeriesDTO(g embySeriesGroup, r *http.Request) map[string]any {
	rows := g.rows
	sort.SliceStable(rows, func(i, j int) bool {
		si, sj := mapInt64Must(rows[i], "season_no"), mapInt64Must(rows[j], "season_no")
		if si == sj {
			return mapInt64Must(rows[i], "id") < mapInt64Must(rows[j], "id")
		}
		return si < sj
	})
	rep := rows[0]
	lib := mapStr(rep, "lib")
	key := embySeriesKeyOf(rep)
	sid := embySeriesID(lib, key)
	seasonMap, episodes := s.embyEpisodeUniq(rows)
	year, _ := mapInt64(rep, "year")
	sname := embySeriesNameOf(rep)
	out := map[string]any{
		"Name": sname, "SortName": sname,
		"Id": sid, "Type": "Series", "IsFolder": true, "ServerId": s.embyCompatServerID(),
		"LibraryId": "lib_" + catFirst(mapStr(rep, "lib_pid"), embyLibID(lib)),
		"Overview":  mapStr(rep, "overview"), "Genres": jsonStrArr(mapStr(rep, "genres")),
		"ProductionYear": year, "PremiereDate": embyDate(mapInt64Must(rep, "premiere_date")),
		"DateCreated": embyDateCreated(rep),
		"ChildCount":  len(seasonMap), "RecursiveItemCount": episodes,
		"ImageTags": map[string]any{"Primary": s.embyImageTag(rep)}, "BackdropImageTags": []string{},
		"UserData": map[string]any{"PlayedPercentage": 0, "UnplayedItemCount": 0, "Played": false},
	}
	return out
}

func embyDate(unix int64) string {
	if unix <= 0 {
		return ""
	}
	return time.Unix(unix, 0).Format("2006-01-02T15:04:05.0000000Z")
}

// embyDateCreated always returns a parseable ISO timestamp: Emby Web's item
// page passes item.DateCreated to Date.parse and throws RangeError("Invalid
// time value") when it is missing, which aborts playback with "播放错误".
func embyDateCreated(row map[string]any) string {
	if ts := mapInt64Must(row, "date_created"); ts > 0 {
		return embyDate(ts)
	}
	if ts := mapInt64Must(row, "premiere_date"); ts > 0 {
		return embyDate(ts)
	}
	return "1970-01-01T00:00:00.0000000Z"
}

func (s *Server) embySeasonDTO(row map[string]any, r *http.Request, count int64) map[string]any {
	lib := mapStr(row, "lib")
	key := embySeriesKeyOf(row)
	sid := embySeriesID(lib, key)
	season := embySeasonNo(row)
	name := embySeasonName(season)
	if count < 0 {
		count = mapInt64Must(row, "ec")
	}
	return map[string]any{
		"Name": name, "SortName": name,
		"Id": embySeasonID(lib, key, season), "Type": "Season", "IsFolder": true, "ServerId": s.embyCompatServerID(),
		"SeriesId": sid, "SeriesName": embySeriesNameOf(row), "IndexNumber": season,
		"ParentId": sid, "LibraryId": "lib_" + catFirst(mapStr(row, "lib_pid"), embyLibID(lib)),
		"Overview": mapStr(row, "overview"), "ProductionYear": mapInt64Must(row, "year"),
		"DateCreated": embyDateCreated(row),
		"ChildCount":  count, "RecursiveItemCount": count,
		"ImageTags": map[string]any{"Primary": s.embyImageTag(row)}, "BackdropImageTags": []string{},
		"UserData": map[string]any{"PlayedPercentage": 0, "Played": false},
	}
}

func (s *Server) embySeasonsForRows(rows []map[string]any, r *http.Request) []map[string]any {
	uniq, _ := s.embyEpisodeUniq(rows)
	acc := map[int]map[string]any{}
	order := []int{}
	for _, row := range rows {
		seen := map[int]bool{}
		files := s.catQueryMaps("select season_no, episode_no from media_file where item_id=? and episode_no>0", mapInt64Must(row, "id"))
		for _, f := range files {
			sn := embyFileSeason(row, f)
			if seen[sn] {
				continue
			}
			seen[sn] = true
			if cur, ok := acc[sn]; !ok {
				acc[sn] = row
				order = append(order, sn)
			} else if mapInt64Must(cur, "has_poster") == 0 && mapInt64Must(row, "has_poster") == 1 {
				acc[sn] = row
			}
		}
	}
	sort.Ints(order)
	out := []map[string]any{}
	for _, sn := range order {
		out = append(out, s.embySeasonDTO(acc[sn], r, int64(len(uniq[sn]))))
	}
	return out
}

func (s *Server) embyMovieUserData(row map[string]any, r *http.Request) map[string]any {
	out := map[string]any{"Played": false, "PlaybackPositionTicks": 0, "IsFavorite": false}
	c := s.catUsable()
	if c == nil {
		return out
	}
	itemID := mapInt64Must(row, "id")
	userKey := s.reqUserKey(r)
	var fav, played int64
	if udb := s.userDB(); udb != nil {
		_ = udb.QueryRow("select coalesce(favorite,0), coalesce(played,0) from item_user where item_id=? and user_key=?", itemID, userKey).Scan(&fav, &played)
		var pos int64
		_ = udb.QueryRow("select coalesce(max(position_ms),0) from play_progress where item_id=? and user_key=?", itemID, userKey).Scan(&pos)
		out["PlaybackPositionTicks"] = pos * 10000
	}
	out["Played"] = played == 1
	out["IsFavorite"] = fav == 1
	return out
}

func (s *Server) embyMovieDTO(row map[string]any, r *http.Request) map[string]any {
	lib := mapStr(row, "lib")
	year, _ := mapInt64(row, "year")
	return map[string]any{
		"Name": mapStr(row, "title"), "SortName": catFirst(mapStr(row, "sort_title"), mapStr(row, "title")),
		"Id": "mv_" + mapStr(row, "public_id"), "Type": "Movie", "MediaType": "Video", "ServerId": s.embyCompatServerID(),
		"LibraryId": "lib_" + catFirst(mapStr(row, "lib_pid"), embyLibID(lib)),
		"Overview":  mapStr(row, "overview"), "Genres": jsonStrArr(mapStr(row, "genres")),
		"ProductionYear": year, "PremiereDate": embyDate(mapInt64Must(row, "premiere_date")),
		"DateCreated":      embyDateCreated(row),
		"MediaSourceCount": mapInt64Must(row, "mc"),
		"ImageTags":        map[string]any{"Primary": s.embyImageTag(row)}, "BackdropImageTags": []string{},
		"UserData": s.embyMovieUserData(row, r),
	}
}

func (s *Server) embyEpisodeDTO(item map[string]any, file map[string]any, r *http.Request) map[string]any {
	return s.embyEpisodeDTOWithFiles(item, file, []embyEpisodeFile{{item: item, file: file}}, r)
}

func (s *Server) embyEpisodeDTOWithFiles(item map[string]any, file map[string]any, files []embyEpisodeFile, r *http.Request) map[string]any {
	pub := mapStr(item, "public_id")
	fid := mapInt64Must(file, "id")
	lib := mapStr(item, "lib")
	key := embySeriesKeyOf(item)
	sid := embySeriesID(lib, key)
	season := embyFileSeason(item, file)
	ep := int(mapInt64Must(file, "episode_no"))
	userKey := s.reqUserKey(r)
	ud := s.embyEpisodeUserDataFiles(files, userKey)
	if len(files) == 0 {
		files = []embyEpisodeFile{{item: item, file: file}}
	}
	name := catalogFileLabel(file, true)
	if name == "" || name == "默认" {
		name = fmt.Sprintf("Episode %d", ep)
	}
	return map[string]any{
		"Name": name, "SortName": fmt.Sprintf("%04d", ep),
		"Id": "ep_" + pub + "_" + strconv.FormatInt(fid, 10), "Type": "Episode", "MediaType": "Video", "ServerId": s.embyCompatServerID(),
		"SeriesId": sid, "SeriesName": embySeriesNameOf(item), "SeasonId": embySeasonID(lib, key, season),
		"SeasonName": embySeasonName(season), "IndexNumber": ep, "ParentIndexNumber": season,
		"ParentId": embySeasonID(lib, key, season), "LibraryId": "lib_" + catFirst(mapStr(item, "lib_pid"), embyLibID(lib)),
		"Overview": mapStr(item, "overview"), "ProductionYear": mapInt64Must(item, "year"),
		"DateCreated":      embyDateCreated(item),
		"MediaSourceCount": len(files), "LocationType": "FileSystem",
		"Container": strings.TrimPrefix(filepath.Ext(mapStr(file, "host_path")), "."),
		"Size":      mapInt64Must(file, "size"),
		"Path":      mapStr(file, "host_path"),
		"ImageTags": map[string]any{"Primary": s.embyImageTag(item)}, "BackdropImageTags": []string{},
		"UserData": ud,
	}
}

func (s *Server) embyEpisodeUserDataFiles(files []embyEpisodeFile, userKey string) map[string]any {
	out := map[string]any{"Played": false, "PlaybackPositionTicks": 0, "IsFavorite": false}
	if len(files) == 0 {
		return out
	}
	c := s.catUsable()
	if c == nil {
		return out
	}
	udb := s.userDB()
	if udb == nil {
		return out
	}
	played, fav := false, false
	var maxPos int64
	for _, ef := range files {
		itemID := mapInt64Must(ef.item, "id")
		fid := mapInt64Must(ef.file, "id")
		var p, f int64
		_ = udb.QueryRow("select coalesce(played,0), coalesce(favorite,0) from media_user where item_id=? and media_file_id=? and user_key=?", itemID, fid, userKey).Scan(&p, &f)
		if p == 1 {
			played = true
		}
		if f == 1 {
			fav = true
		}
		var pos int64
		_ = udb.QueryRow("select coalesce(position_ms,0) from play_progress where item_id=? and media_file_id=? and user_key=?", itemID, fid, userKey).Scan(&pos)
		if pos > maxPos {
			maxPos = pos
		}
	}
	out["Played"] = played
	out["IsFavorite"] = fav
	out["PlaybackPositionTicks"] = maxPos * 10000
	return out
}

func (s *Server) embyEpisodesForItem(item map[string]any, r *http.Request) []map[string]any {
	return s.embyEpisodesForRows(r, []map[string]any{item})
}

func (s *Server) embyItemsRoute(w http.ResponseWriter, r *http.Request, rest string) {
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) > 1 && strings.HasPrefix(strings.ToLower(strings.Join(parts[1:], "/")), "images/") {
		// Emby Web loads <img src> without an auth header; item ids are opaque.
	} else if !s.embyRequireAuth(w, r) {
		return
	}
	if len(parts) == 0 || parts[0] == "" {
		writeJSON(w, 404, map[string]any{"error": "not found"})
		return
	}
	switch strings.ToLower(parts[0]) {
	case "counts":
		s.embyCounts(w, r)
		return
	case "genres":
		s.embyGenres(w, r)
		return
	case "filters":
		s.embyFilters(w, r, false)
		return
	case "filters2":
		s.embyFilters(w, r, true)
		return
	}
	id := parts[0]
	if len(parts) == 1 {
		s.embyItemDetail(w, r, id)
		return
	}
	sub := strings.Join(parts[1:], "/")
	subL := strings.ToLower(sub)
	switch {
	case subL == "similar":
		s.embySimilar(w, r, id)
	case subL == "playbackinfo":
		s.embyPlaybackInfo(w, r, id)
	case subL == "download":
		s.embyStream(w, r, id)
	case subL == "refresh":
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"error": "method not allowed"})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case strings.HasPrefix(subL, "images/"):
		kind := sub[len("Images/"):]
		if i := strings.Index(kind, "/"); i >= 0 {
			kind = kind[:i]
		}
		s.embyImage(w, r, id, strings.ToLower(kind))
	default:
		writeJSON(w, 404, map[string]any{"error": "not found"})
	}
}

func (s *Server) embyVideosRoute(w http.ResponseWriter, r *http.Request, rest string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeJSON(w, 404, map[string]any{"error": "not found"})
		return
	}
	id := parts[0]
	sub := ""
	if len(parts) > 1 {
		sub = strings.Join(parts[1:], "/")
	}
	subL := strings.ToLower(sub)
	if fidStr, idxStr, ok := embySubtitleIndex(sub); ok {
		s.embySubtitleVTT(w, r, id, fidStr, idxStr)
		return
	}
	switch {
	case strings.HasPrefix(subL, "stream"):
		s.embyStream(w, r, id)
	case subL == "transcode":
		s.embyTranscode(w, r, id)
	case subL == "master.m3u8" || subL == "main.m3u8":
		s.embyHLSPlaylist(w, r, id)
	case strings.HasPrefix(subL, "seg_") && strings.HasSuffix(subL, ".ts"):
		s.embyHLSSegment(w, r, id, subL)
	case subL == "similar":
		s.embySimilar(w, r, id)
	case subL == "playbackinfo":
		s.embyPlaybackInfo(w, r, id)
	default:
		writeJSON(w, 404, map[string]any{"error": "not found"})
	}
}

func (s *Server) embyShowsRoute(w http.ResponseWriter, r *http.Request, rest string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeJSON(w, 404, map[string]any{"error": "not found"})
		return
	}
	if strings.EqualFold(parts[0], "NextUp") {
		s.embyNextUp(w, r)
		return
	}
	id := parts[0]
	sub := ""
	if len(parts) > 1 {
		sub = strings.Join(parts[1:], "/")
	}
	switch strings.ToLower(sub) {
	case "seasons":
		s.embySeriesSeasons(w, r, id)
	case "episodes":
		s.embySeriesEpisodes(w, r, id)
	case "":
		s.embyItemDetail(w, r, id)
	default:
		writeJSON(w, 404, map[string]any{"error": "not found"})
	}
}

func (s *Server) embySeriesSeasons(w http.ResponseWriter, r *http.Request, id string) {
	lib, key, ok := embyParseSeriesID(id)
	if !ok {
		writeJSON(w, 404, map[string]any{"error": "series not found"})
		return
	}
	rows := s.embySeriesRows(r, lib, key)
	out := s.embySeasonsForRows(rows, r)
	writeJSON(w, 200, map[string]any{"Items": out, "TotalRecordCount": len(out), "StartIndex": 0, "HasMore": false})
}

func (s *Server) embySeriesEpisodes(w http.ResponseWriter, r *http.Request, id string) {
	lib, key, ok := embyParseSeriesID(id)
	if !ok {
		writeJSON(w, 404, map[string]any{"error": "series not found"})
		return
	}
	q := r.URL.Query()
	start := parseLimit(q.Get("StartIndex"), 0)
	limit := parseLimit(q.Get("Limit"), 100)
	if limit <= 0 {
		limit = 100
	}
	seasonFilter := -1
	legacyPub := ""
	if raw := q.Get("SeasonId"); raw != "" {
		if lib2, key2, sn, ok := embyParseSeasonID(raw); ok {
			if lib2 != lib || key2 != key {
				writeJSON(w, 200, embyPage([]map[string]any{}, start, limit))
				return
			}
			seasonFilter = sn
		} else if strings.HasPrefix(raw, "se_") {
			legacyPub = strings.TrimPrefix(raw, "se_")
		}
	}
	rows := s.embySeriesRows(r, lib, key)
	filtered := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		if legacyPub != "" && mapStr(row, "public_id") != legacyPub {
			continue
		}
		filtered = append(filtered, row)
	}
	eps := s.embyEpisodesForRows(r, filtered)
	if seasonFilter >= 0 {
		kept := eps[:0]
		for _, ep := range eps {
			if sn, _ := ep["ParentIndexNumber"].(int); sn == seasonFilter {
				kept = append(kept, ep)
			}
		}
		eps = kept
	}
	writeJSON(w, 200, embyPage(eps, start, limit))
}

func (s *Server) embySeriesChildren(w http.ResponseWriter, r *http.Request, parent string, start, limit int) {
	lib, key, ok := embyParseSeriesID(parent)
	if !ok {
		writeJSON(w, 200, embyPage([]map[string]any{}, start, limit))
		return
	}
	rows := s.embySeriesRows(r, lib, key)
	items := s.embySeasonsForRows(rows, r)
	writeJSON(w, 200, embyPage(items, start, limit))
}

func embySortEpisodes(eps []map[string]any) {
	sort.SliceStable(eps, func(i, j int) bool {
		si, _ := eps[i]["ParentIndexNumber"].(int)
		sj, _ := eps[j]["ParentIndexNumber"].(int)
		if si == sj {
			ei, _ := eps[i]["IndexNumber"].(int)
			ej, _ := eps[j]["IndexNumber"].(int)
			return ei < ej
		}
		return si < sj
	})
}

func (s *Server) embySeasonEpisodes(w http.ResponseWriter, r *http.Request, seasonID string, start, limit int) {
	if lib, key, season, ok := embyParseSeasonID(seasonID); ok {
		rows := s.embySeriesRows(r, lib, key)
		all := s.embyEpisodesForRows(r, rows)
		items := all[:0]
		for _, ep := range all {
			if sn, _ := ep["ParentIndexNumber"].(int); sn == season {
				items = append(items, ep)
			}
		}
		writeJSON(w, 200, embyPage(items, start, limit))
		return
	}
	pub := strings.TrimPrefix(seasonID, "se_")
	if s.denyItemAccess(w, r, pub, true) {
		return
	}
	row := s.embyRowByPublic(pub)
	if row == nil {
		writeJSON(w, 200, embyPage([]map[string]any{}, start, limit))
		return
	}
	items := s.embyEpisodesForItem(row, r)
	embySortEpisodes(items)
	writeJSON(w, 200, embyPage(items, start, limit))
}

func (s *Server) embyItemDetail(w http.ResponseWriter, r *http.Request, id string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	switch {
	case strings.HasPrefix(id, "lib_"):
		pid := strings.TrimPrefix(id, "lib_")
		name := s.embyLibNameByPublicID(pid)
		allowed := false
		if name != "" {
			for _, l := range s.filteredLibraries(r) {
				if l.Name == name {
					allowed = true
					break
				}
			}
		}
		if !allowed {
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return
		}
		ct := s.embyLibCollectionType(name)
		subviews := []string{"movies"}
		if ct == "tvshows" {
			subviews = []string{"series"}
		} else if ct == "" {
			subviews = []string{"movies", "series"}
		}
		writeJSON(w, 200, map[string]any{
			"Id": id, "Name": name, "Type": "CollectionFolder", "CollectionType": ct,
			"Subviews": subviews, "IsFolder": true,
			"ServerId": s.embyCompatServerID(), "ImageTags": map[string]any{}, "BackdropImageTags": []string{},
		})
		return
	case strings.HasPrefix(id, "sr_"):
		lib, key, ok := embyParseSeriesID(id)
		if !ok {
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return
		}
		rows := s.embySeriesRows(r, lib, key)
		if len(rows) == 0 {
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return
		}
		g := embySeriesGroup{rows: rows}
		writeJSON(w, 200, s.embySeriesDTO(g, r))
		return
	case strings.HasPrefix(id, "se_"):
		if lib, key, season, ok := embyParseSeasonID(id); ok {
			rows := s.embySeriesRows(r, lib, key)
			var found map[string]any
			uniq, _ := s.embyEpisodeUniq(rows)
			count := int64(len(uniq[season]))
			for _, row := range rows {
				seen := false
				files := s.catQueryMaps("select season_no, episode_no from media_file where item_id=? and episode_no>0", mapInt64Must(row, "id"))
				for _, f := range files {
					if embyFileSeason(row, f) == season {
						seen = true
						break
					}
				}
				if !seen {
					continue
				}
				if found == nil || (mapInt64Must(found, "has_poster") == 0 && mapInt64Must(row, "has_poster") == 1) {
					found = row
				}
			}
			if found == nil {
				writeJSON(w, 404, map[string]any{"error": "not found"})
				return
			}
			writeJSON(w, 200, s.embySeasonDTO(found, r, count))
			return
		}
		pub := strings.TrimPrefix(id, "se_")
		if s.denyItemAccess(w, r, pub, false) {
			return
		}
		row := s.embyRowByPublic(pub)
		if row == nil {
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return
		}
		writeJSON(w, 200, s.embySeasonDTO(row, r, -1))
		return
	case strings.HasPrefix(id, "ep_"):
		pub, fid, ok := embyParseEpisodeID(id)
		if !ok {
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return
		}
		if s.denyItemAccess(w, r, pub, false) {
			return
		}
		all, row := s.embyEpisodeFilesForID(r, pub, fid)
		if row == nil {
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return
		}
		if len(all) == 0 {
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return
		}
		dto := s.embyEpisodeDTOWithFiles(all[0].item, all[0].file, all, r)
		dto["MediaSources"] = s.embyMediaSourcesForFiles(r, id, all)
		writeJSON(w, 200, dto)
		return
	default:
		pub := strings.TrimPrefix(id, "mv_")
		if s.denyItemAccess(w, r, pub, false) {
			return
		}
		row := s.embyRowByPublic(pub)
		if row == nil {
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return
		}
		dto := s.embyMovieDTO(row, r)
		dto["MediaSources"] = s.embyMediaSources(r, "mv_"+pub, pub, 0)
		writeJSON(w, 200, dto)
	}
}

func embyParseEpisodeID(id string) (pub string, fid int64, ok bool) {
	rest := strings.TrimPrefix(id, "ep_")
	i := strings.LastIndex(rest, "_")
	if i <= 0 {
		return "", 0, false
	}
	fid, err := strconv.ParseInt(rest[i+1:], 10, 64)
	if err != nil || fid <= 0 {
		return "", 0, false
	}
	return rest[:i], fid, true
}

type embyEpisodeFile struct {
	item map[string]any
	file map[string]any
}

func embyFileSeason(item, file map[string]any) int {
	season := int(mapInt64Must(file, "season_no"))
	if season <= 0 {
		season = int(mapInt64Must(item, "season_no"))
	}
	return season
}

func (s *Server) embyEpisodeFiles(r *http.Request, lib, key string, season, ep int) []embyEpisodeFile {
	rows := s.embySeriesRows(r, lib, key)
	out := []embyEpisodeFile{}
	for _, row := range rows {
		files := s.catQueryMaps("select * from media_file where item_id=? and episode_no=? order by is_primary desc, id", mapInt64Must(row, "id"), ep)
		for _, f := range files {
			if embyFileSeason(row, f) != season {
				continue
			}
			out = append(out, embyEpisodeFile{item: row, file: f})
		}
	}
	return out
}

func (s *Server) embyEpisodeFilesFor(r *http.Request, item, file map[string]any) []embyEpisodeFile {
	ep := int(mapInt64Must(file, "episode_no"))
	if ep <= 0 {
		return nil
	}
	return s.embyEpisodeFiles(r, mapStr(item, "lib"), embySeriesKeyOf(item), embyFileSeason(item, file), ep)
}

func (s *Server) embyEpisodeFilesForID(r *http.Request, pub string, fid int64) ([]embyEpisodeFile, map[string]any) {
	row := s.embyRowByPublic(pub)
	if row == nil {
		return nil, nil
	}
	files := s.catQueryMaps("select * from media_file where id=? and item_id=? limit 1", fid, mapInt64Must(row, "id"))
	if len(files) == 0 {
		return nil, row
	}
	return s.embyEpisodeFilesFor(r, row, files[0]), row
}

func (s *Server) embyEpisodeUniq(rows []map[string]any) (map[int]map[int]bool, int) {
	out := map[int]map[int]bool{}
	total := 0
	for _, row := range rows {
		files := s.catQueryMaps("select season_no, episode_no from media_file where item_id=? and episode_no>0", mapInt64Must(row, "id"))
		for _, f := range files {
			sn := embyFileSeason(row, f)
			ep := int(mapInt64Must(f, "episode_no"))
			if out[sn] == nil {
				out[sn] = map[int]bool{}
			}
			if !out[sn][ep] {
				out[sn][ep] = true
				total++
			}
		}
	}
	return out, total
}

func (s *Server) embyEpisodesForRows(r *http.Request, rows []map[string]any) []map[string]any {
	type agg struct {
		item  map[string]any
		file  map[string]any
		files []embyEpisodeFile
	}
	idx := map[[2]int]int{}
	groups := []*agg{}
	for _, row := range rows {
		files := s.catQueryMaps("select * from media_file where item_id=? and episode_no>0 order by is_primary desc, id", mapInt64Must(row, "id"))
		for _, f := range files {
			season := embyFileSeason(row, f)
			ep := int(mapInt64Must(f, "episode_no"))
			k := [2]int{season, ep}
			ef := embyEpisodeFile{item: row, file: f}
			if i, ok := idx[k]; ok {
				groups[i].files = append(groups[i].files, ef)
				continue
			}
			idx[k] = len(groups)
			groups = append(groups, &agg{item: row, file: f, files: []embyEpisodeFile{ef}})
		}
	}
	out := make([]map[string]any, 0, len(groups))
	for _, g := range groups {
		out = append(out, s.embyEpisodeDTOWithFiles(g.item, g.file, g.files, r))
	}
	embySortEpisodes(out)
	return out
}

func (s *Server) embyImage(w http.ResponseWriter, r *http.Request, id, kind string) {
	kindLow := strings.ToLower(kind)
	pub := ""
	switch {
	case strings.HasPrefix(id, "sr_"):
		lib, key, ok := embyParseSeriesID(id)
		if ok {
			rows := s.embySeriesRows(r, lib, key)
			if len(rows) > 0 {
				pub = mapStr(rows[0], "public_id")
			}
		}
	case strings.HasPrefix(id, "ep_"):
		pub, _, _ = embyParseEpisodeID(id)
	case strings.HasPrefix(id, "se_"):
		if lib, key, season, ok := embyParseSeasonID(id); ok {
			for _, row := range s.embySeriesRows(r, lib, key) {
				if embySeasonNo(row) == season {
					pub = mapStr(row, "public_id")
					if mapInt64Must(row, "has_poster") == 1 {
						break
					}
				}
			}
		} else {
			pub = strings.TrimPrefix(id, "se_")
		}
	case strings.HasPrefix(id, "mv_"):
		pub = strings.TrimPrefix(id, "mv_")
	default:
		pub = id
	}
	if pub == "" {
		writeText(w, 404, "not found")
		return
	}
	if s.denyItemAccess(w, r, pub, false) {
		return
	}
	if kindLow == "primary" || kindLow == "poster" {
		s.handleCatalogPoster(w, r, pub, "")
		return
	}
	if kindLow == "backdrop" || kindLow == "thumb" {
		s.handleCatalogImage(w, r, pub, "backdrop")
		return
	}
	writeText(w, 404, "not found")
}

type embyDeviceProfile struct {
	DirectPlayProfiles []struct {
		Container  string `json:"Container"`
		Type       string `json:"Type"`
		VideoCodec string `json:"VideoCodec"`
		AudioCodec string `json:"AudioCodec"`
	} `json:"DirectPlayProfiles"`
}

func parseEmbyDeviceProfile(r *http.Request) (*embyDeviceProfile, int64, bool) {
	if r.Method != http.MethodPost {
		return nil, 0, false
	}
	body, tooBig := readBody(r, 2<<20)
	if tooBig || len(body) == 0 {
		return nil, 0, false
	}
	var wrapper struct {
		DeviceProfile      embyDeviceProfile `json:"DeviceProfile"`
		StartTimeTicks     int64             `json:"StartTimeTicks"`
		StartPositionTicks int64             `json:"StartPositionTicks"`
		IsPlayback         bool              `json:"IsPlayback"`
		AutoOpenLiveStream bool              `json:"AutoOpenLiveStream"`
	}
	if json.Unmarshal(body, &wrapper) != nil {
		return nil, 0, false
	}
	start := wrapper.StartTimeTicks
	if start <= 0 {
		start = wrapper.StartPositionTicks
	}
	playbackIntent := wrapper.IsPlayback || wrapper.AutoOpenLiveStream
	if len(wrapper.DeviceProfile.DirectPlayProfiles) == 0 {
		return nil, start, playbackIntent
	}
	return &wrapper.DeviceProfile, start, playbackIntent
}

func embyProfileListHas(list, val string) bool {
	val = strings.ToLower(strings.TrimSpace(val))
	if list == "" {
		return true
	}
	for _, item := range strings.Split(list, ",") {
		if strings.ToLower(strings.TrimSpace(item)) == val {
			return true
		}
	}
	return false
}

func embyProfileDirectPlay(prof *embyDeviceProfile, container, vcodec, acodec string) bool {
	if prof == nil {
		return true
	}
	vc := strings.ToLower(strings.TrimSpace(vcodec))
	if vc == "" {
		return true
	}
	if vc == "h265" {
		vc = "hevc"
	}
	ct := strings.ToLower(strings.TrimSpace(container))
	if ct == "strm" || ct == "" {
		ct = "mp4"
	}
	ac := strings.ToLower(strings.TrimSpace(acodec))
	for _, p := range prof.DirectPlayProfiles {
		if !strings.EqualFold(p.Type, "Video") {
			continue
		}
		if !embyProfileListHas(p.Container, ct) {
			continue
		}
		if !embyProfileListHas(p.VideoCodec, vc) {
			continue
		}
		if ac != "" && p.AudioCodec != "" && !embyProfileListHas(p.AudioCodec, ac) {
			continue
		}
		return true
	}
	return false
}

func (s *Server) embyPlaybackInfo(w http.ResponseWriter, r *http.Request, id string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	prof, startTicks, playbackIntent := parseEmbyDeviceProfile(r)
	q := r.URL.Query()
	for _, key := range []string{"StartTimeTicks", "StartPositionTicks"} {
		if v := strings.TrimSpace(q.Get(key)); v != "" {
			if t, err := strconv.ParseInt(v, 10, 64); err == nil && t > 0 {
				startTicks = t
				break
			}
		}
	}
	pub := ""
	only := int64(0)
	switch {
	case strings.HasPrefix(id, "ep_"):
		pub, only, _ = embyParseEpisodeID(id)
	case strings.HasPrefix(id, "mv_"):
		pub = strings.TrimPrefix(id, "mv_")
	default:
		pub = id
	}
	if pub == "" {
		writeJSON(w, 404, map[string]any{"error": "not found"})
		return
	}
	if s.denyItemAccess(w, r, pub, true) {
		return
	}
	sources := []map[string]any{}
	if strings.HasPrefix(id, "ep_") {
		all, _ := s.embyEpisodeFilesForID(r, pub, only)
		if len(all) > 0 {
			sources = s.embyMediaSourcesForFilesProfile(r, id, all, prof, startTicks)
		}
	}
	if len(sources) == 0 {
		sources = s.embyMediaSourcesProfile(r, id, pub, only, prof, startTicks)
	}
	if playbackIntent && len(sources) > 0 {
		if src := sources[0]; src["SupportsTranscoding"] == true {
			if sid, _ := src["Id"].(string); sid != "" {
				if fid, err := strconv.ParseInt(sid, 10, 64); err == nil && fid > 0 {
					if rows := s.catQueryMaps("select host_path from media_file where id=? limit 1", fid); len(rows) > 0 {
						startSec := float64(startTicks) / 1e7
						if startSec < 0 {
							startSec = 0
						}
						switch rt := src["RunTimeTicks"].(type) {
						case int64:
							if total := float64(rt) / 1e7; total > 0 && startSec >= total {
								startSec = total - 0.05
							}
						case float64:
							if total := rt / 1e7; total > 0 && startSec >= total {
								startSec = total - 0.05
							}
						}
						idx := hlsSegIndex(startSec)
						if idx < 0 {
							idx = 0
						}
						s.hlsPrestart(mapStr(rows[0], "host_path"), idx)
					}
				}
			}
		}
	}
	writeJSON(w, 200, map[string]any{
		"MediaSources": sources, "PlaySessionId": newOpaqueID(),
	})
}

func (s *Server) embyMediaSources(r *http.Request, embyID, pub string, onlyFileID int64) []map[string]any {
	return s.embyMediaSourcesProfile(r, embyID, pub, onlyFileID, nil, 0)
}

func (s *Server) embyMediaSourcesProfile(r *http.Request, embyID, pub string, onlyFileID int64, prof *embyDeviceProfile, startTicks int64) []map[string]any {
	row := s.embyRowByPublic(pub)
	if row == nil {
		return []map[string]any{}
	}
	itemID := mapInt64Must(row, "id")
	files := s.catQueryMaps("select * from media_file where item_id=? order by is_primary desc, id", itemID)
	efs := []embyEpisodeFile{}
	for _, f := range files {
		fid := mapInt64Must(f, "id")
		if onlyFileID > 0 && fid != onlyFileID {
			continue
		}
		efs = append(efs, embyEpisodeFile{item: row, file: f})
	}
	return s.embyMediaSourcesForFilesProfile(r, embyID, efs, prof, startTicks)
}

func (s *Server) embyMediaSourcesForFiles(r *http.Request, embyID string, files []embyEpisodeFile) []map[string]any {
	return s.embyMediaSourcesForFilesProfile(r, embyID, files, nil, 0)
}

func (s *Server) embyMediaSourcesForFilesProfile(r *http.Request, embyID string, files []embyEpisodeFile, prof *embyDeviceProfile, startTicks int64) []map[string]any {
	out := []map[string]any{}
	tok := embyTokenFromRequest(r)
	for _, ef := range files {
		f := ef.file
		fid := mapInt64Must(f, "id")
		host := mapStr(f, "host_path")
		pr := s.mediaProbeCached(fid, host)
		if strings.HasSuffix(strings.ToLower(host), ".strm") {
			pr = s.mediaProbeStrmCached(fid, host)
		}
		container := strings.TrimPrefix(filepath.Ext(host), ".")
		if container == "" {
			container = pr.Container
		}
		streams := []map[string]any{}
		if pr.VCodec != "" {
			streams = append(streams, map[string]any{
				"Type": "Video", "Index": 0, "Codec": pr.VCodec, "Tag": pr.CodecTag,
				"Width": pr.Width, "Height": pr.Height, "DisplayTitle": pr.VCodec,
				"IsDefault": true,
			})
		}
		if pr.ACodec != "" {
			streams = append(streams, map[string]any{
				"Type": "Audio", "Index": 1, "Codec": pr.ACodec, "DisplayTitle": pr.ACodec,
				"IsDefault": true,
			})
		}
		streams = append(streams, s.embySubtitleStreams(fid, embyID, tok)...)
		streamURL := "/emby/Videos/" + url.PathEscape(embyID) + "/stream?Static=true&MediaSourceId=" + strconv.FormatInt(fid, 10)
		if tok != "" {
			streamURL += "&api_key=" + url.QueryEscape(tok)
		}
		direct := embyProfileDirectPlay(prof, container, pr.VCodec, pr.ACodec)
		src := map[string]any{
			"Id": strconv.FormatInt(fid, 10), "Name": filepath.Base(host), "Path": streamURL,
			"Protocol": "Http", "Type": "Default", "Container": container,
			"RequiredHttpHeaders": map[string]string{},
			"Size":                mapInt64Must(f, "size"), "Bitrate": pr.Bitrate,
			"SupportsDirectPlay": direct, "SupportsDirectStream": direct, "SupportsTranscoding": false,
			"DirectStreamUrl": streamURL,
			"RunTimeTicks":    pr.DurationMs * 10000,
			"MediaStreams":    streams,
		}
		if !direct {
			// apiClient.getUrl prepends /emby to relative names, so keep this
			// relative path free of the /emby prefix. HLS playlists cover the
			// whole timeline; clients seek to the resume position themselves.
			transURL := "/Videos/" + url.PathEscape(embyID) + "/master.m3u8?MediaSourceId=" + strconv.FormatInt(fid, 10)
			if startTicks > 0 {
				transURL += "&StartTimeTicks=" + strconv.FormatInt(startTicks, 10)
			}
			if tok != "" {
				transURL += "&api_key=" + url.QueryEscape(tok)
			}
			src["SupportsTranscoding"] = true
			src["TranscodingUrl"] = transURL
			src["TranscodingSubProtocol"] = "hls"
			src["TranscodingContainer"] = "ts"
			src["TranscodingMimeType"] = "application/x-mpegURL"
		}
		out = append(out, src)
	}
	return out
}

func (s *Server) embyResolveStreamFile(w http.ResponseWriter, r *http.Request, id string) string {
	hp := ""
	q := r.URL.Query()
	ms := strings.TrimSpace(q.Get("MediaSourceId"))
	if strings.HasPrefix(id, "ep_") {
		pub, fid, ok := embyParseEpisodeID(id)
		if !ok {
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return ""
		}
		if s.denyItemAccess(w, r, pub, true) {
			return ""
		}
		all, _ := s.embyEpisodeFilesForID(r, pub, fid)
		if len(all) == 0 {
			writeJSON(w, 404, map[string]any{"error": "no source"})
			return ""
		}
		target := all[0]
		if ms != "" {
			if want, _ := strconv.ParseInt(ms, 10, 64); want > 0 {
				for _, ef := range all {
					if mapInt64Must(ef.file, "id") == want {
						target = ef
						break
					}
				}
			}
		}
		if s.denyItemAccess(w, r, mapStr(target.item, "public_id"), true) {
			return ""
		}
		hp = mapStr(target.file, "host_path")
	} else {
		pub := id
		if strings.HasPrefix(id, "mv_") {
			pub = strings.TrimPrefix(id, "mv_")
		}
		if s.denyItemAccess(w, r, pub, true) {
			return ""
		}
		row := s.embyRowByPublic(pub)
		if row == nil {
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return ""
		}
		itemID := mapInt64Must(row, "id")
		fid := int64(0)
		if ms != "" {
			fid, _ = strconv.ParseInt(ms, 10, 64)
		}
		if fid > 0 {
			if rows := s.catQueryMaps("select host_path from media_file where id=? and item_id=? limit 1", fid, itemID); len(rows) > 0 {
				hp = mapStr(rows[0], "host_path")
			}
		}
		if hp == "" {
			if rows := s.catQueryMaps("select host_path from media_file where item_id=? order by is_primary desc, id limit 1", itemID); len(rows) > 0 {
				hp = mapStr(rows[0], "host_path")
			}
		}
	}
	if hp == "" {
		writeJSON(w, 404, map[string]any{"error": "no source"})
	}
	return hp
}

func (s *Server) embyStream(w http.ResponseWriter, r *http.Request, id string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	hp := s.embyResolveStreamFile(w, r, id)
	if hp == "" {
		return
	}
	if strings.HasSuffix(strings.ToLower(hp), ".strm") {
		u := readStrm(hp)
		if u == "" {
			writeJSON(w, 404, map[string]any{"error": "empty strm"})
			return
		}
		r2 := r.Clone(context.WithValue(r.Context(), mediaURLTrustKey{}, true))
		r2.URL = &url.URL{Path: "/api/emby/media", RawQuery: url.Values{"u": {u}}.Encode()}
		s.handleEmbyMedia(w, r2)
		return
	}
	r2 := r.Clone(r.Context())
	r2.URL = &url.URL{Path: "/api/local/stream", RawQuery: url.Values{"p": {hp}}.Encode()}
	s.handleLocalStream(w, r2)
}

// embyTranscode converts the selected source to H.264/AAC fragmented MP4 for
// clients whose DeviceProfile cannot direct-play the original codec.
func (s *Server) embyTranscode(w http.ResponseWriter, r *http.Request, id string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	hp := s.embyResolveStreamFile(w, r, id)
	if hp == "" {
		return
	}
	input := hp
	isURL := false
	if strings.HasSuffix(strings.ToLower(hp), ".strm") {
		u := readStrm(hp)
		if u == "" {
			writeJSON(w, 404, map[string]any{"error": "empty strm"})
			return
		}
		input = u
		isURL = true
	}
	start := 0.0
	q := r.URL.Query()
	if v := strings.TrimSpace(q.Get("StartTimeTicks")); v != "" {
		if ticks, err := strconv.ParseInt(v, 10, 64); err == nil && ticks > 0 {
			start = float64(ticks) / 1e7
		}
	} else if v := strings.TrimSpace(q.Get("start")); v != "" {
		start, _ = strconv.ParseFloat(v, 64)
	}
	args := []string{"-hide_banner", "-loglevel", "error"}
	if start > 0 {
		args = append(args, "-ss", fmt.Sprintf("%.3f", start))
	}
	if isURL {
		args = append(args, "-user_agent", cdnUA, "-reconnect", "1", "-reconnect_streamed", "1", "-reconnect_delay_max", "2")
	}
	release, ok := s.acquireFFmpegSlot()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "服务器繁忙，请稍后再试"})
		return
	}
	defer release()
	args = append(args, "-i", input,
		"-map", "0:v:0", "-map", "0:a:0?",
		"-c:v", "libx264", "-preset", "ultrafast", "-crf", "26", "-pix_fmt", "yuv420p",
		"-g", "50",
		"-vf", "setpts=PTS-STARTPTS,scale='min(1920,iw)':-2",
		"-af", "asetpts=PTS-STARTPTS",
		"-c:a", "aac", "-b:a", "128k", "-ar", "48000", "-ac", "2",
		"-movflags", "frag_keyframe+empty_moov+default_base_moof",
		"-f", "mp4", "pipe:1")
	cmd := exec.CommandContext(r.Context(), ffmpegBin(), args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	if err := cmd.Start(); err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(200)
	fl, _ := w.(http.Flusher)
	buf := make([]byte, 64*1024)
	for {
		n, rerr := stdout.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				break
			}
			if fl != nil {
				fl.Flush()
			}
		}
		if rerr != nil {
			break
		}
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
}

const embyHLSSegmentSeconds = 2.0
const embyHLSFirstSegmentSeconds = 1.0

func hlsSegStart(idx int) float64 {
	if idx <= 0 {
		return 0
	}
	return embyHLSFirstSegmentSeconds + float64(idx-1)*embyHLSSegmentSeconds
}

func hlsSegIndex(sec float64) int {
	if sec <= embyHLSFirstSegmentSeconds {
		return 0
	}
	return 1 + int((sec-embyHLSFirstSegmentSeconds)/embyHLSSegmentSeconds)
}

func hlsSegCount(totalSec float64) int {
	if totalSec <= 0 || totalSec <= embyHLSFirstSegmentSeconds {
		return 1
	}
	return 1 + int(math.Ceil((totalSec-embyHLSFirstSegmentSeconds)/embyHLSSegmentSeconds))
}

func hlsSegDuration(idx int, totalSec float64) float64 {
	start := hlsSegStart(idx)
	dur := embyHLSSegmentSeconds
	if idx == 0 {
		dur = embyHLSFirstSegmentSeconds
	}
	if rem := totalSec - start; rem < dur {
		dur = rem
	}
	if dur < 0 {
		dur = 0
	}
	return dur
}

func (s *Server) embyHLSPlaylist(w http.ResponseWriter, r *http.Request, id string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	hp := s.embyResolveStreamFile(w, r, id)
	if hp == "" {
		return
	}
	fid := int64(0)
	if rows := s.catQueryMaps("select id from media_file where host_path=? limit 1", hp); len(rows) > 0 {
		fid = mapInt64Must(rows[0], "id")
	}
	pr := s.mediaProbeCached(fid, hp)
	if strings.HasSuffix(strings.ToLower(hp), ".strm") {
		pr = s.mediaProbeStrmCached(fid, hp)
	}
	totalSec := float64(pr.DurationMs) / 1000.0
	if totalSec <= 0 {
		writeJSON(w, 500, map[string]any{"error": "duration unavailable"})
		return
	}
	segCount := hlsSegCount(totalSec)
	startSec := 0.0
	q := r.URL.Query()
	for _, key := range []string{"StartTimeTicks", "StartPositionTicks"} {
		if v := strings.TrimSpace(q.Get(key)); v != "" {
			if ticks, err := strconv.ParseInt(v, 10, 64); err == nil && ticks > 0 {
				startSec = float64(ticks) / 1e7
				break
			}
		}
	}
	if startSec <= 0 {
		if v := strings.TrimSpace(q.Get("start")); v != "" {
			if sec, err := strconv.ParseFloat(v, 64); err == nil && sec > 0 {
				startSec = sec
			}
		}
	}
	if startSec >= totalSec {
		startSec = totalSec - 0.05
	}
	startIdx := 0
	if startSec > 0 {
		startIdx = hlsSegIndex(startSec)
		if startIdx >= segCount {
			startIdx = segCount - 1
		}
	}
	qs := url.Values{}
	if ms := strings.TrimSpace(r.URL.Query().Get("MediaSourceId")); ms != "" {
		qs.Set("MediaSourceId", ms)
	}
	if tok := embyTokenFromRequest(r); tok != "" {
		qs.Set("api_key", tok)
	}
	qenc := qs.Encode()
	var b strings.Builder
	b.WriteString(fmt.Sprintf("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:%d\n#EXT-X-MEDIA-SEQUENCE:0\n#EXT-X-PLAYLIST-TYPE:VOD\n", int(math.Ceil(embyHLSSegmentSeconds))))
	if startSec > 0 {
		b.WriteString(fmt.Sprintf("#EXT-X-START:TIME-OFFSET=%.3f\n", startSec))
	}
	for i := 0; i < segCount; i++ {
		segDur := hlsSegDuration(i, totalSec)
		b.WriteString(fmt.Sprintf("#EXTINF:%.3f,\n", segDur))
		seg := "seg_" + strconv.Itoa(i) + ".ts"
		if qenc != "" {
			seg += "?" + qenc
		}
		b.WriteString(seg + "\n")
	}
	b.WriteString("#EXT-X-ENDLIST\n")
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(200)
	_, _ = w.Write([]byte(b.String()))
	if startIdx >= 0 {
		s.hlsPrestart(hp, startIdx)
	}
}

const hlsSessionIdle = 2 * time.Minute

type hlsSession struct {
	dir      string
	startIdx int
	lastIdx  int
	cmd      *exec.Cmd
	done     chan struct{}
	lastUsed time.Time
}

func (s *Server) hlsStopLocked(sess *hlsSession) {
	if sess == nil {
		return
	}
	if sess.cmd != nil && sess.cmd.Process != nil {
		_ = sess.cmd.Process.Kill()
	}
	// Keep the old directory briefly: another request may already be serving
	// a completed segment from it while a seek restarts the session.
	dir := sess.dir
	if dir != "" {
		time.AfterFunc(30*time.Second, func() { _ = os.RemoveAll(dir) })
	}
}

func (s *Server) hlsCleanupLocked(now time.Time) {
	for k, sess := range s.hlsSessions {
		if now.Sub(sess.lastUsed) > 10*time.Minute {
			s.hlsStopLocked(sess)
			delete(s.hlsSessions, k)
		}
	}
}

func (s *Server) hlsReap(hp string, sess *hlsSession) {
	s.hlsMu.Lock()
	if s.hlsSessions[hp] != sess {
		s.hlsMu.Unlock()
		return
	}
	if time.Since(sess.lastUsed) < hlsSessionIdle {
		s.hlsMu.Unlock()
		time.AfterFunc(hlsSessionIdle/2, func() { s.hlsReap(hp, sess) })
		return
	}
	s.hlsStopLocked(sess)
	delete(s.hlsSessions, hp)
	s.hlsMu.Unlock()
}

func hlsSegmentReady(dir string, idx int) bool {
	name := fmt.Sprintf("seg_%d.ts", idx)
	b, err := os.ReadFile(filepath.Join(dir, "index.m3u8"))
	if err != nil {
		return false
	}
	found := false
	for _, line := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(line) == name {
			found = true
			break
		}
	}
	if !found {
		return false
	}
	fi, err := os.Stat(filepath.Join(dir, name))
	return err == nil && fi.Size() > 0
}

func (s *Server) hlsGetSession(hp, input string, isURL bool, idx int) *hlsSession {
	s.hlsMu.Lock()
	defer s.hlsMu.Unlock()
	if s.hlsSessions == nil {
		s.hlsSessions = map[string]*hlsSession{}
	}
	now := time.Now()
	s.hlsCleanupLocked(now)
	if sess := s.hlsSessions[hp]; sess != nil {
		ready := hlsSegmentReady(sess.dir, idx)
		restart := idx < sess.startIdx
		if !restart && !ready && idx > sess.lastIdx+2 {
			restart = true
		}
		if !restart {
			select {
			case <-sess.done:
				if !ready {
					restart = true
				}
			default:
			}
		}
		if restart {
			s.hlsStopLocked(sess)
			delete(s.hlsSessions, hp)
		} else {
			sess.lastUsed = now
			if idx > sess.lastIdx {
				sess.lastIdx = idx
			}
			return sess
		}
	}
	dir, err := os.MkdirTemp("", "mma-hls-*")
	if err != nil {
		return nil
	}
	start := hlsSegStart(idx)
	if isURL && strings.Contains(input, "/api/strm302/") {
		if loc := s.strm302LocationCached(input, false, 20*time.Second); loc != "" {
			input = loc
		}
	}
	args := []string{"-hide_banner", "-loglevel", "error", "-ss", fmt.Sprintf("%.3f", start)}
	if isURL {
		args = append(args, "-user_agent", cdnUA, "-reconnect", "1", "-reconnect_streamed", "1", "-reconnect_delay_max", "2")
	}
	hlsTime := embyHLSSegmentSeconds
	keyExpr := fmt.Sprintf("expr:gte(t,n_forced*%g)", embyHLSSegmentSeconds)
	if idx == 0 {
		// First segment is 1s, then 2s segments: keyframes at 1,3,5,...
		hlsTime = embyHLSFirstSegmentSeconds
		keyExpr = fmt.Sprintf("expr:gte(t,%g+%g*n_forced)", embyHLSFirstSegmentSeconds, embyHLSSegmentSeconds)
	}
	args = append(args, "-i", input,
		"-map", "0:v:0", "-map", "0:a:0?",
		"-c:v", "libx264", "-preset", "ultrafast", "-crf", "26", "-pix_fmt", "yuv420p",
		"-g", "50",
		"-force_key_frames", keyExpr,
		"-vf", "setpts=PTS-STARTPTS,scale='min(1920,iw)':-2",
		"-af", "asetpts=PTS-STARTPTS",
		"-c:a", "aac", "-b:a", "128k", "-ar", "48000", "-ac", "2",
		"-output_ts_offset", fmt.Sprintf("%.3f", start),
		"-muxdelay", "0", "-muxpreload", "0",
		"-f", "hls", "-hls_time", strconv.FormatFloat(hlsTime, 'f', -1, 64), "-hls_list_size", "0",
		"-hls_segment_filename", filepath.Join(dir, "seg_%d.ts"),
		"-start_number", strconv.Itoa(idx),
		"-hls_flags", "temp_file",
		filepath.Join(dir, "index.m3u8"))
	release, slotOK := s.acquireFFmpegSlot()
	if !slotOK {
		_ = os.RemoveAll(dir)
		return nil
	}
	cmd := exec.Command(ffmpegBin(), args...)
	if err := cmd.Start(); err != nil {
		release()
		_ = os.RemoveAll(dir)
		return nil
	}
	sess := &hlsSession{dir: dir, startIdx: idx, lastIdx: idx, cmd: cmd, done: make(chan struct{}), lastUsed: now}
	go func() {
		_ = cmd.Wait()
		release()
		close(sess.done)
	}()
	s.hlsSessions[hp] = sess
	time.AfterFunc(hlsSessionIdle, func() { s.hlsReap(hp, sess) })
	return sess
}

func (s *Server) hlsPrestart(hp string, idx int) {
	if hp == "" || idx < 0 {
		return
	}
	input := hp
	isURL := false
	if strings.HasSuffix(strings.ToLower(hp), ".strm") {
		u := readStrm(hp)
		if u == "" {
			return
		}
		input = u
		isURL = true
	}
	go func() { _ = s.hlsGetSession(hp, input, isURL, idx) }()
}

func (s *Server) embyHLSSegment(w http.ResponseWriter, r *http.Request, id, sub string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	hp := s.embyResolveStreamFile(w, r, id)
	if hp == "" {
		return
	}
	base := strings.TrimSuffix(sub, ".ts")
	if !strings.HasPrefix(base, "seg_") {
		writeJSON(w, 404, map[string]any{"error": "bad segment"})
		return
	}
	idx, err := strconv.Atoi(strings.TrimPrefix(base, "seg_"))
	if err != nil || idx < 0 || idx > 1000000 {
		writeJSON(w, 400, map[string]any{"error": "bad segment index"})
		return
	}
	input := hp
	isURL := false
	if strings.HasSuffix(strings.ToLower(hp), ".strm") {
		u := readStrm(hp)
		if u == "" {
			writeJSON(w, 404, map[string]any{"error": "empty strm"})
			return
		}
		input = u
		isURL = true
	}
	sess := s.hlsGetSession(hp, input, isURL, idx)
	if sess == nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "segment session failed"})
		return
	}
	deadline := time.Now().Add(35 * time.Second)
	for !hlsSegmentReady(sess.dir, idx) {
		if time.Now().After(deadline) {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "segment timeout"})
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-sess.done:
			if !hlsSegmentReady(sess.dir, idx) {
				writeJSON(w, http.StatusBadGateway, map[string]any{"error": "segment transcode failed"})
				return
			}
		case <-time.After(200 * time.Millisecond):
		}
	}
	name := fmt.Sprintf("seg_%d.ts", idx)
	f, err := os.Open(filepath.Join(sess.dir, name))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "segment missing"})
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.Size() == 0 {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "segment empty"})
		return
	}
	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.FormatInt(fi.Size(), 10))
	w.WriteHeader(200)
	_, _ = io.Copy(w, f)
}

func (s *Server) embySessionProgress(w http.ResponseWriter, r *http.Request, ep string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	body, tooBig := readBody(r, 16384)
	if tooBig {
		writeJSON(w, 413, map[string]any{"error": "too large"})
		return
	}
	m, ok := parseJSONBody(body)
	if !ok {
		writeJSON(w, 400, map[string]any{"error": "bad request"})
		return
	}
	get := func(keys ...string) any {
		for _, k := range keys {
			if v, ok := m[k]; ok && v != nil {
				return v
			}
		}
		return nil
	}
	itemID := strings.TrimSpace(fmt.Sprint(catFirst(fmt.Sprint(get("ItemId", "itemId")), "")))
	if itemID == "<nil>" {
		itemID = ""
	}
	ticks := int64(0)
	switch v := get("PositionTicks", "positionTicks").(type) {
	case float64:
		ticks = int64(v)
	case int64:
		ticks = v
	case string:
		ticks, _ = strconv.ParseInt(v, 10, 64)
	}
	ms := strings.TrimSpace(fmt.Sprint(get("MediaSourceId", "mediaSourceId")))
	if ms == "<nil>" {
		ms = ""
	}
	pub, ver := "", ""
	if strings.HasPrefix(itemID, "ep_") {
		p, fid, ok := embyParseEpisodeID(itemID)
		if !ok || p == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if s.denyItemAccess(w, r, p, true) {
			return
		}
		all, _ := s.embyEpisodeFilesForID(r, p, fid)
		if len(all) == 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		target := all[0]
		if ms != "" {
			if want, _ := strconv.ParseInt(ms, 10, 64); want > 0 {
				for _, ef := range all {
					if mapInt64Must(ef.file, "id") == want {
						target = ef
						break
					}
				}
			}
		}
		if !s.itemAccessAllowed(r, mapStr(target.item, "public_id"), true) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		pub = mapStr(target.item, "public_id")
		ver = filepath.Base(mapStr(target.file, "host_path"))
	} else if strings.HasPrefix(itemID, "mv_") {
		pub = strings.TrimPrefix(itemID, "mv_")
		if !s.itemAccessAllowed(r, pub, true) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		row := s.embyRowByPublic(pub)
		if row == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var host string
		if ms != "" {
			if fid, _ := strconv.ParseInt(ms, 10, 64); fid > 0 {
				if rows := s.catQueryMaps("select host_path from media_file where id=? and item_id=? limit 1", fid, mapInt64Must(row, "id")); len(rows) > 0 {
					host = mapStr(rows[0], "host_path")
				}
			}
		}
		if host == "" {
			if rows := s.catQueryMaps("select host_path from media_file where item_id=? order by is_primary desc, id limit 1", mapInt64Must(row, "id")); len(rows) > 0 {
				host = mapStr(rows[0], "host_path")
			}
		}
		ver = filepath.Base(host)
	} else {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if pub == "" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	stopped := strings.HasSuffix(strings.ToLower(ep), "/stopped")
	// Track active client sessions so GET /emby/Sessions (Emby Web / cast /
	// dashboards) reflects what is playing. Sessions are keyed by device.
	s.embyTrackSession(r, itemID, pub, ms, ticks, stopped, m)
	s.catalogProgressSave(pub, ver, ticks, 0, stopped, s.reqUserKey(r))
	w.WriteHeader(http.StatusNoContent)
}

type embyClientSession struct {
	ID, UserID, UserName                        string
	DeviceID, DeviceName, Client, ClientVersion string
	ItemID, ItemName, ItemType, SeriesName      string
	IndexNumber, ParentIndexNumber              int
	PositionTicks                               int64
	IsPaused                                    bool
	PlaySessionID                               string
	UpdatedAt                                   time.Time
}

func (s *Server) embyTrackSession(r *http.Request, itemID, pub, ms string, ticks int64, stopped bool, body map[string]any) {
	// Emby Web passes client/device metadata as query params on POST
	// /Sessions/Playing* (not headers), so check both.
	hq := func(names ...string) string {
		for _, n := range names {
			if v := strings.TrimSpace(r.Header.Get(n)); v != "" {
				return v
			}
			if v := strings.TrimSpace(r.URL.Query().Get(n)); v != "" {
				return v
			}
		}
		return ""
	}
	devID := hq("X-Emby-Device-Id", "X-Emby-DeviceId")
	key := devID
	if key == "" {
		key = "default"
	}
	u := currentAuthUser(r)
	uid, uname := "default", ""
	if u != nil {
		uid, uname = u.ID, u.Username
	}
	s.embySessMu.Lock()
	defer s.embySessMu.Unlock()
	if s.embySess == nil {
		s.embySess = map[string]*embyClientSession{}
	}
	if stopped {
		delete(s.embySess, key)
		return
	}
	sess := s.embySess[key]
	if sess == nil {
		sess = &embyClientSession{ID: "mma-" + key, DeviceID: devID}
		s.embySess[key] = sess
	}
	sess.UserID, sess.UserName = uid, uname
	sess.DeviceName = catFirst(hq("X-Emby-Device-Name", "X-Emby-Device"), sess.DeviceName)
	sess.Client = catFirst(hq("X-Emby-Client"), sess.Client, "Emby")
	sess.ClientVersion = catFirst(hq("X-Emby-Client-Version"), sess.ClientVersion)
	if v, ok := body["PlaySessionId"].(string); ok && v != "" {
		sess.PlaySessionID = v
	}
	if v, ok := body["IsPaused"].(bool); ok {
		sess.IsPaused = v
	}
	sess.PositionTicks = ticks
	sess.UpdatedAt = time.Now()
	if itemID == itemIDPrev(sess) && sess.ItemName != "" {
		return
	}
	// Resolve item metadata for NowPlayingItem.
	if strings.HasPrefix(itemID, "ep_") {
		if _, fid, ok := embyParseEpisodeID(itemID); ok {
			if row := s.embyRowByPublic(pub); row != nil {
				sess.ItemID = itemID
				sess.ItemType = "Episode"
				sess.SeriesName = embySeriesNameOf(row)
				sess.ItemName = sess.SeriesName
				files := s.catQueryMaps("select * from media_file where id=? limit 1", fid)
				if len(files) > 0 {
					if name := catalogFileLabel(files[0], true); name != "" && name != "默认" {
						sess.ItemName = name
					}
					sess.IndexNumber = int(mapInt64Must(files[0], "episode_no"))
					sess.ParentIndexNumber = int(embyFileSeason(row, files[0]))
				}
			}
		}
	} else if strings.HasPrefix(itemID, "mv_") {
		if row := s.embyRowByPublic(pub); row != nil {
			sess.ItemID = itemID
			sess.ItemType = "Movie"
			sess.ItemName = mapStr(row, "title")
			sess.SeriesName = ""
			sess.IndexNumber, sess.ParentIndexNumber = 0, 0
		}
	}
}

func itemIDPrev(sess *embyClientSession) string {
	if sess == nil {
		return ""
	}
	return sess.ItemID
}

func (s *Server) embySessionsList(w http.ResponseWriter, r *http.Request) {
	active := 300
	if v := parseLimit(r.URL.Query().Get("ActiveWithinSeconds"), 0); v > 0 {
		active = v
	}
	u := currentAuthUser(r)
	isAdmin := u == nil || u.IsOwner || u.IsAdmin
	now := time.Now()
	out := []map[string]any{}
	s.embySessMu.Lock()
	for k, sess := range s.embySess {
		if now.Sub(sess.UpdatedAt) > time.Duration(active)*time.Second {
			delete(s.embySess, k)
			continue
		}
		if !isAdmin && u != nil && sess.UserID != u.ID {
			continue
		}
		np := map[string]any{
			"Id": sess.ItemID, "Name": sess.ItemName, "Type": sess.ItemType,
			"MediaType": "Video", "ServerId": s.embyCompatServerID(),
			"SeriesName": sess.SeriesName, "IndexNumber": sess.IndexNumber, "ParentIndexNumber": sess.ParentIndexNumber,
		}
		out = append(out, map[string]any{
			"Id": sess.ID, "UserId": sess.UserID, "UserName": sess.UserName,
			"DeviceId": sess.DeviceID, "DeviceName": sess.DeviceName, "Client": sess.Client,
			"ApplicationVersion": sess.ClientVersion, "LastActivityDate": embyDate(sess.UpdatedAt.Unix()),
			"PlayableMediaTypes": []string{"Video"}, "SupportedCommands": []string{"Play", "Pause", "Stop", "Seek"},
			"NowPlayingItem": np,
			"PlayState": map[string]any{
				"PositionTicks": sess.PositionTicks, "IsPaused": sess.IsPaused,
				"PlayMethod": "DirectPlay", "CanSeek": true, "PlaySessionId": sess.PlaySessionID,
			},
		})
	}
	s.embySessMu.Unlock()
	writeJSON(w, 200, out)
}

func (s *Server) embyLatest(w http.ResponseWriter, r *http.Request) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	limit := parseLimit(r.URL.Query().Get("Limit"), 20)
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	libName := ""
	if pid := strings.TrimSpace(r.URL.Query().Get("ParentId")); strings.HasPrefix(pid, "lib_") {
		libName = s.embyLibNameByPublicID(strings.TrimPrefix(pid, "lib_"))
	}
	// Ordered by date desc, so fetching a small multiple of Limit is enough to
	// cover duplicate series rows while avoiding a full-catalog scan per call.
	rows := s.embyQueryRowsN(r, libName, "", "", "i.date_created desc, i.id desc", limit*4+40)
	items := []map[string]any{}
	seen := map[string]bool{}
	for _, row := range rows {
		var dto map[string]any
		if mapInt64Must(row, "ec") > 0 {
			lib := mapStr(row, "lib")
			key := embySeriesKeyOf(row)
			sid := embySeriesID(lib, key)
			if seen[sid] {
				continue
			}
			seen[sid] = true
			rows := s.embySeriesRows(r, lib, key)
			if len(rows) == 0 {
				rows = []map[string]any{row}
			}
			dto = s.embySeriesDTO(embySeriesGroup{rows: rows}, r)
		} else {
			dto = s.embyMovieDTO(row, r)
		}
		items = append(items, dto)
		if len(items) >= limit {
			break
		}
	}
	writeJSON(w, 200, items)
}

func (s *Server) embyResume(w http.ResponseWriter, r *http.Request) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	limit := parseLimit(r.URL.Query().Get("Limit"), 20)
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	c := s.catUsable()
	items := []map[string]any{}
	seenID := map[string]bool{}
	if c == nil {
		writeJSON(w, 200, map[string]any{"Items": items, "TotalRecordCount": 0, "StartIndex": 0, "HasMore": false})
		return
	}
	userKey := s.reqUserKey(r)
	allowed := s.allowedLibraries(r)
	prog := s.userQueryMaps(`select item_id, media_file_id, position_ms from play_progress
		where user_key=? and position_ms>0 order by updated_at desc`, userKey)
	ids := make([]int64, 0, len(prog))
	for _, pr := range prog {
		ids = append(ids, mapInt64Must(pr, "item_id"))
	}
	rowsByID := s.catItemRowsByIDs(ids)
	for _, pr := range prog {
		if len(items) >= limit {
			break
		}
		it := rowsByID[mapInt64Must(pr, "item_id")]
		if it == nil || !libAllowed(allowed, mapStr(it, "lib")) {
			continue
		}
		row := s.embyRowByPublic(mapStr(it, "public_id"))
		if row == nil {
			continue
		}
		fid := mapInt64Must(pr, "media_file_id")
		files := s.catQueryMaps("select * from media_file where id=? limit 1", fid)
		if len(files) == 0 {
			continue
		}
		var dto map[string]any
		if mapInt64Must(files[0], "episode_no") > 0 {
			all := s.embyEpisodeFilesFor(r, row, files[0])
			if len(all) > 0 {
				dto = s.embyEpisodeDTOWithFiles(all[0].item, all[0].file, all, r)
			} else {
				dto = s.embyEpisodeDTO(row, files[0], r)
			}
		} else {
			dto = s.embyMovieDTO(row, r)
		}
		dto["UserData"] = map[string]any{"PlaybackPositionTicks": mapInt64Must(pr, "position_ms") * 10000, "Played": false}
		if id, _ := dto["Id"].(string); id != "" {
			if seenID[id] {
				continue
			}
			seenID[id] = true
		}
		items = append(items, dto)
	}
	writeJSON(w, 200, map[string]any{"Items": items, "TotalRecordCount": len(items), "StartIndex": 0, "HasMore": false})
}

func (s *Server) embyNextUp(w http.ResponseWriter, r *http.Request) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	limit := parseLimit(r.URL.Query().Get("Limit"), 20)
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	c := s.catUsable()
	items := []map[string]any{}
	if c == nil {
		writeJSON(w, 200, map[string]any{"Items": items, "TotalRecordCount": 0, "StartIndex": 0, "HasMore": false})
		return
	}
	userKey := s.reqUserKey(r)
	allowed := s.allowedLibraries(r)
	prog := s.userQueryMaps(`select item_id, media_file_id, position_ms from play_progress
		where user_key=? and position_ms>0 order by updated_at desc`, userKey)
	ids := make([]int64, 0, len(prog))
	for _, pr := range prog {
		ids = append(ids, mapInt64Must(pr, "item_id"))
	}
	rowsByID := s.catItemRowsByIDs(ids)
	seenSeries := map[string]bool{}
	matched := 0
	for _, pr := range prog {
		if len(items) >= limit || matched >= 100 {
			break
		}
		it := rowsByID[mapInt64Must(pr, "item_id")]
		if it == nil || !libAllowed(allowed, mapStr(it, "lib")) {
			continue
		}
		matched++
		row := s.embyRowByPublic(mapStr(it, "public_id"))
		if row == nil {
			continue
		}
		files := s.catQueryMaps("select * from media_file where id=? and item_id=? limit 1", mapInt64Must(pr, "media_file_id"), mapInt64Must(row, "id"))
		if len(files) == 0 || mapInt64Must(files[0], "episode_no") <= 0 {
			continue
		}
		lib := mapStr(row, "lib")
		key := embySeriesKeyOf(row)
		sk := lib + "\x00" + key
		if seenSeries[sk] {
			continue
		}
		seenSeries[sk] = true
		seriesRows := s.embySeriesRows(r, lib, key)
		eps := s.embyEpisodesForRows(r, seriesRows)
		season := embyFileSeason(row, files[0])
		epNo := int(mapInt64Must(files[0], "episode_no"))
		cur := -1
		for i, ep := range eps {
			sn, _ := ep["ParentIndexNumber"].(int)
			en, _ := ep["IndexNumber"].(int)
			if sn == season && en == epNo {
				cur = i
				break
			}
		}
		if cur < 0 {
			continue
		}
		for i := cur + 1; i < len(eps); i++ {
			ud, _ := eps[i]["UserData"].(map[string]any)
			if played, _ := ud["Played"].(bool); played {
				continue
			}
			items = append(items, eps[i])
			break
		}
	}
	writeJSON(w, 200, map[string]any{"Items": items, "TotalRecordCount": len(items), "StartIndex": 0, "HasMore": false})
}

func embyResolveActionItem(id string) (pub string, fid int64, ok bool) {
	switch {
	case strings.HasPrefix(id, "ep_"):
		pub, fid, ok = embyParseEpisodeID(id)
		return pub, fid, ok && pub != ""
	case strings.HasPrefix(id, "mv_"):
		pub = strings.TrimPrefix(id, "mv_")
		return pub, 0, pub != ""
	default:
		return id, 0, id != ""
	}
}

func (s *Server) embyUserItemAction(w http.ResponseWriter, r *http.Request, id, act string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	if r.Method != http.MethodPost && r.Method != http.MethodDelete {
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	userKey := s.reqUserKey(r)
	if strings.HasPrefix(id, "ep_") {
		pub, fid, ok := embyParseEpisodeID(id)
		if !ok {
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return
		}
		if s.denyItemAccess(w, r, pub, false) {
			return
		}
		all, _ := s.embyEpisodeFilesForID(r, pub, fid)
		if len(all) == 0 {
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return
		}
		seen := map[string]bool{}
		for _, ef := range all {
			epub := mapStr(ef.item, "public_id")
			efid := mapInt64Must(ef.file, "id")
			key := epub + ":" + strconv.FormatInt(efid, 10)
			if seen[key] {
				continue
			}
			seen[key] = true
			if !s.itemAccessAllowed(r, epub, false) {
				continue
			}
			s.catalogAction(epub, act, efid, userKey)
		}
		writeJSON(w, 200, map[string]any{"ok": true, "action": act, "id": id})
		return
	}
	pub, fid, ok := embyResolveActionItem(id)
	if !ok {
		writeJSON(w, 404, map[string]any{"error": "not found"})
		return
	}
	if s.denyItemAccess(w, r, pub, false) {
		return
	}
	if !s.catalogAction(pub, act, fid, userKey) {
		writeJSON(w, 404, map[string]any{"error": "not found"})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "action": act, "id": id})
}

func (s *Server) embyFavoriteItems(w http.ResponseWriter, r *http.Request) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	c := s.catUsable()
	items := []map[string]any{}
	if c == nil {
		writeJSON(w, 200, map[string]any{"Items": items, "TotalRecordCount": 0, "StartIndex": 0, "HasMore": false})
		return
	}
	allowed := s.allowedLibraries(r)
	favs := s.userQueryMaps(`select item_id from item_user where user_key=? and favorite=1 order by updated_at desc`, s.reqUserKey(r))
	ids := make([]int64, 0, len(favs))
	for _, fr := range favs {
		ids = append(ids, mapInt64Must(fr, "item_id"))
	}
	rowsByID := s.catItemRowsByIDs(ids)
	for _, fr := range favs {
		it := rowsByID[mapInt64Must(fr, "item_id")]
		if it == nil || !libAllowed(allowed, mapStr(it, "lib")) {
			continue
		}
		row := s.embyRowByPublic(mapStr(it, "public_id"))
		if row == nil {
			continue
		}
		if mapInt64Must(row, "ec") > 0 {
			items = append(items, s.embySeriesDTO(embySeriesGroup{rows: []map[string]any{row}}, r))
		} else {
			items = append(items, s.embyMovieDTO(row, r))
		}
	}
	writeJSON(w, 200, map[string]any{"Items": items, "TotalRecordCount": len(items), "StartIndex": 0, "HasMore": false})
}
