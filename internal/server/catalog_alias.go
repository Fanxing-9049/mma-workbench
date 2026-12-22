package server

import (
	"database/sql"
	"mma/internal/access"

	"mma/internal/catalog"
)

// Thin aliases over internal/catalog so existing server call sites stay put.
const (
	catalogSchemaBase     = catalog.SchemaBase
	catalogSchemaFTS      = catalog.SchemaFTS
	catalogFtsVersion     = catalog.FtsVersion
	catalogDerivedVersion = catalog.DerivedVersion
)

func catalogSeriesKey(title, relDir string) string { return catalog.SeriesKey(title, relDir) }

func catalogSeriesTitle(title, relDir string) string { return catalog.SeriesTitle(title, relDir) }

func catalogSeriesKeyForItem(title, relDir string) string {
	return catalog.SeriesKeyForItem(title, relDir)
}

func isSeasonFolderName(s string) bool { return catalog.IsSeasonFolderName(s) }

func catalogFolderSeason(p string) (int, bool) { return catalog.FolderSeason(p) }

func catalogSeasonRank(s string) int { return catalog.SeasonRank(s) }

func catalogEpisodeInfo(p string) (int, int, bool) { return catalog.EpisodeInfo(p) }

func catalogEpisodeInfoLoose(p string) (int, int, bool) { return catalog.EpisodeInfoLoose(p) }

func catalogTableHasColumn(db *sql.DB, table, col string) (bool, error) {
	return catalog.TableHasColumn(db, table, col)
}

func catalogAddColumn(db *sql.DB, table, col, decl string) error {
	return catalog.AddColumn(db, table, col, decl)
}

func ensureCatalogV2Schema(db *sql.DB) error { return catalog.EnsureV2Schema(db) }

func backfillCatalogDerived(db *sql.DB) error { return catalog.BackfillDerived(db) }

func catalogHashID(libName, relDir string) string { return catalog.HashID(libName, relDir) }

func queryMapsDB(db *sql.DB, q string, args ...any) []map[string]any {
	return catalog.QueryMaps(db, q, args...)
}

func mapInt64(m map[string]any, k string) (int64, bool) { return catalog.MapInt64(m, k) }

func mapInt64Must(m map[string]any, k string) int64 { return catalog.MapInt64Must(m, k) }

func mapStr(m map[string]any, k string) string { return catalog.MapStr(m, k) }

func appendAllowedLibFilter(where []string, args []any, col string, allowed map[string]bool) ([]string, []any) {
	return access.AppendLibFilter(where, args, col, allowed)
}
