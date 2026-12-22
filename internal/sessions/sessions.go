package sessions

import (
	"sync"
	"time"

	"mma/internal/emby"
)

// ClientSession is one active Emby client playback session.
type ClientSession struct {
	ID, UserID, UserName                        string
	DeviceID, DeviceName, Client, ClientVersion string
	ItemID, ItemName, ItemType, SeriesName      string
	IndexNumber, ParentIndexNumber              int
	PositionTicks                               int64
	IsPaused                                    bool
	PlaySessionID                               string
	UpdatedAt                                   time.Time
}

// Store owns the active Emby client sessions keyed by device id.
type Store struct {
	mu sync.Mutex
	m  map[string]*ClientSession
}

// WithLock runs fn with the session map under the store lock.
func (s *Store) WithLock(fn func(m map[string]*ClientSession)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]*ClientSession{}
	}
	fn(s.m)
}

// Len returns the number of tracked sessions.
func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.m)
}

// List builds the GET /emby/Sessions payload, pruning sessions idle past active
// seconds and hiding other users' sessions from non-admins.
func (s *Store) List(active int, userID string, isAdmin bool, serverID string, now time.Time) []map[string]any {
	out := []map[string]any{}
	s.WithLock(func(sessMap map[string]*ClientSession) {
		for k, sess := range sessMap {
			if now.Sub(sess.UpdatedAt) > time.Duration(active)*time.Second {
				delete(sessMap, k)
				continue
			}
			if !isAdmin && sess.UserID != userID {
				continue
			}
			np := map[string]any{
				"Id": sess.ItemID, "Name": sess.ItemName, "Type": sess.ItemType,
				"MediaType": "Video", "ServerId": serverID,
				"SeriesName": sess.SeriesName, "IndexNumber": sess.IndexNumber, "ParentIndexNumber": sess.ParentIndexNumber,
			}
			out = append(out, map[string]any{
				"Id": sess.ID, "UserId": sess.UserID, "UserName": sess.UserName,
				"DeviceId": sess.DeviceID, "DeviceName": sess.DeviceName, "Client": sess.Client,
				"ApplicationVersion": sess.ClientVersion, "LastActivityDate": emby.Date(sess.UpdatedAt.Unix()),
				"PlayableMediaTypes": []string{"Video"}, "SupportedCommands": []string{"Play", "Pause", "Stop", "Seek"},
				"NowPlayingItem": np,
				"PlayState": map[string]any{
					"PositionTicks": sess.PositionTicks, "IsPaused": sess.IsPaused,
					"PlayMethod": "DirectPlay", "CanSeek": true, "PlaySessionId": sess.PlaySessionID,
				},
			})
		}
	})
	return out
}
