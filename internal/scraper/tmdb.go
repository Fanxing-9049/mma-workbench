// Package scraper holds external metadata providers used for single-item
// scraping. TMDB is used only for non-MDC (mainstream) libraries; adult
// libraries stay on MDCNG.
package scraper

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	DefaultTMDBBase   = "https://api.themoviedb.org/3"
	DefaultTMDBImages = "https://image.tmdb.org/t/p"
)

type TMDB struct {
	APIKey    string
	Language  string
	BaseURL   string
	ImageBase string
	Client    *http.Client
}

func NewTMDB(apiKey, language, baseURL, imageBase string) *TMDB {
	if language == "" {
		language = "zh-CN"
	}
	if baseURL == "" {
		baseURL = DefaultTMDBBase
	}
	if imageBase == "" {
		imageBase = DefaultTMDBImages
	}
	return &TMDB{
		APIKey: strings.TrimSpace(apiKey), Language: language,
		BaseURL: strings.TrimRight(baseURL, "/"), ImageBase: strings.TrimRight(imageBase, "/"),
		Client: &http.Client{Timeout: 25 * time.Second},
	}
}

type TMDBSearchResult struct {
	ID            int     `json:"id"`
	MediaType     string  `json:"media_type"`
	Title         string  `json:"title"`
	Name          string  `json:"name"`
	OriginalTitle string  `json:"original_title"`
	OriginalName  string  `json:"original_name"`
	ReleaseDate   string  `json:"release_date"`
	FirstAirDate  string  `json:"first_air_date"`
	Overview      string  `json:"overview"`
	PosterPath    string  `json:"poster_path"`
	BackdropPath  string  `json:"backdrop_path"`
	VoteAverage   float64 `json:"vote_average"`
	VoteCount     int     `json:"vote_count"`
}

func (r TMDBSearchResult) DisplayName() string {
	if r.Title != "" {
		return r.Title
	}
	return r.Name
}

func (r TMDBSearchResult) Date() string {
	if r.ReleaseDate != "" {
		return r.ReleaseDate
	}
	return r.FirstAirDate
}

type TMDBGenre struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type TMDBCompany struct {
	Name string `json:"name"`
}

type TMDBCast struct {
	Name string `json:"name"`
}

type TMDBDetail struct {
	ID                  int           `json:"id"`
	Title               string        `json:"title"`
	Name                string        `json:"name"`
	OriginalTitle       string        `json:"original_title"`
	OriginalName        string        `json:"original_name"`
	Overview            string        `json:"overview"`
	ReleaseDate         string        `json:"release_date"`
	FirstAirDate        string        `json:"first_air_date"`
	PosterPath          string        `json:"poster_path"`
	BackdropPath        string        `json:"backdrop_path"`
	Runtime             int           `json:"runtime"`
	EpisodeRunTime      []int         `json:"episode_run_time"`
	Genres              []TMDBGenre   `json:"genres"`
	ProductionCompanies []TMDBCompany `json:"production_companies"`
	Networks            []TMDBCompany `json:"networks"`
	VoteAverage         float64       `json:"vote_average"`
	VoteCount           int           `json:"vote_count"`
	Credits             struct {
		Cast []TMDBCast `json:"cast"`
	} `json:"credits"`
	ExternalIDs map[string]any `json:"external_ids"`
}

func (d *TMDBDetail) DisplayName() string {
	if d.Title != "" {
		return d.Title
	}
	return d.Name
}

func (d *TMDBDetail) Original() string {
	if d.OriginalTitle != "" {
		return d.OriginalTitle
	}
	return d.OriginalName
}

func (d *TMDBDetail) Date() string {
	if d.ReleaseDate != "" {
		return d.ReleaseDate
	}
	return d.FirstAirDate
}

type TMDBEpisode struct {
	EpisodeNumber int    `json:"episode_number"`
	SeasonNumber  int    `json:"season_number"`
	Name          string `json:"name"`
	Overview      string `json:"overview"`
	AirDate       string `json:"air_date"`
	StillPath     string `json:"still_path"`
}

type TMDBSeason struct {
	SeasonNumber int           `json:"season_number"`
	Episodes     []TMDBEpisode `json:"episodes"`
}

