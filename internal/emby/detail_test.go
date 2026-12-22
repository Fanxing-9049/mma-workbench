package emby

import "testing"

func TestDetailFieldsFor(t *testing.T) {
	row := map[string]any{"Name": "", "Overview": "", "ProductionYear": float64(0), "PremiereDate": int64(1700000000)}
	nfo := map[string]any{"title": "NFO标题", "plot": "", "outline": "大纲", "year": "2024", "premiered": "2024-01-02"}
	df := DetailFieldsFor(row, nfo)
	if df.Name != "NFO标题" || df.Plot != "大纲" || df.Year != "2024" {
		t.Fatalf("df=%+v", df)
	}
	if df.Premiere != "2023-11-14" && df.Premiere != "2023-11-15" {
		t.Fatalf("premiere=%q", df.Premiere)
	}
	// Row values win when present.
	row2 := map[string]any{"Name": "行名", "Overview": "行简介", "ProductionYear": float64(2020)}
	df2 := DetailFieldsFor(row2, map[string]any{"title": "x", "plot": "y", "premiered": "2019-09-09"})
	if df2.Name != "行名" || df2.Plot != "行简介" || df2.Year != float64(2020) || df2.Premiere != "2019-09-09" {
		t.Fatalf("df2=%+v", df2)
	}
	// Non-digit NFO year is dropped; missing everything yields empty strings.
	df3 := DetailFieldsFor(map[string]any{}, map[string]any{"year": "20xx"})
	if df3.Year != "" || df3.Name != "" || df3.Premiere != "" {
		t.Fatalf("df3=%+v", df3)
	}
}
