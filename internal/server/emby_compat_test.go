package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mma/internal/store"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func embyTestReq(t *testing.T, method, url, token string, body any, headers map[string]string) (int, map[string]any, http.Header, []byte) {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, url, rd)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("X-Emby-Token", token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(buf.Bytes(), &out)
	return resp.StatusCode, out, resp.Header, buf.Bytes()
}

func TestEmbyCompatAuthBrowseAndPlay(t *testing.T) {
	srv := newRBACTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Public endpoints need no token.
	if code, _, _, _ := embyTestReq(t, "GET", ts.URL+"/emby", "", nil, nil); code != 200 {
		t.Fatalf("emby root = %d", code)
	}
	if code, _, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/System/Info/Public", "", nil, nil); code != 200 {
		t.Fatalf("System/Info/Public = %d", code)
	}
	if code, _, _, body := embyTestReq(t, "GET", ts.URL+"/emby/System/Ping", "", nil, nil); code != 200 || string(body) != "Emby Server" {
		t.Fatalf("System/Ping = %d %q", code, body)
	}
	if code, out, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Users/Public", "", nil, nil); code != 200 {
		t.Fatalf("Users/Public = %d %v", code, out)
	}

	// Login uses MMA credentials and returns an Emby AccessToken.
	code, login, _, _ := embyTestReq(t, "POST", ts.URL+"/emby/Users/AuthenticateByName", "", map[string]any{
		"Username": "admin", "Pw": "secret-pass",
	}, map[string]string{"X-Emby-Device-Id": "test-device", "X-Emby-Client": "go-test"})
	if code != 200 {
		t.Fatalf("AuthenticateByName = %d %v", code, login)
	}
	tok, _ := login["AccessToken"].(string)
	user, _ := login["User"].(map[string]any)
	uid, _ := user["Id"].(string)
	if tok == "" || uid == "" {
		t.Fatalf("login missing token/user: %#v", login)
	}

	// Unauthenticated protected endpoint must be rejected.
	if code, _, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Users/"+uid+"/Views", "", nil, nil); code != 401 {
		t.Fatalf("Views without token = %d, want 401", code)
	}
	code, views, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Users/"+uid+"/Views", tok, nil, nil)
	if code != 200 {
		t.Fatalf("Views = %d %v", code, views)
	}
	viewItems, _ := views["Items"].([]any)
	if len(viewItems) != 2 {
		t.Fatalf("Views items = %d, want 2", len(viewItems))
	}

	// Library top-level list returns Series entries.
	code, list, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Users/"+uid+"/Items?Limit=50", tok, nil, nil)
	if code != 200 {
		t.Fatalf("Items = %d %v", code, list)
	}
	items, _ := list["Items"].([]any)
	if len(items) != 2 {
		t.Fatalf("Items = %d, want 2: %#v", len(items), list)
	}
	first, _ := items[0].(map[string]any)
	seriesID, _ := first["Id"].(string)
	if seriesID == "" || first["Type"] != "Series" {
		t.Fatalf("first item = %#v", first)
	}

	// Series -> Seasons -> Episodes.
	code, seasons, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Shows/"+seriesID+"/Seasons", tok, nil, nil)
	if code != 200 {
		t.Fatalf("Seasons = %d %v", code, seasons)
	}
	seasonItems, _ := seasons["Items"].([]any)
	if len(seasonItems) != 1 {
		t.Fatalf("Seasons = %d, want 1", len(seasonItems))
	}
	code, eps, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Shows/"+seriesID+"/Episodes", tok, nil, nil)
	if code != 200 {
		t.Fatalf("Episodes = %d %v", code, eps)
	}
	epItems, _ := eps["Items"].([]any)
	if len(epItems) != 1 {
		t.Fatalf("Episodes = %d, want 1", len(epItems))
	}
	ep, _ := epItems[0].(map[string]any)
	epID, _ := ep["Id"].(string)
	if epID == "" || ep["Type"] != "Episode" {
		t.Fatalf("episode = %#v", ep)
	}

	// Detail and PlaybackInfo.
	if code, detail, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Items/"+epID, tok, nil, nil); code != 200 || detail["Type"] != "Episode" {
		t.Fatalf("Episode detail = %d %v", code, detail)
	}
	code, pi, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Items/"+epID+"/PlaybackInfo", tok, nil, nil)
	if code != 200 {
		t.Fatalf("PlaybackInfo = %d %v", code, pi)
	}
	sources, _ := pi["MediaSources"].([]any)
	if len(sources) != 1 {
		t.Fatalf("MediaSources = %d, want 1", len(sources))
	}
	src, _ := sources[0].(map[string]any)
	if src["SupportsDirectPlay"] != true || src["SupportsTranscoding"] != false {
		t.Fatalf("MediaSource = %#v", src)
	}

	// With a DeviceProfile that cannot decode HEVC, PlaybackInfo must offer a
	// transcoded source instead of direct play.
	var fileID int64
	var hostPath string
	if err := srv.cat.db.QueryRow("select id,host_path from media_file where host_path like '%剧A%S01E01.mp4' limit 1").Scan(&fileID, &hostPath); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(hostPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.cat.db.Exec(`insert into media_probe(media_file_id,width,height,duration_ms,bitrate,video_codec,audio_codec,codec_tag,container,probed_mtime,probed_at,error)
		values(?,?,?,?,?,?,?,?,?,?,?,?) on conflict(media_file_id) do update set video_codec=excluded.video_codec,audio_codec=excluded.audio_codec,container=excluded.container,duration_ms=excluded.duration_ms,error=excluded.error,probed_mtime=excluded.probed_mtime`,
		fileID, 3840, 2160, 1000, 1000, "hevc", "aac", "", "mp4", st.ModTime().Unix(), time.Now().Unix(), ""); err != nil {
		t.Fatal(err)
	}
	code, pi2, _, _ := embyTestReq(t, "POST", ts.URL+"/emby/Items/"+epID+"/PlaybackInfo?StartTimeTicks=160750000", tok, map[string]any{
		"DeviceProfile": map[string]any{
			"DirectPlayProfiles": []any{
				map[string]any{"Container": "mp4,m4v", "Type": "Video", "VideoCodec": "h264,av1,vp8,vp9", "AudioCodec": "mp3,aac,opus,flac,vorbis"},
			},
		},
	}, nil)
	if code != 200 {
		t.Fatalf("PlaybackInfo(profile) = %d %v", code, pi2)
	}
	sources2, _ := pi2["MediaSources"].([]any)
	if len(sources2) != 1 {
		t.Fatalf("MediaSources(profile) = %d, want 1", len(sources2))
	}
	src2, _ := sources2[0].(map[string]any)
	if src2["SupportsDirectPlay"] != false || src2["SupportsTranscoding"] != true || src2["TranscodingSubProtocol"] != "hls" {
		t.Fatalf("MediaSource(profile) = %#v", src2)
	}
	if tu, _ := src2["TranscodingUrl"].(string); !strings.Contains(tu, "/master.m3u8") || !strings.Contains(tu, "MediaSourceId=") {
		t.Fatalf("TranscodingUrl = %q", tu)
	} else if !strings.HasPrefix(tu, "/Videos/") {
		t.Fatalf("TranscodingUrl = %q", tu)
	} else if !strings.Contains(tu, "StartTimeTicks=160750000") {
		t.Fatalf("TranscodingUrl missing StartTimeTicks: %q", tu)
	} else if code, _, _, body := embyTestReq(t, "GET", ts.URL+"/emby"+tu, tok, nil, nil); code != 200 || !strings.Contains(string(body), "#EXT-X-START:TIME-OFFSET=") {
		t.Fatalf("HLS playlist = %d %q", code, string(body))
	}

	// Range stream through the Emby path.
	req, _ := http.NewRequest("GET", ts.URL+"/emby/Videos/"+epID+"/stream?Static=true", nil)
	req.Header.Set("X-Emby-Token", tok)
	req.Header.Set("Range", "bytes=0-0")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	buf := new(bytes.Buffer)
	_, _ = buf.ReadFrom(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || buf.Len() != 1 {
		t.Fatalf("stream = %d len=%d body=%q", resp.StatusCode, buf.Len(), buf.String())
	}

	// Progress reporting writes play_progress for the Emby user.
	code, _, _, _ = embyTestReq(t, "POST", ts.URL+"/emby/Sessions/Playing", tok, map[string]any{
		"ItemId": epID, "PositionTicks": int64(5_000_000), "MediaSourceId": src["Id"],
	}, nil)
	if code != http.StatusNoContent {
		t.Fatalf("Sessions/Playing = %d", code)
	}
	var posItemID, posFileID int64
	_ = srv.cat.db.QueryRow("select id from item where title='剧A' limit 1").Scan(&posItemID)
	_ = srv.cat.db.QueryRow("select id from media_file where host_path like '%剧A%S01E01.mp4' limit 1").Scan(&posFileID)
	var pos int64
	_ = srv.userDB().QueryRow(`select coalesce(position_ms,0) from play_progress where item_id=? and media_file_id=? and user_key=?`, posItemID, posFileID, uid).Scan(&pos)
	if pos != 500 {
		t.Fatalf("play_progress position_ms = %d, want 500", pos)
	}
	code, _, _, _ = embyTestReq(t, "POST", ts.URL+"/emby/Sessions/Playing/Stopped", tok, map[string]any{"ItemId": epID}, nil)
	if code != http.StatusNoContent {
		t.Fatalf("Sessions/Playing/Stopped = %d", code)
	}
}

func TestEmbySystemInfoRequiresAuth(t *testing.T) {
	srv := newRBACTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	if code, _, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/System/Info/Public", "", nil, nil); code != 200 {
		t.Fatalf("public System/Info/Public = %d", code)
	}
	if code, _, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/System/Info", "", nil, nil); code != http.StatusUnauthorized {
		t.Fatalf("no-token System/Info = %d, want 401", code)
	}
	code, login, _, _ := embyTestReq(t, "POST", ts.URL+"/emby/Users/AuthenticateByName", "", map[string]any{
		"Username": "admin", "Pw": "secret-pass",
	}, nil)
	if code != 200 {
		t.Fatalf("login = %d %v", code, login)
	}
	tok := login["AccessToken"].(string)
	if code, _, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/System/Info", tok, nil, nil); code != 200 {
		t.Fatalf("token System/Info = %d, want 200", code)
	}
}