// Season fetches a TV season with its episodes (zh-CN names/overviews).
func (t *TMDB) Season(tvID, season int) (*TMDBSeason, error) {
	q := url.Values{}
	q.Set("language", t.Language)
	var out TMDBSeason
	path := "/tv/" + strconv.Itoa(tvID) + "/season/" + strconv.Itoa(season)
	if err := t.getJSON(path, q, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (t *TMDB) getJSON(path string, q url.Values, out any) error {
	if t.APIKey == "" {
		return fmt.Errorf("未配置 TMDB API Key")
	}
	q.Set("api_key", t.APIKey)
	u := t.BaseURL + path + "?" + q.Encode()
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "mma-workbench/1.0")
	req.Header.Set("Accept", "application/json")
	resp, err := t.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("TMDB 返回 %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return json.Unmarshal(body, out)
}

func (t *TMDB) Search(kind, query string, year int) ([]TMDBSearchResult, error) {
	if strings.TrimSpace(query) == "" {
		return nil, nil
	}
	q := url.Values{}
	q.Set("query", query)
	q.Set("language", t.Language)
	if year > 0 {
		if kind == "tv" {
			q.Set("first_air_date_year", strconv.Itoa(year))
		} else {
			q.Set("year", strconv.Itoa(year))
		}
	}
	var out struct {
		Results []TMDBSearchResult `json:"results"`
	}
	if err := t.getJSON("/search/"+kind, q, &out); err != nil {
		return nil, err
	}
	return out.Results, nil
}

func (t *TMDB) Detail(kind string, id int) (*TMDBDetail, error) {
	q := url.Values{}
	q.Set("language", t.Language)
	q.Set("append_to_response", "credits,external_ids")
	var out TMDBDetail
	if err := t.getJSON("/"+kind+"/"+strconv.Itoa(id), q, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (t *TMDB) Download(path, size, dst string) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("empty image path")
	}
	if size == "" {
		size = "w780"
	}
	u := t.ImageBase + "/" + strings.Trim(size, "/") + "/" + strings.TrimLeft(path, "/")
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "mma-workbench/1.0")
	resp, err := t.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("图片返回 %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if err != nil {
		return err
	}
	if len(data) < 3000 {
		return fmt.Errorf("图片过小 (%d bytes)", len(data))
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

// NormTitle lowercases and strips punctuation for fuzzy title matching.
func NormTitle(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || (r >= 0x4e00 && r <= 0x9fff) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

var yearRe = regexp.MustCompile(`(19|20)\d{2}`)

func YearOf(s string) int {
	if m := yearRe.FindString(s); m != "" {
		n, _ := strconv.Atoi(m)
		return n
	}
	return 0
}

// PickResult scores search results by title similarity and release year.
func PickResult(results []TMDBSearchResult, name string, year int) *TMDBSearchResult {
	if len(results) == 0 {
		return nil
	}
	target := NormTitle(name)
	bestScore := -1
	var best *TMDBSearchResult
	for i := range results {
		r := &results[i]
		rn := NormTitle(r.DisplayName())
		ry := YearOf(r.Date())
		score := 0
		if rn == target && target != "" {
			score += 100
		} else if target != "" && (strings.Contains(rn, target) || strings.Contains(target, rn)) {
			score += 60
		}
		if year > 0 && ry > 0 {
			diff := year - ry
			if diff < 0 {
				diff = -diff
			}
			switch {
			case diff == 0:
				score += 30
			case diff == 1:
				score += 15
			default:
				score -= 20
			}
		}
		if r.VoteCount > 50 {
			score += 5
		}
		if score > bestScore {
			bestScore, best = score, r
		}
	}
	if bestScore < 50 {
		return nil
	}
	return best
}

// SearchCandidates derives search queries from an item title and folder name.
func SearchCandidates(title, relDir string) []string {
	out := []string{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		n := NormTitle(s)
		if n == "" {
			return
		}
		for _, x := range out {
			if NormTitle(x) == n {
				return
			}
		}
		out = append(out, s)
	}
	yearBracket := regexp.MustCompile(`[\(（]\d{4}[\)）]`)
	add(strings.Trim(strings.TrimSpace(yearBracket.ReplaceAllString(title, "")), " ._-"))
	add(title)
	// Use the top-level library folder (the show/movie folder), never a
	// Season subfolder such as "Season 1".
	rel := strings.Trim(strings.ReplaceAll(relDir, "\\", "/"), "/")
	base := rel
	if i := strings.Index(base, "/"); i >= 0 {
		base = base[:i]
	}
	if base != "." && base != "/" && base != "" {
		clean := yearBracket.ReplaceAllString(base, "")
		if i := strings.IndexAny(clean, "@[]【】"); i > 0 {
			clean = clean[:i]
		}
		clean = strings.Trim(clean, " ._-")
		add(clean)
		if m := regexp.MustCompile(`[A-Za-z][A-Za-z0-9 .'&:\-]{2,}`).FindString(base); m != "" {
			add(strings.Trim(m, " ._-"))
		}
	}
	if len(out) > 3 {
		out = out[:3]
	}
	return out
}
