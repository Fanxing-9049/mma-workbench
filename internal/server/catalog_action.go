package server

import (
	"path/filepath"
	"time"
)

func (s *Server) catalogRecomputeEpisodeItemPlayed(itemID, now int64, userKey string) {
	if userKey == "" {
		userKey = "default"
	}
	c := s.catUsable()
	udb := s.userDB()
	if c == nil || udb == nil {
		return
	}
	var total, playedCnt int64
	_ = c.db.QueryRow("select count(*) from media_file where item_id=?", itemID).Scan(&total)
	_ = udb.QueryRow("select count(*) from media_user where item_id=? and user_key=? and played=1", itemID, userKey).Scan(&playedCnt)
	if total > 0 && playedCnt >= total {
		_, _ = udb.Exec(`insert into item_user(item_id,user_key,favorite,played,updated_at) values(?,?,0,1,?)
			on conflict(item_id,user_key) do update set played=1`, itemID, userKey, now)
	} else {
		_, _ = udb.Exec("update item_user set played=0 where item_id=? and user_key=? and played=1", itemID, userKey)
	}
}

func (s *Server) catalogProgressSave(pub, ver string, ticks, durTicks int64, stopped bool, userKey string) bool {
	if userKey == "" {
		userKey = "default"
	}
	c := s.catUsable()
	udb := s.userDB()
	it := s.catItemByPublic(pub)
	if c == nil || udb == nil || it == nil {
		return false
	}
	itemID := mapInt64Must(it, "id")
	files := s.catQueryMaps("select * from media_file where item_id=? order by is_primary desc, id", itemID)
	if len(files) == 0 {
		return false
	}
	episodeMode := catalogSortEpisodeFiles(files)
	if !episodeMode && len(files) > 1 && catalogIsShowItem(it) {
		episodeMode = true
	}
	fid := mapInt64Must(files[0], "id")
	if ver != "" {
		for _, f := range files {
			if filepath.Base(mapStr(f, "host_path")) == filepath.Base(ver) {
				fid = mapInt64Must(f, "id")
				break
			}
		}
	}
	ms := ticks / 10000
	durMs := durTicks / 10000
	finished := stopped
	if durMs > 0 {
		if ms >= durMs*95/100 {
			finished = true
		}
		if durMs > 20*60*1000 && durMs-ms <= 60000 && ms >= durMs/2 {
			finished = true
		}
	}
	if stopped {
		ms = 0
	}
	event := "progress"
	if finished {
		event = "stop"
	}
	now := time.Now().Unix()
	s.userWriteMu.Lock()
	defer s.userWriteMu.Unlock()
	if ms <= 0 || finished {
		if finished {
			if episodeMode {
				_, _ = udb.Exec("delete from play_progress where item_id=? and media_file_id=? and user_key=?", itemID, fid, userKey)
			} else {
				_, _ = udb.Exec("delete from play_progress where item_id=? and user_key=?", itemID, userKey)
			}
		} else {
			_, _ = udb.Exec("delete from play_progress where item_id=? and media_file_id=? and user_key=?", itemID, fid, userKey)
		}
	} else {
		_, _ = udb.Exec(`insert into play_progress(item_id,media_file_id,user_key,position_ms,duration_ms,updated_at)
			values(?,?,?,?,?,?)
			on conflict(item_id,media_file_id,user_key) do update set position_ms=excluded.position_ms,duration_ms=excluded.duration_ms,updated_at=excluded.updated_at`,
			itemID, fid, userKey, ms, durMs, now)
	}
	if ticks > 0 {
		_, _ = udb.Exec(`insert into play_history(item_id,media_file_id,user_key,position_ms,last_event,play_count,last_played_at)
			values(?,?,?,?,?,1,?)
			on conflict(item_id,media_file_id,user_key) do update set
				position_ms=excluded.position_ms,
				last_event=excluded.last_event,
				last_played_at=excluded.last_played_at,
				play_count=play_history.play_count + case when play_history.last_event='stop' and excluded.last_event!='stop' then 1 else 0 end`,
			itemID, fid, userKey, ms, event, now)
	}
	if episodeMode {
		if finished {
			_, _ = udb.Exec(`insert into media_user(item_id,media_file_id,user_key,favorite,played,updated_at) values(?,?,?,0,1,?)
				on conflict(item_id,media_file_id,user_key) do update set played=1, updated_at=excluded.updated_at`, itemID, fid, userKey, now)
		} else if ms > 0 {
			_, _ = udb.Exec("update media_user set played=0 where item_id=? and media_file_id=? and user_key=? and played=1", itemID, fid, userKey)
		}
		s.catalogRecomputeEpisodeItemPlayed(itemID, now, userKey)
	} else {
		if finished {
			_, _ = udb.Exec(`insert into item_user(item_id,user_key,favorite,played,updated_at) values(?,?,0,1,?)
				on conflict(item_id,user_key) do update set played=1`, itemID, userKey, now)
		} else if ms > 0 {
			_, _ = udb.Exec("update item_user set played=0 where item_id=? and user_key=? and played=1", itemID, userKey)
		}
	}
	s.homeCachesClear()
	return true
}

