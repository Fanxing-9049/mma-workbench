// @ts-nocheck
import { $, esc, fmtBytes } from "../../shared/src/index";
import {
  seriesSeasonLabel, seriesBaseName, seriesGroups, seriesThumb, seriesFileMeta,
  seriesSeasonRoute, seriesEpisodeRoute, seriesBindActions, seriesBindNav,
  seriesPct, seriesEpActs, seriesEpisodeCard, setSeriesState,
} from "./seriesdetail";

export function renderSeriesRoute(d, shots, r){
  setSeriesState({ d, r });
  const groups = seriesGroups(d);
  if (r.view === "season") return renderSeriesSeason(d, groups, r, shots);
  if (r.view === "episode") return renderSeriesEpisode(d, groups, r, shots);
  return renderSeriesHome(d, groups, r, shots);
}
function renderSeriesHome(d, groups, r, shots){
  const c = $("content");
  const vs = d.versions || [];
  const cur = vs.find(v => !v.played && seriesPct(v) > 0) || vs.find(v => v.current) || vs[0] || {};
  const allTags = [...(d.genres || []), ...(d.tags || [])].filter(Boolean);
  const uniq = a => a.filter((x, i) => x && a.indexOf(x) === i);
  const tags = uniq(allTags).slice(0, 8);
  const seasonCount = groups.filter(g => g.season > 0).length;
  const meta = [d.year, d.lib, seasonCount ? "共" + seasonCount + "季" : "", vs.length ? vs.length + "集" : ""].filter(Boolean);
  const hero = d.backdrop || d.poster || "";
  const unwatched = vs.filter(v => !v.played);
  const rowTitle = unwatched.length ? "尚未观看" : "全部已看";
  const row = (unwatched.length ? unwatched : vs).slice(0, 12);
  const curPct = seriesPct(cur);
  const curRoute = cur.episode !== undefined ? seriesEpisodeRoute(d.id, cur) : "";
  const curHtml = cur && cur.label ? `<div class="se-current" ${curRoute ? `data-se-route="${esc(curRoute)}"` : ""}>
    <div class="se-current-img"><img src="${esc(seriesThumb(d, cur))}" alt="" loading="lazy"></div>
    <div class="se-current-info">
      <div class="se-current-k">当前集 · ${esc(cur.episode_code || cur.label)}${(!cur.played && curPct > 0) ? " · 已看 " + curPct + "%" : ""}</div>
      <div class="se-current-t">${esc(cur.label || "")}</div>
      <div class="se-current-f">${esc(seriesBaseName(cur.file))}</div>
      <div class="se-current-p">${esc(d.plot || "暂无简介")}</div>
    </div>
  </div>` : "";
  c.innerHTML = `<div class="se-wrap">
    <div class="se-hero">${hero ? `<img src="${esc(hero)}" alt="">` : ""}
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
        <h2>${rowTitle} <small>${unwatched.length ? "共 " + unwatched.length + " 集未看" : "共 " + vs.length + " 集"}</small></h2>
        <div class="se-row">${row.map(v => seriesEpisodeCard(d, v, v === cur)).join("") || '<div class="empty">没有剧集</div>'}</div>
      </div>
      <div class="se-section">
        <h2>全部剧季 <small>共 ${groups.length} 季</small></h2>
        <div class="se-row">${groups.map(g => `<button type="button" class="se-season" data-se-route="${esc(seriesSeasonRoute(d.id, g.season))}">
          <div class="se-season-img"><img src="${esc(d.poster || "")}" alt="" loading="lazy"><span class="se-badge">${g.versions.length}</span></div>
          <div class="se-season-title">${esc(seriesSeasonLabel(g.season))}</div>
          <div class="se-season-sub">${g.versions.length} 集</div>
        </button>`).join("")}</div>
      </div>
    </div>
  </div>`;
  seriesBindActions(d, c, () => renderSeriesRoute(d, shots, r));
  seriesBindNav(d, c, r, () => renderSeriesRoute(d, shots, r));
}
function renderSeriesSeason(d, groups, r, shots){
  const c = $("content");
  const g = groups.find(x => x.season === r.season);
  if (!g){ location.hash = "#/movie/" + encodeURIComponent(d.id); return; }
  const seasonName = seriesSeasonLabel(g.season);
  const first = g.versions[0] || {};
  const hero = d.backdrop || d.poster || "";
  c.innerHTML = `<div class="se-wrap">
    <div class="se-hero">${hero ? `<img src="${esc(hero)}" alt="">` : ""}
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
          <div class="se-ep-thumb"><img src="${esc(seriesThumb(d, v))}" alt="" loading="lazy"></div>
          <div class="se-ep-main">
            <div class="se-ep-title">${v.episode_code ? `<span class="se-ep-code">${esc(v.episode_code)}</span>` : ""}<span>${esc(v.label || "剧集")}</span>${v.played ? `<span class="se-ep-seen">已看</span>` : ""}</div>
            <div class="se-ep-file">${esc(seriesBaseName(v.file))}</div>
            <div class="se-ep-meta">${esc(seriesFileMeta(v) || "—")}${(!v.played && pct > 0) ? " · 已看 " + pct + "%" : ""}</div>
            ${(!v.played && pct > 0) ? `<div class="se-ep-prog"><i style="width:${pct}%"></i></div>` : ""}
          </div>
          <div class="se-ep-acts">${seriesEpActs(v)}</div>
        </div>`;
        }).join("")}</div>
      </div>
    </div>
  </div>`;
  seriesBindNav(d, c, r, () => renderSeriesRoute(d, [], r));
}
function renderSeriesEpisode(d, groups, r, shots){
  const c = $("content");
  let g = groups.find(x => x.season === r.season) || groups[0];
  if (!g){ location.hash = "#/movie/" + encodeURIComponent(d.id); return; }
  let idx = g.versions.findIndex(v => Number(v.episode) === Number(r.episode));
  if (idx < 0) idx = 0;
  const v = g.versions[idx] || {};
  const seasonName = seriesSeasonLabel(g.season);
  const hero = d.backdrop || seriesThumb(d, v) || d.poster || "";
  const more = g.versions.map(x => seriesEpisodeCard(d, x, x === v)).join("");
  const epPct = seriesPct(v);
  const epPlayLabel = (!v.played && epPct > 0) ? "▶ 继续播放 " + epPct + "%" : "▶ 播放";
  c.innerHTML = `<div class="se-wrap">
    <div class="se-hero">${hero ? `<img src="${esc(hero)}" alt="">` : ""}
      <div class="se-top"><button class="se-back" type="button" data-se-back-season="${Number(g.season)}" aria-label="返回季页">‹</button><span class="se-crumb">${esc(d.name || "")} / ${esc(seasonName)} / ${esc(v.label || "")}</span></div>
    </div>
    <div class="se-inner">
      <div class="se-info">
        <span class="se-kicker">${esc(seasonName)}${v.episode_code ? " · " + esc(v.episode_code) : ""}</span>
        <h1>${esc(v.label || v.episode_code || "剧集")}</h1>
        <div class="se-meta"><span>${esc(d.name || "")}</span>${d.year ? `<span>${esc(d.year)}</span>` : ""}${v.episode_code ? `<span>${esc(v.episode_code)}</span>` : ""}${v.played ? `<span>已看</span>` : ((!v.played && epPct > 0) ? `<span>已看 ${epPct}%</span>` : "")}</div>
        <div class="se-actions">
          <button class="se-btn primary" type="button" data-se-play="${esc(v.file || "")}">${epPlayLabel}</button>
          <button class="se-btn ${v.played ? "on" : ""}" type="button" data-se-file-act="played" data-se-file-id="${esc(String(v.file_id || ""))}">${v.played ? "✓ 已看" : "○ 标为已看"}</button>
          <button class="se-btn ${v.favorite ? "on" : ""}" type="button" data-se-file-act="favorite" data-se-file-id="${esc(String(v.file_id || ""))}">${v.favorite ? "♥ 已收藏" : "♡ 收藏"}</button>
          <button class="se-btn" type="button" data-se-back-season="${Number(g.season)}">‹ 返回${esc(seasonName)}</button>
        </div>
      </div>
      <div class="se-ep-detail">
        <div>
          <div class="se-section" style="margin-top:0"><h2>剧情简介</h2><p class="se-ep-plot">${esc(d.plot || "暂无简介")}</p></div>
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
        <h2>更多来自：${esc(seasonName)} <small>${g.versions.length} 集</small></h2>
        <div class="se-row">${more}</div>
      </div>
    </div>
  </div>`;
  seriesBindNav(d, c, r, () => renderSeriesRoute(d, [], r));
}