func TestEmbyImageRequiresAuthOrCookie(t *testing.T) {
	srv := newRBACTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	code, login, hdr, _ := embyTestReq(t, "POST", ts.URL+"/emby/Users/AuthenticateByName", "", map[string]any{
		"Username": "admin", "Pw": "secret-pass",
	}, nil)
	if code != 200 {
		t.Fatalf("login = %d %v", code, login)
	}
	tok := login["AccessToken"].(string)
	uid := login["User"].(map[string]any)["Id"].(string)
	cookieVal := ""
	for _, sc := range hdr.Values("Set-Cookie") {
		if strings.HasPrefix(sc, embyCookieName+"=") {
			cookieVal = strings.SplitN(strings.TrimPrefix(sc, embyCookieName+"="), ";", 2)[0]
		}
	}
	if cookieVal == "" {
		t.Fatalf("login did not set %s cookie: %v", embyCookieName, hdr.Values("Set-Cookie"))
	}

	_, list, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Users/"+uid+"/Items?Limit=50", tok, nil, nil)
	itemID := list["Items"].([]any)[0].(map[string]any)["Id"].(string)
	imgURL := ts.URL + "/emby/Items/" + itemID + "/Images/Primary"

	if code, _, _, _ := embyTestReq(t, "GET", imgURL, "", nil, nil); code != http.StatusUnauthorized {
		t.Fatalf("no-token image = %d, want 401", code)
	}
	if code, _, _, _ := embyTestReq(t, "GET", imgURL, tok, nil, nil); code == http.StatusUnauthorized || code == http.StatusForbidden {
		t.Fatalf("token image = %d, want auth pass", code)
	}
	if code, _, _, _ := embyTestReq(t, "GET", imgURL, "", nil, map[string]string{"Cookie": embyCookieName + "=" + cookieVal}); code == http.StatusUnauthorized || code == http.StatusForbidden {
		t.Fatalf("cookie image = %d, want auth pass", code)
	}
}

