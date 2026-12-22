package server

import "mma/internal/scanner"

type catalogSubFile = scanner.SubFile

func isCatalogExtraDir(name string) bool { return scanner.IsExtraDir(name) }

func isSubtitleFile(name string) bool { return scanner.IsSubtitleFile(name) }

func subLangOf(s string) string { return scanner.SubLangOf(s) }

func subLabelOf(stem, subName string) string { return scanner.SubLabelOf(stem, subName) }

func catalogListSubs(videoPath string) []catalogSubFile { return scanner.ListSubs(videoPath) }

func findNfoFile(folder string) string { return scanner.FindNfoFile(folder) }

func parsePremiereValue(v any) int64 { return scanner.ParsePremiereValue(v) }

func dirHasVideo(dir string) bool { return scanner.DirHasVideo(dir) }
