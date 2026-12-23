package server

import (
	"mma/internal/gaps"
	"mma/internal/mdc"
)

// 查缺补漏工作台：服务实现位于 internal/gaps，这里只保留 Server 适配。

// gapRelFromTarget 从 MDC target_path 推出 catalog 的 rel_dir。
func gapRelFromTarget(tp string) string { return mdc.RelFromTarget(tp) }

func (s *Server) gapCacheClear() { s.gaps.CacheClear() }

func (s *Server) gapCacheClearDeferred() { s.gaps.CacheClearDeferred() }

func (s *Server) gapStats(force bool) map[string]any { return s.gaps.Stats(force) }

func (s *Server) gapItems(lib, filter, term string, page, size int) map[string]any {
	return s.gaps.Items(lib, filter, term, page, size)
}

func (s *Server) gapStartBatch(lib, filter, q string, limit int, dryRun bool) (gaps.BatchJob, int, string) {
	return s.gaps.StartBatch(lib, filter, q, limit, dryRun)
}
