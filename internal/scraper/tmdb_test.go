package scraper

import (
	"strings"
	"testing"
)

func TestPickResultAndCandidates(t *testing.T) {
	res := []TMDBSearchResult{
		{ID: 1, Title: "别的片子", ReleaseDate: "2024-01-01", VoteCount: 500},
		{ID: 2, Title: "仙逆", ReleaseDate: "2023-09-25", VoteCount: 120},
	}
	hit := PickResult(res, "仙逆", 2023)
	if hit == nil || hit.ID != 2 {
		t.Fatalf("expected id 2, got %#v", hit)
	}
	if hit := PickResult(res, "完全不相关的名字", 2020); hit != nil {
		t.Fatalf("expected no match, got %#v", hit)
	}
	cands := SearchCandidates("测试剧集A", "测试剧集A (2024)/Season 1")
	if len(cands) == 0 || cands[0] != "测试剧集A" {
		t.Fatalf("candidates: %v", cands)
	}
	for _, c := range cands {
		if strings.Contains(strings.ToLower(c), "season") {
			t.Fatalf("season folder leaked into candidates: %v", cands)
		}
	}
	if YearOf("测试 (2024)") != 2024 {
		t.Fatalf("year parse failed")
	}
}
