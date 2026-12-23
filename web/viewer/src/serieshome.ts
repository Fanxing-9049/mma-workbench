import { $, esc } from "../../shared/src/index";
import {
  seriesSeasonLabel, seriesBaseName, seriesThumb, seriesSeasonRoute,
  seriesEpisodeRoute, seriesPct, seriesEpisodeCard, seriesRail, bindSeriesRails,
} from "./serieshelpers";
import { seriesBindActions } from "./seriesactions";
import { seriesBindNav } from "./seriesnav";
import { mountHero, adaptPoster, bindShotLightbox, shotGalleryHtml } from "./detailmedia";

export function renderSeriesHome(d, groups, r, shots, rerender){
  const c = $("content");
  const vs = d.versions || [];
  const cur = vs.find(v => !v.played && seriesPct(v) > 0) || vs.find(v => v.current) || vs[0] || {};
  const allTags = [...(d.genres || []), ...(d.tags || [])].filter(Boolean);
  const uniq = a => a.filter((x, i) => x && a.indexOf(x) === i);
  const tags = uniq(allTags).slice(0, 8);
  const partMode = !!d.part_mode;
  const seasonCount = groups.filter(g => g.season > 0).length;
  const meta = [d.year, d.lib, (!partMode && seasonCount) ? "共" + seasonCount + "季" : "", vs.length ? vs.length + (partMode ? "段" : "集") : ""].filter(Boolean);
  const hero = d.backdrop || d.poster || "";
  const unwatched = vs.filter(v => !v.played);
  const rowTitle = unwatched.length ? "尚未观看" : "全部已看";
  const row = (unwatched.length ? unwatched : vs).slice(0, 12);
  const curPct = seriesPct(cur);
  const curRoute = cur.episode !== undefined ? seriesEpisodeRoute(d.id, cur) : "";
  const curHtml = cur && cur.label ? `<div class="se-current" ${curRoute ? `data-se-route="${esc(curRoute)}"` : ""}>
    <div class="se-current-img"><img src="${esc(seriesThumb(d, cur))}" alt="" loading="lazy" data-fb="${esc(d.backdrop || d.poster || "")}" onerror="if(this.dataset.fb){this.onerror=null;this.src=this.dataset.fb}else{this.style.visibility='hidden'}"></div>
    <div class="se-current-info">
      <div class="se-current-k">${partMode ? "当前分段" : "当前集"} · ${esc(cur.episode_code || cur.label)}${(!cur.played && curPct > 0) ? " · 已看 " + curPct + "%" : ""}</div>
      <div class="se-current-t">${esc(cur.label || "")}</div>
      <div class="se-current-f">${esc(seriesBaseName(cur.file))}</div>
      <div class="se-current-p">${esc(d.plot || "暂无简介")}</div>
    </div>
  </div>` : "";
  c.innerHTML = `<div class="se-wrap">
    <div class="se-hero"><div class="se-hero-imgs" id="seHero"></div>
      <div class="se-top"><button class="se-back" type="button" data-se-back aria-label="返回">‹</button><span class="se-crumb">${esc(d.lib || "媒体库")} / ${esc(d.name || "")}</span></div>
    </div>
    <div class="se-inner">
      <div class="se-main">
        <img class="se-poster" src="${esc(d.poster || "")}" alt="" onerror="this.style.visibility='hidden'">
        <div class="se-info">
          <span class="se-kicker">${esc(d.lib || "剧集")}</span>
          <h1>${esc(d.name || "")}</h1>
          <div class="se-meta">${meta.map(x => `<span>${esc(x)}</span>`).join("")}</div>
          ${tags.length ? `<div class="se-tags">${tags.map(t => `<span>${esc(t)}</span>`).join("")}</div>` : ""}
          <div class="se-actions">
            <button class="se-btn primary" type="button" data-se-play="${esc(cur.file || "")}">▶ 播放</button>
            <button class="se-btn" type="button" data-se-watched>○ 标为已看</button>
            <button class="se-btn" type="button" data-se-fav>＋ 收藏</button>
          </div>
          <p class="se-plot">${esc(d.plot || "暂无简介")}</p>
        </div>
      </div>
      ${curHtml}
      <div class="se-section">
        <h2>${rowTitle} <small>${unwatched.length ? "共 " + unwatched.length + (partMode ? " 段未看" : " 集未看") : "共 " + vs.length + (partMode ? " 段" : " 集")}</small></h2>
        ${seriesRail(row.map(v => seriesEpisodeCard(d, v, v === cur)).join("") || '<div class="empty">没有剧集</div>')}
      </div>
      ${shotGalleryHtml(shots) ? `<div class="se-section"><h2>剧照 <small>${shots.length} 张</small></h2>${shotGalleryHtml(shots)}</div>` : ""}
      ${partMode ? "" : `<div class="se-section">
        <h2>全部剧季 <small>共 ${groups.length} 季</small></h2>
        ${seriesRail(groups.map(g => `<button type="button" class="se-season" data-se-route="${esc(seriesSeasonRoute(d.id, g.season))}">
          <div class="se-season-img"><img src="${esc(d.poster || "")}" alt="" loading="lazy"><span class="se-badge">${g.versions.length}</span></div>
          <div class="se-season-title">${esc(seriesSeasonLabel(g.season))}</div>
          <div class="se-season-sub">${g.versions.length} 集</div>
        </button>`).join(""))}
      </div>`}
    </div>
  </div>`;
  seriesBindActions(d, c, rerender);
  seriesBindNav(d, c, r, rerender);
  bindSeriesRails(c);
  mountHero(c.querySelector("#seHero"), d, shots, hero);
  adaptPoster(c.querySelector(".se-poster"));
  bindShotLightbox(c);
}
