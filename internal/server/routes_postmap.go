package server

import "net/http"

var postRoutes = map[string]func(*Server, http.ResponseWriter, *http.Request){
	"/api/login":                (*Server).handleLogin,
	"/api/logout":               (*Server).handleLogout,
	"/api/me/password":          (*Server).handleChangePW,
	"/api/libs":                 (*Server).handleLibsPost,
	"/api/features":             (*Server).handleFeaturesPost,
	"/api/action":               (*Server).handleAction,
	"/api/emby/action":          (*Server).handleEmbyAction,
	"/api/emby/progress":        (*Server).handleEmbyProgress,
	"/api/catalog/rescan":       (*Server).handleCatalogRescan,
	"/api/catalog/watch":        (*Server).handleCatalogWatch,
	"/api/system-config":        (*Server).handleSystemConfig,
	"/api/libs/reorder":         (*Server).handleLibsReorder,
	"/api/notify/test":          (*Server).handleNotifyTest,
	"/api/webhook/test":         (*Server).handleWebhookTest,
	"/api/webhook/retry":        (*Server).handleWebhookRetry,
	"/api/webhook/inbound":      (*Server).handleWebhookInbound,
	"/api/notify/import-emby":   (*Server).handleNotifyImportEmby,
	"/api/notifications":        (*Server).handleNotifications,
	"/api/gaps/batch/restart":   (*Server).handleGapBatchRestart,
	"/api/gaps/batch/episodes":  (*Server).handleGapBatchEpisodes,
	"/api/gaps/batch/tmdb":      (*Server).handleGapBatchTmdb,
	"/api/item/scrape":          (*Server).handleItemScrape,
	"/api/item/scrape/episodes": (*Server).handleItemScrapeEpisodes,
}
