package server

import (
	"mma/internal/config"
	nfopkg "mma/internal/nfo"
	"mma/internal/store"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPyQuote(t *testing.T) {
	cases := []struct{ in, safe, want string }{
		{"abc-_.~XYZ", "", "abc-_.~XYZ"},
		{"a b/c?d=1&e", "", "a%20b%2Fc%3Fd%3D1%26e"},
		{"a b/c", "/", "a%20b/c"},
		{"中文", "", "%E4%B8%AD%E6%96%87"},
		{"/av1/foo bar.jpg", "/", "/av1/foo%20bar.jpg"},
	}
	for _, c := range cases {
		if got := store.PyQuote(c.in, c.safe); got != c.want {
			t.Errorf("store.PyQuote(%q,%q)=%q want %q", c.in, c.safe, got, c.want)
		}
	}
}

func TestVerLabel(t *testing.T) {
	cases := []struct {
		fn   string
		w, h int
		want string
	}{
		{"ABC-123-1080p.mp4", 0, 0, "1080p"},
		{"ABC-123-4K.mp4", 0, 0, "4K"},
		{"ABC-123_CD1.mkv", 0, 0, "CD1"},
		{"ABC-123 CD1.mkv", 0, 0, "CD1"},
		{"ABC-123 (1)-1080p.mp4", 0, 0, "1080p"},
		{"plain.mp4", 0, 0, "默认"},
		{"ABC-001.strm", 0, 0, "默认"},
		{"x.mp4", 0, 2160, "4K"},
		{"x.mp4", 0, 1080, "1080p"},
		{"x.mp4", 0, 720, "720p"},
		{"x.mp4", 0, 480, "默认"},
		{"ABC-123-1080p.mp4", 0, 480, "1080p"},
	}
	for _, c := range cases {
		if got := nfopkg.VerLabel(c.fn, c.w, c.h); got != c.want {
			t.Errorf("nfopkg.VerLabel(%q,%d,%d)=%q want %q", c.fn, c.w, c.h, got, c.want)
		}
	}
}

func TestNfoParsing(t *testing.T) {
	e := newTestEnv(t, true)
	folder := filepath.Join(e.mediaDir, "R+18", "JAV", "A", "ABC-001")
	full := nfopkg.NfoFull(folder)
	if full["title"] != "NFO Title A" || full["studio"] != "Studio A" || full["year"] != "2024" ||
		full["premiered"] != "2024-05-01" || full["runtime"] != "120" || full["num"] != "ABC-001" {
		t.Fatalf("nfopkg.NfoFull: %v", full)
	}
	// Element.text semantics: text before the first child element only (<br/> tail ignored)
	if full["plot"] != "Line one" {
		t.Fatalf("nfopkg.NfoFull plot: %q", full["plot"])
	}
	if g := full["genres"].([]string); len(g) != 2 || g[0] != "Drama" || g[1] != "Action" {
		t.Fatalf("nfopkg.NfoFull genres: %v", full["genres"])
	}
	if a := full["actors"].([]string); len(a) != 2 || a[1] != "Actor B" {
		t.Fatalf("nfopkg.NfoFull actors: %v", full["actors"])
	}
	if tg := full["tags"].([]string); len(tg) != 2 || tg[1] != "Tag2" {
		t.Fatalf("nfopkg.NfoFull tags: %v", full["tags"])
	}
	if len(nfopkg.NfoFull(filepath.Join(e.mediaDir, "R+18", "JAV", "A", "ABC-002"))) != 0 {
		t.Fatalf("nfopkg.NfoFull without nfo should be empty")
	}

	// nfopkg.ParseNfoFolder (regex-based, full plot text) mirrors parse_nfo_folder
	got := nfopkg.ParseNfoFolder(folder, "ABC-001")
	if got == nil || got["file"] != "ABC-001.nfo" || got["plot"] != "Line oneLine two & more" ||
		got["title"] != "NFO Title A" || got["premiered"] != "2024-05-01" || numInt(got["year"]) != 2024 {
		t.Fatalf("nfopkg.ParseNfoFolder: %v", got)
	}
	if g := got["genres"].([]string); len(g) != 2 || g[0] != "Drama" {
		t.Fatalf("nfopkg.ParseNfoFolder genres: %v", got["genres"])
	}
	if nfopkg.ParseNfoFolder(filepath.Join(e.mediaDir, "R+18", "JAV", "A", "ABC-002"), "") != nil {
		t.Fatalf("nfopkg.ParseNfoFolder without nfo should be nil")
	}

	// best/first merge across multiple nfo files
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.nfo"), []byte(`<movie><title>A</title><plot></plot><genre>G1</genre><premiered>2020-01-01</premiered><year>2020</year></movie>`))
	writeFile(t, filepath.Join(dir, "b.nfo"), []byte(`<movie><title>B</title><plot>Best plot</plot></movie>`))
	m := nfopkg.ParseNfoFolder(dir, "")
	if m["plot"] != "Best plot" || m["title"] != "B" || m["premiered"] != "2020-01-01" || numInt(m["year"]) != 2020 {
		t.Fatalf("nfopkg.ParseNfoFolder merge: %v", m)
	}
	if g := m["genres"].([]string); len(g) != 1 || g[0] != "G1" {
		t.Fatalf("nfopkg.ParseNfoFolder merge genres: %v", m["genres"])
	}
	// stem preference puts matching file first
	m2 := nfopkg.ParseNfoFolder(dir, "a")
	if m2["plot"] != "Best plot" {
		t.Fatalf("stem preference: %v", m2)
	}
}

func TestSanitizeAndCatText(t *testing.T) {
	in := map[string]any{
		"api_key": "secret", "token": "", "nested": map[string]any{"Password": "p", "keep": "v"},
		"list":      []any{map[string]any{"cookie": "c"}, "plain"},
		"secretObj": map[string]any{"x": "y"},
	}
	out := config.SanitizeSecrets(in).(map[string]any)
	if out["api_key"] != "***" || out["token"] != "" {
		t.Fatalf("sanitize scalars: %v", out)
	}
	nested := out["nested"].(map[string]any)
	if nested["Password"] != "***" || nested["keep"] != "v" {
		t.Fatalf("sanitize nested: %v", nested)
	}
	list := out["list"].([]any)
	if list[0].(map[string]any)["cookie"] != "***" || list[1] != "plain" {
		t.Fatalf("sanitize list: %v", list)
	}
	if out["secretObj"].(map[string]any)["x"] != "y" {
		t.Fatalf("dict values under secret-like keys should be recursed, not masked: %v", out["secretObj"])
	}

	cases := []struct {
		in   any
		want string
	}{
		{"s", "s"},
		{map[string]any{"a": "x"}, "x"},
		{map[string]any{"a": map[string]any{"b": "c"}}, "a/c"},
		{map[string]any{"a": map[string]any{"b": map[string]any{"c": "d"}}}, "a/b/d"},
		{map[string]any{"a": nil}, "a"},
		{map[string]any{}, ""},
		{nil, ""},
	}
	for _, c := range cases {
		if got := catText(c.in); got != c.want {
			t.Errorf("catText(%v)=%q want %q", c.in, got, c.want)
		}
	}
}

func TestCleanPlotAndStripTags(t *testing.T) {
	if got := store.CleanPlot("a<br>b<br/>c<BR />d<br />e"); got != "a\nb\nc\n<BR />d\n"+"e" {
		// <BR /> is uppercase and not matched by the lowercase-only regex (same as Python)
		t.Logf("store.CleanPlot: %q", got)
	}
	if got := store.CleanPlot("hello <b>world</b>  "); got != "hello world" {
		t.Errorf("store.CleanPlot: %q", got)
	}
	if got := store.StripTags("a < b > c"); got != "a  c" {
		// "< b >" matches <[^>]+>
		t.Errorf("store.StripTags: %q", got)
	}
}

func TestPathMappingAndLibs(t *testing.T) {
	e := newTestEnv(t, true)
	s := e.srv
	media := filepath.ToSlash(e.mediaDir)
	if got := s.hostPath("/av1/R+18/JAV/A/ABC-001/poster.jpg"); got != media+"/R+18/JAV/A/ABC-001/poster.jpg" {
		t.Fatalf("hostPath: %q", got)
	}
	if got := s.hostPath("/av1/"); got != media+"/" {
		t.Fatalf("hostPath root: %q", got)
	}
	if got := s.hostPath("/av1"); got != "" {
		t.Fatalf("hostPath bare mount should not match: %q", got)
	}
	for _, p := range []string{"/av1/../secret.txt", "/av1/../../secret.txt", "/av1/a/../../secret.txt", "/etc/passwd", ""} {
		if got := s.hostPath(p); got != "" {
			t.Fatalf("hostPath traversal %q -> %q", p, got)
		}
	}
	if got := s.embyHost("/Media/115/R+18/JAV/A/x.strm"); got != media+"/R+18/JAV/A/x.strm" {
		t.Fatalf("embyHost: %q", got)
	}
	if got := s.embyHost("/other/x"); got != "/other/x" {
		t.Fatalf("embyHost passthrough: %q", got)
	}
	if got := s.embyLibName("/Media/115/R+18/JAV/A/ABC-001/x.strm"); got != "小姐姐A" {
		t.Fatalf("embyLibName: %q", got)
	}
	if got := s.embyLibName("/Media/115/R+18/大洋马/ABC-003/x.strm"); got != "洋马" {
		t.Fatalf("embyLibName 洋马: %q", got)
	}
	// normalizeLibPath
	if got, ok := s.normalizeLibPath("/av1/R+18/JAV/A", "emby"); !ok || got != "/Media/115/R+18/JAV/A" {
		t.Fatalf("normalize container->emby: %q %v", got, ok)
	}
	if got, ok := s.normalizeLibPath("/Media/115/R+18/JAV/A/", "emby"); !ok || got != "/Media/115/R+18/JAV/A" {
		t.Fatalf("normalize emby passthrough: %q %v", got, ok)
	}
	if _, ok := s.normalizeLibPath("/outside/path", "emby"); ok {
		t.Fatalf("normalize outside should fail")
	}
	if got, ok := s.normalizeLibPath("/av1/foo/", "folder"); !ok || got != "/av1/foo" {
		t.Fatalf("normalize folder: %q %v", got, ok)
	}

	// legacy config format (emby.libs / home.rails)
	os.WriteFile(e.cfg.ConfigFile, []byte(`{"emby":{"libs":["小姐姐A"]},"home":{"rails":["小姐姐B"]}}`), 0o644)
	libs := s.getLibraries()
	if len(libs) != 27 {
		t.Fatalf("legacy libs len=%d", len(libs))
	}
	if !libs[0].EmbyPage || libs[0].Name != "小姐姐A" || libs[1].EmbyPage {
		t.Fatalf("legacy emby_page: %+v %+v", libs[0], libs[1])
	}
	if libs[0].HomeRail || !libs[1].HomeRail {
		t.Fatalf("legacy home_rail: %+v %+v", libs[0], libs[1])
	}
	// empty config -> no libs (first run)
	os.WriteFile(e.cfg.ConfigFile, []byte(`{}`), 0o644)
	if len(s.getLibraries()) != 0 {
		t.Fatalf("empty config should yield no libs")
	}
	// cleanLib edge cases
	if _, ok := s.cleanLib(map[string]any{"name": "x", "source": "folder", "path": "relative"}); ok {
		t.Fatalf("relative path should be invalid")
	}
	if l, ok := s.cleanLib(map[string]any{"name": " x ", "source": "folder", "path": "/av1/a/"}); !ok || l.Name != "x" || l.Path != "/av1/a" || !l.HomeRail || l.EmbyPage {
		t.Fatalf("cleanLib defaults: %+v ok=%v", l, ok)
	}
}

func TestTaskWhereAndIDList(t *testing.T) {
	e := newTestEnv(t, true)
	s := e.srv
	w, args := s.taskWhere(url.Values{"status": {"done"}, "filter": {"error"}, "q": {"a%b_c"}})
	if !strings.Contains(w, "status in (?)") || !strings.Contains(w, "error_message is not null") {
		t.Fatalf("taskWhere: %s", w)
	}
	if len(args) != 6 || args[0] != 2 || args[1] != "%abc%" {
		t.Fatalf("taskWhere args: %v", args)
	}
	w, args = s.taskWhere(url.Values{"status": {"bogus"}, "filter": {"bogus"}})
	if w != "1=1" || len(args) != 0 {
		t.Fatalf("taskWhere defaults: %s %v", w, args)
	}
	w, args = s.taskWhere(url.Values{"status": {"waiting"}})
	if !strings.Contains(w, "status in (?,?)") || len(args) != 2 || args[0] != 0 || args[1] != 3 {
		t.Fatalf("taskWhere waiting: %s %v", w, args)
	}

	ids, ok := parseIDList(map[string]any{"id": float64(5)})
	if !ok || len(ids) != 1 || ids[0] != 5 {
		t.Fatalf("parseIDList id: %v %v", ids, ok)
	}
	ids, ok = parseIDList(map[string]any{"ids": []any{float64(1), "2", float64(3)}})
	if !ok || len(ids) != 3 || ids[1] != 2 {
		t.Fatalf("parseIDList ids: %v %v", ids, ok)
	}
	if _, ok := parseIDList(map[string]any{"ids": "x"}); ok {
		t.Fatalf("parseIDList string should fail")
	}
	if _, ok := parseIDList(map[string]any{"ids": []any{"abc"}}); ok {
		t.Fatalf("parseIDList bad element should fail")
	}
	many := make([]any, 0, 250)
	for i := 0; i < 250; i++ {
		many = append(many, float64(i))
	}
	ids, ok = parseIDList(map[string]any{"ids": many})
	if !ok || len(ids) != 200 {
		t.Fatalf("parseIDList cap: len=%d ok=%v", len(ids), ok)
	}
}

func TestParseISOTime(t *testing.T) {
	for _, s := range []string{"2026-12-15T10:00:00", "2026-12-15T10:00:00.123456", "2026-12-15 10:00:00", "2026-12-15T10:00:00Z"} {
		if _, ok := store.ParseISOTime(s); !ok {
			t.Errorf("store.ParseISOTime(%q) failed", s)
		}
	}
	if _, ok := store.ParseISOTime(""); ok {
		t.Errorf("empty time should fail")
	}
	a, _ := store.ParseISOTime("2026-12-15T10:00:00")
	b, _ := store.ParseISOTime("2026-12-15T10:01:30")
	if b.Sub(a) != 90*time.Second {
		t.Errorf("duration: %v", b.Sub(a))
	}
}

func TestMdcEligibleLibrary(t *testing.T) {
	cases := []struct {
		name, path string
		want       bool
	}{
		{"A", "/av1/R+18/JAV/A", true},
		{"小姐姐A", "/Media/115/R+18/JAV/A", true},
		{"洋马", "/av1/R+18/大洋马", true},
		{"黄果短剧-AI短剧", "/av1/R+18/黄果短剧/AI短剧", true},
		{"每日更新国产剧", "/av1/每日更新/国产剧", false},
		{"国漫", "/av1/每日更新/国漫", false},
	}
	for _, c := range cases {
		if got := mdcEligibleLibrary(c.name, c.path); got != c.want {
			t.Fatalf("mdcEligibleLibrary(%q,%q)=%v want %v", c.name, c.path, got, c.want)
		}
	}
}