func (s *Server) catalogAction(pub, act string, fileID int64, userKey string) bool {
	if userKey == "" {
		userKey = "default"
	}
	c := s.catUsable()
	udb := s.userDB()
	it := s.catItemByPublic(pub)
	if c == nil || udb == nil || it == nil {
		return false
	}
	itemID := mapInt64Must(it, "id")
	files := s.catQueryMaps("select * from media_file where item_id=? order by is_primary desc, id", itemID)
	episodeMode := catalogSortEpisodeFiles(files)
	if !episodeMode && len(files) > 1 && catalogIsShowItem(it) {
		episodeMode = true
	}
	fav, played := -1, -1
	switch act {
	case "favorite":
		fav = 1
	case "unfavorite":
		fav = 0
	case "played":
		played = 1
	case "unplayed":
		played = 0
	default:
		return false
	}
	now := time.Now().Unix()
	s.userWriteMu.Lock()
	defer s.userWriteMu.Unlock()
	if fileID > 0 {
		found := false
		for _, f := range files {
			if mapInt64Must(f, "id") == fileID {
				found = true
				break
			}
		}
		if !found {
			return false
		}
		_, _ = udb.Exec(`insert into media_user(item_id,media_file_id,user_key,favorite,played,updated_at) values(?,?,?,?,?,?)
			on conflict(item_id,media_file_id,user_key) do update set favorite=case when ?>=0 then ? else favorite end,
			played=case when ?>=0 then ? else played end, updated_at=excluded.updated_at`,
			itemID, fileID, userKey, maxInt(fav, 0), maxInt(played, 0), now, fav, fav, played, played)
		if act == "played" {
			_, _ = udb.Exec("delete from play_progress where item_id=? and media_file_id=? and user_key=?", itemID, fileID, userKey)
			s.homeCachesClear()
		}
		if episodeMode && (act == "played" || act == "unplayed") {
			s.catalogRecomputeEpisodeItemPlayed(itemID, now, userKey)
		}
		return true
	}
	_, _ = udb.Exec(`insert into item_user(item_id,user_key,favorite,played,updated_at) values(?,?,?,?,?)
		on conflict(item_id,user_key) do update set favorite=case when ?>=0 then ? else favorite end,
		played=case when ?>=0 then ? else played end, updated_at=excluded.updated_at`,
		itemID, userKey, maxInt(fav, 0), maxInt(played, 0), now, fav, fav, played, played)
	if episodeMode && (act == "played" || act == "unplayed") {
		for _, f := range files {
			fid := mapInt64Must(f, "id")
			_, _ = udb.Exec(`insert into media_user(item_id,media_file_id,user_key,favorite,played,updated_at) values(?,?,?,0,?,?)
				on conflict(item_id,media_file_id,user_key) do update set played=excluded.played, updated_at=excluded.updated_at`,
				itemID, fid, userKey, maxInt(played, 0), now)
		}
	}
	if act == "played" {
		_, _ = udb.Exec("delete from play_progress where item_id=? and user_key=?", itemID, userKey)
		s.homeCachesClear()
	}
	return true
}
