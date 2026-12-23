import { $, esc, fmtBytes } from "../../shared/src/index";
import {
  seriesSeasonLabel, seriesBaseName, seriesThumb, seriesPct, seriesEpisodeCard, seriesRail, bindSeriesRails,
} from "./serieshelpers";
import { seriesBindNav } from "./seriesnav";
import { mountHero } from "./detailmedia";

export function renderSeriesEpisode(d, groups, r, shots, rerender){
  const c = $("content");
  let g = groups.find(x => x.season === r.season) || groups[0];
  if (!g){ location.hash = "#/movie/" + encodeURIComponent(d.id); return; }
  let idx = g.versions.findIndex(v => Number(v.episode) === Number(r.episode));
  if (idx < 0) idx = 0;
  const v = g.versions[idx] || {};
  const partMode = !!d.part_mode;
  const seasonName = partMode ? "分段" : seriesSeasonLabel(g.season);
  const hero = d.backdrop || d.poster || seriesThumb(d, v) || "";
  const more = g.versions.map(x => seriesEpisodeCard(d, x, x === v)).join("");
  const epPct = seriesPct(v);
  const epPlayLabel = (!v.played && epPct > 0) ? "▶ 继续播放 " + epPct + "%" : "▶ 播放";
  c.innerHTML = `<div class="se-wrap">
    <div class="se-hero"><div class="se-hero-imgs" id="seHero"></div>
      <div class="se-top"><button class="se-back" type="button" ${partMode ? "data-se-back" : `data-se-back-season="${Number(g.season)}"`} aria-label="返回">‹</button><span class="se-crumb">${esc(d.name || "")}${partMode ? " / " + esc(v.label || "") : " / " + esc(seasonName) + " / " + esc(v.label || "")}</span></div>
    </div>
    <div class="se-inner">
      <div class="se-info">
        <span class="se-kicker">${partMode ? "分段 · " + esc(v.label || "") : esc(seasonName) + (v.episode_code ? " · " + esc(v.episode_code) : "")}</span>
        <h1>${esc(v.episode_title || v.label || v.episode_code || (partMode ? "分段" : "剧集"))}</h1>
        <div class="se-meta"><span>${esc(d.name || "")}</span>${d.year ? `<span>${esc(d.year)}</span>` : ""}${v.episode_code ? `<span>${esc(v.episode_code)}</span>` : ""}${partMode ? `<span>${esc(v.label || "")}</span>` : ""}${v.played ? `<span>已看</span>` : ((!v.played && epPct > 0) ? `<span>已看 ${epPct}%</span>` : "")}</div>
        <div class="se-actions">
          <button class="se-btn primary" type="button" data-se-play="${esc(v.file || "")}">${epPlayLabel}</button>
          <button class="se-btn ${v.played ? "on" : ""}" type="button" data-se-file-act="played" data-se-file-id="${esc(String(v.file_id || ""))}">${v.played ? "✓ 已看" : "○ 标为已看"}</button>
          <button class="se-btn ${v.favorite ? "on" : ""}" type="button" data-se-file-act="favorite" data-se-file-id="${esc(String(v.file_id || ""))}">${v.favorite ? "♥ 已收藏" : "♡ 收藏"}</button>
          <button class="se-btn" type="button" ${partMode ? "data-se-back" : `data-se-back-season="${Number(g.season)}"`}>‹ 返回${partMode ? "" : esc(seasonName)}</button>
        </div>
      </div>
      <div class="se-ep-detail">
        <div>
          <div class="se-section" style="margin-top:0"><h2>剧情简介</h2><p class="se-ep-plot">${esc(v.plot || d.plot || "暂无简介")}</p></div>
        </div>
        <div class="se-info-card">
          <h3>媒体源信息</h3>
          <dl class="se-info-grid">
            <dt>文件</dt><dd>${esc(seriesBaseName(v.file))}</dd>
            <dt>大小</dt><dd>${v.size ? fmtBytes(v.size) : "—"}</dd>
            <dt>分辨率</dt><dd>${v.width && v.height ? esc(v.width + "×" + v.height) : "—"}</dd>
            <dt>类型</dt><dd>${esc(String(v.kind || "").toUpperCase() || "—")}</dd>
            <dt>字幕</dt><dd>${v.extZh ? "外挂字幕" : "—"}</dd>
            <dt>路径</dt><dd>${esc(v.folder || "")}</dd>
          </dl>
        </div>
      </div>
      <div class="se-section">
        <h2>${partMode ? "更多分段" : "更多来自：" + esc(seasonName)} <small>${g.versions.length} ${partMode ? "段" : "集"}</small></h2>
        ${seriesRail(more)}
      </div>
    </div>
  </div>`;
  seriesBindNav(d, c, r, rerender);
  bindSeriesRails(c);
  mountHero(c.querySelector("#seHero"), d, shots, hero);
}