func TestEmbyCompatImageAndFormLogin(t *testing.T) {
	srv, _ := setupCatalogTestServer(t, false)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Auth is disabled in this fixture; browse and image should work without a token.
	code, page := getJSON(t, srv, "/api/catalog/items?lib="+store.PyQuote("测试库", ""))
	if code != 200 {
		t.Fatalf("catalog items = %d", code)
	}
	items := page["items"].([]any)
	pub := ""
	for _, x := range items {
		it := x.(map[string]any)
		if it["has_poster"] == true {
			pub = it["id"].(string)
			break
		}
	}
	if pub == "" {
		t.Fatal("no item with poster in test fixture")
	}
	if code, _, hdr, _ := embyTestReq(t, "GET", ts.URL+"/emby/Items/mv_"+pub+"/Images/Primary", "", nil, nil); code != 200 || len(hdr.Get("Content-Type")) == 0 {
		t.Fatalf("Primary image = %d %v", code, hdr)
	}
	// Form-encoded login path (Emby for iOS style) should not crash and should reject empty creds.
	req, _ := http.NewRequest("POST", ts.URL+"/emby/Users/AuthenticateByName", bytes.NewBufferString("Username=nobody&Pw=bad"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("form login bad creds = %d, want 401", resp.StatusCode)
	}
}

func TestEmbyCompatUserActionsAndCapabilities(t *testing.T) {
	srv := newRBACTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	if code, _, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/System/Configuration/Public", "", nil, nil); code != 200 {
		t.Fatalf("System/Configuration/Public = %d", code)
	}
	code, login, _, _ := embyTestReq(t, "POST", ts.URL+"/emby/Users/AuthenticateByName", "", map[string]any{
		"Username": "admin", "Pw": "secret-pass",
	}, nil)
	if code != 200 {
		t.Fatalf("login = %d %v", code, login)
	}
	tok := login["AccessToken"].(string)
	uid := login["User"].(map[string]any)["Id"].(string)

	_, list, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Users/"+uid+"/Items?Limit=50", tok, nil, nil)
	seriesID := list["Items"].([]any)[0].(map[string]any)["Id"].(string)
	_, eps, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Shows/"+seriesID+"/Episodes", tok, nil, nil)
	epID := eps["Items"].([]any)[0].(map[string]any)["Id"].(string)
	pub, fid, ok := embyParseEpisodeID(epID)
	if !ok {
		t.Fatalf("bad episode id %q", epID)
	}
	var itemIDForState int64
	_ = srv.cat.db.QueryRow(`select id from item where public_id=?`, pub).Scan(&itemIDForState)
	state := func() (int, int) {
		var played, fav int
		_ = srv.userDB().QueryRow(`select coalesce(played,0), coalesce(favorite,0) from media_user where item_id=? and media_file_id=? and user_key=?`, itemIDForState, fid, uid).Scan(&played, &fav)
		return played, fav
	}

	if code, _, _, _ := embyTestReq(t, "POST", ts.URL+"/emby/Users/"+uid+"/PlayedItems/"+epID, tok, nil, nil); code != 200 {
		t.Fatalf("mark played = %d", code)
	}
	if played, _ := state(); played != 1 {
		t.Fatalf("played = %d, want 1", played)
	}
	if code, _, _, _ := embyTestReq(t, "DELETE", ts.URL+"/emby/Users/"+uid+"/PlayedItems/"+epID, tok, nil, nil); code != 200 {
		t.Fatalf("mark unplayed = %d", code)
	}
	if played, _ := state(); played != 0 {
		t.Fatalf("played = %d, want 0", played)
	}
	if code, _, _, _ := embyTestReq(t, "POST", ts.URL+"/emby/Users/"+uid+"/FavoriteItems/"+epID, tok, nil, nil); code != 200 {
		t.Fatalf("favorite = %d", code)
	}
	if _, fav := state(); fav != 1 {
		t.Fatalf("favorite = %d, want 1", fav)
	}
	if code, _, _, _ := embyTestReq(t, "DELETE", ts.URL+"/emby/Users/"+uid+"/FavoriteItems/"+epID, tok, nil, nil); code != 200 {
		t.Fatalf("unfavorite = %d", code)
	}
	if _, fav := state(); fav != 0 {
		t.Fatalf("favorite = %d, want 0", fav)
	}
	if code, _, _, _ := embyTestReq(t, "POST", ts.URL+"/emby/Sessions/Capabilities/Full", tok, map[string]any{}, nil); code != 204 {
		t.Fatalf("Sessions/Capabilities/Full = %d", code)
	}
	if code, _, _, _ := embyTestReq(t, "POST", ts.URL+"/emby/Items/"+epID+"/Refresh", tok, nil, nil); code != 204 {
		t.Fatalf("Items/Refresh = %d", code)
	}
}

