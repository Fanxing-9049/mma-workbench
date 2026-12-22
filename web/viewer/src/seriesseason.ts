// @ts-nocheck
import { $, esc } from "../../shared/src/index";
import {
  seriesSeasonLabel, seriesBaseName, seriesThumb, seriesFileMeta,
  seriesEpisodeRoute, seriesPct, seriesEpActs,
} from "./serieshelpers";
import { seriesBindNav } from "./seriesnav";
import { mountHero, adaptPoster } from "./detailmedia";

export function renderSeriesSeason(d, groups, r, shots, rerender){
  const c = $("content");
  const g = groups.find(x => x.season === r.season);
  if (!g){ location.hash = "#/movie/" + encodeURIComponent(d.id); return; }
  const seasonName = seriesSeasonLabel(g.season);
  const first = g.versions[0] || {};
  const hero = d.backdrop || d.poster || "";
  c.innerHTML = `<div class="se-wrap">
    <div class="se-hero"><div class="se-hero-imgs" id="seHero"></div>
      <div class="se-top"><button class="se-back" type="button" data-se-back aria-label="返回">‹</button><span class="se-crumb">${esc(d.name || "")} / ${esc(seasonName)}</span></div>
    </div>
    <div class="se-inner">
      <div class="se-main">
        <img class="se-poster" src="${esc(d.poster || "")}" alt="" onerror="this.style.visibility='hidden'">
        <div class="se-info">
          <span class="se-kicker">${esc(d.lib || "剧集")}</span>
          <h1>${esc(d.name || "")}</h1>
          <div class="se-meta"><span>${esc(seasonName)}</span><span>${g.versions.length} 集</span>${d.year ? `<span>${esc(d.year)}</span>` : ""}</div>
          <div class="se-actions">
            <button class="se-btn primary" type="button" data-se-play="${esc(first.file || "")}">▶ 播放本季</button>
            <button class="se-btn" type="button" data-se-back>‹ 剧集详情</button>
          </div>
          <p class="se-plot">${esc(d.plot || "暂无简介")}</p>
        </div>
      </div>
      <div class="se-section">
        <h2>${esc(seasonName)} · 全部剧集 <small>${g.versions.length} 集</small></h2>
        <div class="se-ep-list">${g.versions.map(v => {
          const pct = seriesPct(v);
          return `<div class="se-ep-row" role="button" tabindex="0" data-se-route="${esc(seriesEpisodeRoute(d.id, v))}">
          <div class="se-ep-thumb"><img src="${esc(seriesThumb(d, v))}" alt="" loading="lazy" data-fb="${esc(d.backdrop || d.poster || "")}" onerror="if(this.dataset.fb){this.onerror=null;this.src=this.dataset.fb}else{this.style.visibility='hidden'}"></div>
          <div class="se-ep-main">
            <div class="se-ep-title">${v.episode_code ? `<span class="se-ep-code">${esc(v.episode_code)}</span>` : ""}<span>${esc(v.episode_title || v.label || "剧集")}</span>${v.episode_title && v.label ? `<span class="se-ep-label">${esc(v.label)}</span>` : ""}${v.played ? `<span class="se-ep-seen">已看</span>` : ""}</div>
            <div class="se-ep-file">${esc(seriesBaseName(v.file))}</div>
            <div class="se-ep-meta">${esc(seriesFileMeta(v) || "—")}${(!v.played && pct > 0) ? " · 已看 " + pct + "%" : ""}</div>
            ${v.plot ? `<div class="se-ep-plotline">${esc(v.plot)}</div>` : ""}
            ${(!v.played && pct > 0) ? `<div class="se-ep-prog"><i style="width:${pct}%"></i></div>` : ""}
          </div>
          <div class="se-ep-acts">${seriesEpActs(v)}</div>
        </div>`;
        }).join("")}</div>
      </div>
    </div>
  </div>`;
  seriesBindNav(d, c, r, rerender);
  mountHero(c.querySelector("#seHero"), d, shots, hero);
  adaptPoster(c.querySelector(".se-poster"));
}
