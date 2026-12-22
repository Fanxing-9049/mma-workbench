package emby

import (
	"net/url"
	"strings"

	"mma/internal/catalog"
	"mma/internal/store"
)

// Filters maps the Emby /Items "filter" query value to its SQL predicate.
var Filters = map[string]string{
	"any":      "(Overview is null or Overview = '' or Images is null or Images = '' or Images not like '%Primary%')",
	"overview": "(Overview is null or Overview = '')",
	"poster":   "(Images is null or Images = '' or Images not like '%Primary%')",
	"all":      "1=1",
}

// ListQuery is the parsed query of GET /emby/Items.
type ListQuery struct {
	Lib, Filter, Term string
	Page, Size        int
}

// ParseListQuery parses lib/filter/q/page/size, defaulting unknown filters to
// "any", page to 1 (clamped 1..100000) and size to 24 (clamped 1..60).
func ParseListQuery(q url.Values) ListQuery {
	lq := ListQuery{
		Lib:    strings.TrimSpace(q.Get("lib")),
		Filter: q.Get("filter"),
		Term:   strings.TrimSpace(q.Get("q")),
		Page:   store.ParseClampedInt(q.Get("page"), 1, 1, 100000),
		Size:   store.ParseClampedInt(q.Get("size"), 24, 1, 60),
	}
	if lq.Filter == "" {
		lq.Filter = "any"
	}
	if _, ok := Filters[lq.Filter]; !ok {
		lq.Filter = "any"
	}
	return lq
}

// ListItem builds one GET /emby/Items row payload from an Emby MediaItems row.
func ListItem(row map[string]any, lib, folder string, mdcID any, mdcNumber string, hasNfo, hasPosterFile bool) map[string]any {
	id := catalog.MapStr(row, "Id")
	path := catalog.MapStr(row, "Path")
	img := catalog.MapStr(row, "Images")
	overview := catalog.MapStr(row, "Overview")
	return map[string]any{
		"id": id, "name": catalog.MapStr(row, "Name"), "path": path, "folder": folder,
		"lib":          lib,
		"has_poster":   strings.Contains(img, "Primary"),
		"has_overview": strings.TrimSpace(overview) != "",
		"has_nfo":      hasNfo, "has_poster_file": hasPosterFile,
		"mdc_id": mdcID, "mdc_number": mdcNumber,
		"poster": "/api/emby/poster?id=" + id,
	}
}
