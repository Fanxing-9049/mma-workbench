import { describe, expect, it } from "vitest";
import {
  seriesBaseName,
  seriesEpActs,
  seriesEpisodeRoute,
  seriesFileMeta,
  seriesGroups,
  seriesPct,
  seriesSeasonLabel,
  seriesSeasonRoute,
  seriesThumb,
} from "./serieshelpers";

describe("series helpers", () => {
  it("labels seasons including specials", () => {
    expect(seriesSeasonLabel(0)).toBe("特别篇");
    expect(seriesSeasonLabel(2)).toBe("第2季");
    expect(seriesBaseName("/media/a/b.mkv")).toBe("b.mkv");
    expect(seriesBaseName(null)).toBe("");
  });

  it("groups versions by season with specials last", () => {
    const groups = seriesGroups({
      versions: [
        { season: 2, id: 2 },
        { season: 0, id: 0 },
        { season: 1, id: 1 },
        { season: 1, id: 3 },
      ],
    });
    expect(groups.map(g => g.season)).toEqual([1, 2, 0]);
    expect(groups[0].versions.map(v => v.id)).toEqual([1, 3]);
  });

  it("picks episode thumb before version poster and fallback", () => {
    const d = { id: "a b", episode_mode: true, backdrop: "/bd.jpg", poster: "/p.jpg" };
    expect(seriesThumb(d, { file_id: "f 1" })).toBe("/api/emby/epthumb?id=a%20b&fid=f%201");
    expect(seriesThumb(d, { poster: "/v.jpg", poster_scope: "version" })).toBe("/v.jpg");
    expect(seriesThumb(d, {})).toBe("/bd.jpg");
    expect(seriesThumb({ poster: "/only.jpg" }, {})).toBe("/only.jpg");
  });

  it("formats file metadata", () => {
    expect(seriesFileMeta({ width: 1920, height: 1080, size: 1536, kind: "mkv", extZh: true }))
      .toBe("1920×1080 · 1.5 KB · MKV · 外挂字幕");
    expect(seriesFileMeta({})).toBe("");
  });

  it("builds encoded routes", () => {
    expect(seriesSeasonRoute("id/1", 2)).toBe("#/movie/id%2F1/season/2");
    expect(seriesEpisodeRoute("x", { season: 1, episode: 3 })).toBe("#/movie/x/episode/1/3");
  });

  it("clamps progress percentages", () => {
    expect(seriesPct({ progress_pct: 150 })).toBe(100);
    expect(seriesPct({ progress_pct: -1 })).toBe(0);
    expect(seriesPct({ progress_pct: "abc" })).toBe(0);
  });

  it("escapes file ids in episode actions", () => {
    const html = seriesEpActs({ file_id: `a"b`, played: true, favorite: false });
    expect(html).toContain(`data-se-file-id="a&quot;b"`);
    expect(html).toContain("取消已看");
    expect(html).toContain("收藏");
  });
});
