package server

import "mma/internal/media"

// Subtitle conversion lives in internal/media; keep thin aliases for callers.
func subtitleToVTT(path string) ([]byte, error) { return media.SubtitleToVTT(path) }
