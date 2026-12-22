package emby

import (
	"database/sql"
	"sync"
	"time"
)

// CredsDeps wires Emby credential lookups to the server's config and HTTP helpers.
type CredsDeps struct {
	OpenRO  func(path string) (*sql.DB, error)
	PsDB    string
	AuthDB  string
	NoEmby  bool
	APIJSON func(method, path string, timeout time.Duration) (int, any, error)
}

// Creds caches the Emby API key, server/user ids and the active user token.
type Creds struct {
	d CredsDeps

	tokenMu  sync.Mutex
	tokenV   string
	tokenAt  time.Time
	tokenSet bool

	upMu  sync.Mutex
	upV   bool
	upAt  time.Time
	upSet bool

	sidMu  sync.Mutex
	sidV   string
	sidAt  time.Time
	sidSet bool

	uidMu sync.Mutex
	uidV  string

	utokMu  sync.Mutex
	utokV   string
	utokAt  time.Time
	utokSet bool
}

// NewCreds builds a credential cache.
func NewCreds(d CredsDeps) *Creds { return &Creds{d: d} }

// Token returns the Emby API key stored in the ps database settings table.
func (c *Creds) Token() string {
	c.tokenMu.Lock()
	defer c.tokenMu.Unlock()
	if c.tokenSet && time.Since(c.tokenAt) < 600*time.Second {
		return c.tokenV
	}
	tok := ""
	if db, err := c.d.OpenRO(c.d.PsDB); err == nil {
		var v sql.NullString
		if err := db.QueryRow("select value from settings where key='emby_api_key'").Scan(&v); err == nil && v.Valid {
			tok = v.String
		}
	}
	c.tokenV, c.tokenAt, c.tokenSet = tok, time.Now(), true
	return tok
}

// Up probes /System/Info with a 2s timeout, cached for 30s.
func (c *Creds) Up() bool {
	if c.d.NoEmby {
		return false
	}
	c.upMu.Lock()
	defer c.upMu.Unlock()
	if c.upSet && time.Since(c.upAt) < 30*time.Second {
		return c.upV
	}
	ok := false
	if _, _, err := c.d.APIJSON("GET", "/System/Info", 2*time.Second); err == nil {
		ok = true
	}
	c.upV, c.upAt, c.upSet = ok, time.Now(), true
	return ok
}

// ServerID returns the Emby server Id (cached forever once known).
func (c *Creds) ServerID() string {
	if c.d.NoEmby {
		return ""
	}
	c.sidMu.Lock()
	defer c.sidMu.Unlock()
	if c.sidV != "" {
		return c.sidV
	}
	if c.sidSet && time.Since(c.sidAt) < 30*time.Second {
		return ""
	}
	v := ""
	if _, d, err := c.d.APIJSON("GET", "/System/Info", 2*time.Second); err == nil {
		if m, ok := d.(map[string]any); ok {
			v = orEmpty(m["Id"])
		}
	}
	c.sidV, c.sidAt, c.sidSet = v, time.Now(), true
	return v
}

// UserID returns the first Emby user's Id (cached once known).
func (c *Creds) UserID() string {
	c.uidMu.Lock()
	defer c.uidMu.Unlock()
	if c.uidV != "" {
		return c.uidV
	}
	if _, d, err := c.d.APIJSON("GET", "/Users", 10*time.Second); err == nil {
		if arr, ok := d.([]any); ok && len(arr) > 0 {
			if m, ok := arr[0].(map[string]any); ok {
				c.uidV = orEmpty(m["Id"])
			}
		}
	}
	return c.uidV
}

// UserToken reads the active user session token from authentication.db
// (API keys cannot report playback progress), falling back to the API key.
func (c *Creds) UserToken() string {
	c.utokMu.Lock()
	defer c.utokMu.Unlock()
	if c.utokSet && time.Since(c.utokAt) < 60*time.Second {
		return c.utokV
	}
	tok := ""
	if db, err := c.d.OpenRO(c.d.AuthDB); err == nil {
		var v sql.NullString
		if err := db.QueryRow("select AccessToken from Tokens_2 where UserId=1 and IsActive=1 order by DateLastActivityInt desc limit 1").Scan(&v); err == nil && v.Valid {
			tok = v.String
		}
	}
	if tok == "" {
		tok = c.Token()
	}
	c.utokV, c.utokAt, c.utokSet = tok, time.Now(), true
	return tok
}

func orEmpty(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