func TestEmbyCompatMultiVersionAndNextUp(t *testing.T) {
	srv := newRBACTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	var itemID, libID int64
	var root, relDir, title, sortTitle, seriesKey string
	var season int
	if err := srv.cat.db.QueryRow(`select id,library_id,rel_dir,title,sort_title,series_key,season_no from item where title='剧A' limit 1`).Scan(&itemID, &libID, &relDir, &title, &sortTitle, &seriesKey, &season); err != nil {
		t.Fatal(err)
	}
	if err := srv.cat.db.QueryRow(`select root_path from library where id=?`, libID).Scan(&root); err != nil {
		t.Fatal(err)
	}
	// Add a second version folder for 剧A/S01E01.
	ver2Pub := "ver2publicid000000000000000000000000000000"
	res, err := srv.cat.db.Exec(`insert into item(public_id,library_id,rel_dir,title,sort_title,series_key,season_no,has_poster,poster_ver,deleted_at) values(?,?,?,?,?,?,?,0,1,0)`, ver2Pub, libID, relDir+" 高码率", title, sortTitle, seriesKey, season)
	if err != nil {
		t.Fatal(err)
	}
	ver2Item, _ := res.LastInsertId()
	e1Ver2Path := filepath.Join(root, "剧A", "高码率", "S01E01.mp4")
	writeTestFile(t, e1Ver2Path, "a1v2")
	if _, err := srv.cat.db.Exec(`insert into media_file(item_id,rel_path,host_path,kind,size,is_primary,season_no,episode_no) values(?,?,?,'video',4,1,1,1)`, ver2Item, "剧A/高码率/S01E01.mp4", e1Ver2Path); err != nil {
		t.Fatal(err)
	}
	var ver2File int64
	_ = srv.cat.db.QueryRow(`select id from media_file where item_id=? and episode_no=1`, ver2Item).Scan(&ver2File)
	// Add S01E02 to the primary item.
	e2Path := filepath.Join(root, "剧A", "S01E02.mp4")
	writeTestFile(t, e2Path, "a2")
	if _, err := srv.cat.db.Exec(`insert into media_file(item_id,rel_path,host_path,kind,size,is_primary,season_no,episode_no) values(?,?,?,'video',2,1,1,2)`, itemID, "剧A/S01E02.mp4", e2Path); err != nil {
		t.Fatal(err)
	}

	code, login, _, _ := embyTestReq(t, "POST", ts.URL+"/emby/Users/AuthenticateByName", "", map[string]any{"Username": "admin", "Pw": "secret-pass"}, nil)
	if code != 200 {
		t.Fatalf("login = %d %v", code, login)
	}
	tok := login["AccessToken"].(string)
	uid := login["User"].(map[string]any)["Id"].(string)
	_, list, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Users/"+uid+"/Items?Limit=50", tok, nil, nil)
	var seriesID string
	for _, raw := range list["Items"].([]any) {
		it := raw.(map[string]any)
		if it["Name"] == "剧A" {
			seriesID = it["Id"].(string)
			break
		}
	}
	if seriesID == "" {
		t.Fatalf("series 剧A not found: %#v", list)
	}
	_, eps, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Shows/"+seriesID+"/Episodes", tok, nil, nil)
	epItems := eps["Items"].([]any)
	if len(epItems) != 2 {
		t.Fatalf("merged episodes = %d, want 2: %#v", len(epItems), epItems)
	}
	e1 := epItems[0].(map[string]any)
	if e1["IndexNumber"].(float64) != 1 || e1["MediaSourceCount"].(float64) != 2 {
		t.Fatalf("episode1 = %#v", e1)
	}
	epID := e1["Id"].(string)
	_, pi, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Items/"+epID+"/PlaybackInfo", tok, nil, nil)
	if sources := pi["MediaSources"].([]any); len(sources) != 2 {
		t.Fatalf("MediaSources = %d, want 2", len(sources))
	}
	_, detail, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Items/"+epID, tok, nil, nil)
	if sources := detail["MediaSources"].([]any); len(sources) != 2 {
		t.Fatalf("detail MediaSources = %d, want 2", len(sources))
	}

	// Mark played should update both versions.
	if code, _, _, _ := embyTestReq(t, "POST", ts.URL+"/emby/Users/"+uid+"/PlayedItems/"+epID, tok, nil, nil); code != 200 {
		t.Fatalf("mark played = %d", code)
	}
	var playedCount int
	for _, r := range srv.cat.queryMaps(`select i.id as item_id, mf.id as file_id from item i join media_file mf on mf.item_id=i.id where i.series_key=? and mf.episode_no=1`, seriesKey) {
		var n int
		_ = srv.userDB().QueryRow(`select count(*) from media_user where item_id=? and media_file_id=? and played=1 and user_key=?`,
			mapInt64Must(r, "item_id"), mapInt64Must(r, "file_id"), uid).Scan(&n)
		playedCount += n
	}
	if playedCount != 2 {
		t.Fatalf("played rows = %d, want 2", playedCount)
	}
	if code, _, _, _ := embyTestReq(t, "DELETE", ts.URL+"/emby/Users/"+uid+"/PlayedItems/"+epID, tok, nil, nil); code != 200 {
		t.Fatalf("mark unplayed = %d", code)
	}

	// Progress on the second version drives NextUp to episode 2.
	if code, _, _, _ := embyTestReq(t, "POST", ts.URL+"/emby/Sessions/Playing", tok, map[string]any{
		"ItemId": epID, "PositionTicks": int64(5_000_000), "MediaSourceId": ver2File,
	}, nil); code != http.StatusNoContent {
		t.Fatalf("Sessions/Playing = %d", code)
	}
	var pos int64
	_ = srv.userDB().QueryRow(`select coalesce(position_ms,0) from play_progress where item_id=? and media_file_id=? and user_key=?`, ver2Item, ver2File, uid).Scan(&pos)
	if pos != 500 {
		t.Fatalf("progress on second version = %d, want 500", pos)
	}
	_, next, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Shows/NextUp?UserId="+uid, tok, nil, nil)
	nextItems := next["Items"].([]any)
	if len(nextItems) != 1 {
		t.Fatalf("NextUp items = %d, want 1: %#v", len(nextItems), next)
	}
	if idx := nextItems[0].(map[string]any)["IndexNumber"].(float64); idx != 2 {
		t.Fatalf("NextUp episode = %v, want 2", idx)
	}
}

func TestEmbyCompatMovieUserDataAndSessions(t *testing.T) {
	srv := newRBACTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	var libID int64
	var root string
	if err := srv.cat.db.QueryRow(`select id from library where name='库A' limit 1`).Scan(&libID); err != nil {
		t.Fatal(err)
	}
	if err := srv.cat.db.QueryRow(`select root_path from library where id=?`, libID).Scan(&root); err != nil {
		t.Fatal(err)
	}
	pub := "movietest00000000000000000000000000000000"
	res, err := srv.cat.db.Exec(`insert into item(public_id,library_id,rel_dir,title,sort_title,series_key,season_no,has_poster,poster_ver,deleted_at) values(?,?,?,?,?,'',0,0,1,0)`, pub, libID, "电影X", "电影X", "电影X")
	if err != nil {
		t.Fatal(err)
	}
	itemID, _ := res.LastInsertId()
	moviePath := filepath.Join(root, "电影X.mp4")
	writeTestFile(t, moviePath, "movie")
	if _, err := srv.cat.db.Exec(`insert into media_file(item_id,rel_path,host_path,kind,size,is_primary,season_no,episode_no) values(?,?,?,'video',5,1,0,0)`, itemID, "电影X.mp4", moviePath); err != nil {
		t.Fatal(err)
	}

	code, login, _, _ := embyTestReq(t, "POST", ts.URL+"/emby/Users/AuthenticateByName", "", map[string]any{"Username": "admin", "Pw": "secret-pass"}, nil)
	if code != 200 {
		t.Fatalf("login = %d %v", code, login)
	}
	tok := login["AccessToken"].(string)
	uid := login["User"].(map[string]any)["Id"].(string)
	getMovie := func() map[string]any {
		_, out, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Users/"+uid+"/Items?SearchTerm=%E7%94%B5%E5%BD%B1X&IncludeItemTypes=Movie", tok, nil, nil)
		items, _ := out["Items"].([]any)
		if len(items) == 0 {
			t.Fatalf("movie not found: %#v", out)
		}
		return items[0].(map[string]any)
	}
	m := getMovie()
	ud := m["UserData"].(map[string]any)
	if ud["Played"] == true || ud["IsFavorite"] == true {
		t.Fatalf("initial UserData = %#v", ud)
	}
	mid := "mv_" + pub
	if code, _, _, _ := embyTestReq(t, "POST", ts.URL+"/emby/Users/"+uid+"/FavoriteItems/"+mid, tok, nil, nil); code != 200 {
		t.Fatalf("favorite movie = %d", code)
	}
	if ud := getMovie()["UserData"].(map[string]any); ud["IsFavorite"] != true {
		t.Fatalf("favorite UserData = %#v", ud)
	}
	if code, _, _, _ := embyTestReq(t, "POST", ts.URL+"/emby/Users/"+uid+"/PlayedItems/"+mid, tok, nil, nil); code != 200 {
		t.Fatalf("played movie = %d", code)
	}
	if ud := getMovie()["UserData"].(map[string]any); ud["Played"] != true {
		t.Fatalf("played UserData = %#v", ud)
	}
	_, _, _, _ = embyTestReq(t, "DELETE", ts.URL+"/emby/Users/"+uid+"/PlayedItems/"+mid, tok, nil, nil)
	_, _, _, _ = embyTestReq(t, "DELETE", ts.URL+"/emby/Users/"+uid+"/FavoriteItems/"+mid, tok, nil, nil)

	if code, out, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Sessions", tok, nil, nil); code != 200 {
		t.Fatalf("Sessions = %d %#v", code, out)
	}
	if code, _, _, _ := embyTestReq(t, "POST", ts.URL+"/emby/Sessions/Logout", tok, nil, nil); code != 204 {
		t.Fatalf("Sessions/Logout = %d", code)
	}
	if code, _, _, _ := embyTestReq(t, "POST", ts.URL+"/emby/Sessions/Playing/Ping", tok, nil, nil); code != 204 {
		t.Fatalf("Sessions/Playing/Ping = %d", code)
	}
	if code, _, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Users/"+uid+"/Items/NextUp", tok, nil, nil); code != 200 {
		t.Fatalf("Items/NextUp = %d", code)
	}
	if code, _, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Users/"+uid+"/GroupingOptions", tok, nil, nil); code != 200 {
		t.Fatalf("GroupingOptions = %d", code)
	}
}

func TestEmbyCompatAccessLogRecordsErrors(t *testing.T) {
	srv := newRBACTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	_, login, _, _ := embyTestReq(t, "POST", ts.URL+"/emby/Users/AuthenticateByName", "", map[string]any{"Username": "admin", "Pw": "secret-pass"}, nil)
	tok := login["AccessToken"].(string)
	if code, _, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/NoSuchEndpoint", tok, nil, map[string]string{"User-Agent": "EmbyTestClient/1.0"}); code != 404 {
		t.Fatalf("unknown endpoint = %d", code)
	}
	if code, _, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Users/nope/Views", "", nil, nil); code != 401 {
		t.Fatalf("unauth Views = %d", code)
	}
	b, err := os.ReadFile(filepath.Join(srv.cfg.DataDir, "emby_access.log"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	if !strings.Contains(text, "/emby/NoSuchEndpoint 404") || !strings.Contains(text, "EmbyTestClient/1.0") {
		t.Fatalf("access log missing 404 line: %q", text)
	}
	if !strings.Contains(text, "/emby/Users/nope/Views 401") {
		t.Fatalf("access log missing 401 line: %q", text)
	}
}

func TestEmbyCompatCaseInsensitiveRoutes(t *testing.T) {
	srv := newRBACTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	for _, p := range []string{"/emby/system/info/public", "/emby/system/configuration/public", "/emby/users/public", "/emby/system/ping", "/web/manifest.json", "/web/index.html", "/web/strings/en-US.json"} {
		if code, _, _, _ := embyTestReq(t, "GET", ts.URL+p, "", nil, nil); code != 200 {
			t.Fatalf("lowercase public %s = %d", p, code)
		}
	}
	code, login, _, _ := embyTestReq(t, "POST", ts.URL+"/emby/users/authenticatebyname", "", map[string]any{"Username": "admin", "Pw": "secret-pass"}, nil)
	if code != 200 {
		t.Fatalf("lowercase login = %d %v", code, login)
	}
	tok, _ := login["AccessToken"].(string)
	user, _ := login["User"].(map[string]any)
	uid, _ := user["Id"].(string)
	if tok == "" || uid == "" {
		t.Fatalf("lowercase login missing token/user: %#v", login)
	}
	for _, p := range []string{
		"/emby/users/" + uid + "/views",
		"/emby/users/" + uid + "/items/latest",
		"/emby/users/" + uid + "/items/nextup",
		"/emby/users/" + uid + "/groupingoptions",
		"/emby/shows/nextup",
		"/emby/sessions",
	} {
		if code, _, _, _ := embyTestReq(t, "GET", ts.URL+p, tok, nil, nil); code != 200 {
			t.Fatalf("lowercase %s = %d", p, code)
		}
	}
	if code, _, _, _ := embyTestReq(t, "POST", ts.URL+"/emby/sessions/playing/ping", tok, nil, nil); code != 204 {
		t.Fatalf("lowercase ping = %d", code)
	}
}

func TestCatalogPlaylistBeyond300(t *testing.T) {
	srv := newRBACTestServer(t)
	var libID int64
	if err := srv.cat.db.QueryRow("select id from library limit 1").Scan(&libID); err != nil {
		t.Fatal(err)
	}
	var lastPub, midPub string
	for i := 1; i <= 350; i++ {
		pub := fmt.Sprintf("pl%038d", i)
		title := fmt.Sprintf("TST-%03d", i)
		if _, err := srv.cat.db.Exec(`insert into item(public_id,library_id,rel_dir,title,sort_title,series_key,season_no,has_poster,poster_ver,deleted_at) values(?,?,?,?,?,'',0,0,1,0)`,
			pub, libID, "TST/"+title, title, title); err != nil {
			t.Fatal(err)
		}
		if i == 300 {
			midPub = pub
		}
		lastPub = pub
	}
	pl := srv.catalogPlaylist(lastPub, 60)
	items, _ := pl["items"].([]map[string]any)
	idx := numInt(pl["index"])
	if len(items) != 60 || idx < 0 || idx >= len(items) {
		t.Fatalf("playlist shape: len=%d idx=%d", len(items), idx)
	}
	if mapStr(items[idx], "id") != lastPub || mapStr(items[idx], "name") != "TST-350" {
		t.Fatalf("playlist current = %v, want TST-350", items[idx])
	}
	if numInt(pl["total"]) != 350 || numInt(pl["pos"]) != 349 || numInt(pl["start"]) != 290 {
		t.Fatalf("playlist meta total=%v pos=%v start=%v", pl["total"], pl["pos"], pl["start"])
	}
	// TST-300: window starts at 279, current idx 20, last item is TST-339.
	// Fetching the next window with offset=start+len must start at TST-340,
	// not jump back to TST-291 because of end clamping.
	plMid := srv.catalogPlaylist(midPub, 60)
	midItems, _ := plMid["items"].([]map[string]any)
	midIdx := numInt(plMid["index"])
	if len(midItems) != 60 || midIdx < 0 || midIdx >= len(midItems) || mapStr(midItems[midIdx], "name") != "TST-300" {
		t.Fatalf("mid playlist idx=%d current=%v", midIdx, midItems[midIdx])
	}
	nextOffset := numInt(plMid["start"]) + len(midItems)
	plNext := srv.catalogPlaylistWindow(midPub, 60, nextOffset)
	nextItems, _ := plNext["items"].([]map[string]any)
	if len(nextItems) == 0 || mapStr(nextItems[0], "name") != "TST-340" {
		t.Fatalf("next window offset=%d first=%v", nextOffset, nextItems)
	}
	if numInt(plNext["start"]) != 339 || numInt(plNext["pos"]) != 299 {
		t.Fatalf("next window meta start=%v pos=%v", plNext["start"], plNext["pos"])
	}
}

func TestEmbyCompatPagingAndUnsupportedTypes(t *testing.T) {
	srv := newRBACTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	_, login, _, _ := embyTestReq(t, "POST", ts.URL+"/emby/Users/AuthenticateByName", "", map[string]any{
		"Username": "admin", "Pw": "secret-pass",
	}, map[string]string{"X-Emby-Device-Id": "paging-device", "X-Emby-Client": "go-test"})
	tok, _ := login["AccessToken"].(string)
	user, _ := login["User"].(map[string]any)
	uid, _ := user["Id"].(string)
	if tok == "" || uid == "" {
		t.Fatalf("login failed: %#v", login)
	}
	// Paging: page DTOs are built only for the requested slice but the total
	// reflects the full filtered set.
	code, page1, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Users/"+uid+"/Items?Limit=1&StartIndex=0", tok, nil, nil)
	if code != 200 {
		t.Fatalf("Items page1 = %d %v", code, page1)
	}
	items, _ := page1["Items"].([]any)
	total, _ := page1["TotalRecordCount"].(float64)
	if len(items) != 1 || total < 2 {
		t.Fatalf("page1 items=%d total=%v, want 1 item and total>=2", len(items), total)
	}
	hasMore, _ := page1["HasMore"].(bool)
	if !hasMore {
		t.Fatal("HasMore should be true when more items exist")
	}
	code, page2, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Users/"+uid+"/Items?Limit=1&StartIndex=1", tok, nil, nil)
	if code != 200 {
		t.Fatalf("Items page2 = %d", code)
	}
	items2, _ := page2["Items"].([]any)
	if len(items2) != 1 {
		t.Fatalf("page2 items=%d", len(items2))
	}
	id1, _ := items[0].(map[string]any)["Id"].(string)
	id2, _ := items2[0].(map[string]any)["Id"].(string)
	if id1 == "" || id1 == id2 {
		t.Fatalf("page1/page2 ids = %q / %q", id1, id2)
	}
	// Unsupported types are answered empty without scanning the catalog.
	for _, typ := range []string{"BoxSet", "Playlist"} {
		code, out, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Users/"+uid+"/Items?Recursive=true&IncludeItemTypes="+typ, tok, nil, nil)
		if code != 200 {
			t.Fatalf("%s = %d %v", typ, code, out)
		}
		if n, _ := out["TotalRecordCount"].(float64); n != 0 {
			t.Fatalf("%s total=%v, want 0", typ, n)
		}
	}
	// Views works twice and library collection types are cached.
	code, views1, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Users/"+uid+"/Views", tok, nil, nil)
	if code != 200 {
		t.Fatalf("Views#1 = %d", code)
	}
	code, views2, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Users/"+uid+"/Views", tok, nil, nil)
	if code != 200 {
		t.Fatalf("Views#2 = %d", code)
	}
	v1, _ := views1["Items"].([]any)
	v2, _ := views2["Items"].([]any)
	if len(v1) == 0 || len(v1) != len(v2) {
		t.Fatalf("views items %d vs %d", len(v1), len(v2))
	}
}

func TestEmbyCompatItemDateCreatedAndSessions(t *testing.T) {
	srv := newRBACTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	_, login, _, _ := embyTestReq(t, "POST", ts.URL+"/emby/Users/AuthenticateByName", "", map[string]any{
		"Username": "admin", "Pw": "secret-pass",
	}, map[string]string{"X-Emby-Device-Id": "date-device", "X-Emby-Client": "go-test"})
	tok, _ := login["AccessToken"].(string)
	user, _ := login["User"].(map[string]any)
	uid, _ := user["Id"].(string)
	if tok == "" || uid == "" {
		t.Fatalf("login failed: %#v", login)
	}
	code, page, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Users/"+uid+"/Items?Recursive=true&IncludeItemTypes=Episode&Limit=1", tok, nil, nil)
	if code != 200 {
		t.Fatalf("Items = %d %v", code, page)
	}
	items, _ := page["Items"].([]any)
	if len(items) == 0 {
		t.Fatal("no items in fixture")
	}
	item, _ := items[0].(map[string]any)
	id, _ := item["Id"].(string)
	// List DTO and item detail both must expose a parseable DateCreated,
	// otherwise Emby Web throws RangeError("Invalid time value").
	for _, raw := range []map[string]any{item} {
		dc, _ := raw["DateCreated"].(string)
		if dc == "" {
			t.Fatalf("list DTO missing DateCreated: %#v", raw)
		}
		if _, err := time.Parse("2006-01-02T15:04:05.0000000Z", dc); err != nil {
			t.Fatalf("list DateCreated %q unparseable: %v", dc, err)
		}
	}
	code, detail, _, _ := embyTestReq(t, "GET", ts.URL+"/emby/Users/"+uid+"/Items/"+id, tok, nil, nil)
	if code != 200 {
		t.Fatalf("item detail = %d %v", code, detail)
	}
	dc, _ := detail["DateCreated"].(string)
	if dc == "" {
		t.Fatalf("detail missing DateCreated: %#v", detail)
	}
	if _, err := time.Parse("2006-01-02T15:04:05.0000000Z", dc); err != nil {
		t.Fatalf("detail DateCreated %q unparseable: %v", dc, err)
	}

	// Sessions: POST playing -> GET /emby/Sessions lists the client; stopped removes it.
	hdr := map[string]string{
		"X-Emby-Device-Id": "sess-device", "X-Emby-Device-Name": "Test Browser",
		"X-Emby-Client": "Emby Web", "X-Emby-Client-Version": "4.9.5.0",
	}
	code, _, _, _ = embyTestReq(t, "POST", ts.URL+"/emby/Sessions/Playing", tok, map[string]any{
		"ItemId": id, "PlaySessionId": "ps-test", "PositionTicks": 1234567890, "IsPaused": false,
	}, hdr)
	if code != 204 && code != 200 {
		t.Fatalf("Sessions/Playing = %d", code)
	}
	code, _, _, raw := embyTestReq(t, "GET", ts.URL+"/emby/Sessions?ActiveWithinSeconds=300", tok, nil, nil)
	if code != 200 {
		t.Fatalf("Sessions = %d", code)
	}
	var sess []map[string]any
	if err := json.Unmarshal(raw, &sess); err != nil {
		t.Fatalf("sessions json: %v (%s)", err, raw)
	}
	if len(sess) != 1 {
		t.Fatalf("sessions len=%d want 1: %s", len(sess), raw)
	}
	s0 := sess[0]
	if s0["DeviceName"] != "Test Browser" || s0["Client"] != "Emby Web" {
		t.Fatalf("session device fields: %#v", s0)
	}
	np, _ := s0["NowPlayingItem"].(map[string]any)
	if np == nil || np["Id"] != id {
		t.Fatalf("NowPlayingItem = %#v", np)
	}
	ps, _ := s0["PlayState"].(map[string]any)
	if ps == nil || ps["PositionTicks"] != float64(1234567890) || ps["PlaySessionId"] != "ps-test" {
		t.Fatalf("PlayState = %#v", ps)
	}
	code, _, _, _ = embyTestReq(t, "POST", ts.URL+"/emby/Sessions/Playing/Stopped", tok, map[string]any{"ItemId": id}, hdr)
	if code != 204 && code != 200 {
		t.Fatalf("Sessions/Playing/Stopped = %d", code)
	}
	code, _, _, raw = embyTestReq(t, "GET", ts.URL+"/emby/Sessions?ActiveWithinSeconds=300", tok, nil, nil)
	var sess2 []map[string]any
	_ = json.Unmarshal(raw, &sess2)
	if code != 200 || len(sess2) != 0 {
		t.Fatalf("sessions after stop = %d %s", code, raw)
	}
	// Emby Web sends device/client metadata as query params on playing POSTs.
	q := "?X-Emby-Client=Emby+Web&X-Emby-Device-Name=Query+Device&X-Emby-Device-Id=q-device&X-Emby-Client-Version=4.9.5.0"
	code, _, _, _ = embyTestReq(t, "POST", ts.URL+"/emby/Sessions/Playing"+q, tok, map[string]any{
		"ItemId": id, "PlaySessionId": "ps-q", "PositionTicks": 5000,
	}, nil)
	if code != 204 && code != 200 {
		t.Fatalf("Sessions/Playing(query) = %d", code)
	}
	_, _, _, raw = embyTestReq(t, "GET", ts.URL+"/emby/Sessions?ActiveWithinSeconds=300", tok, nil, nil)
	var sess3 []map[string]any
	_ = json.Unmarshal(raw, &sess3)
	if len(sess3) != 1 || sess3[0]["DeviceName"] != "Query Device" || sess3[0]["DeviceId"] != "q-device" {
		t.Fatalf("query-param session = %s", raw)
	}
}
