// @ts-nocheck
import { $, esc, fmtBytes, api, toast } from "../../shared/src/index";

export interface SeriesDetailDeps {
  currentPage: () => string;
  currentMovieRoute: () => any;
  openPlayer: (id: any, detailUrl?: any, verFile?: any) => any;
}

let deps: SeriesDetailDeps;

export function initSeriesDetail(d: SeriesDetailDeps): void {
  deps = d;
}

let SERIES_STATE = null;

export function clearSeriesState(): void {
  SERIES_STATE = null;
}

/* ================= 剧集：Emby 风格三层（剧集 / 季 / 单集） ================= */
function seriesSeasonLabel(s){ return Number(s) === 0 ? "特别篇" : "第" + Number(s) + "季"; }
function seriesBaseName(f){ return String(f || "").split("/").pop(); }
function seriesGroups(d){
  const map = new Map();
  for (const v of (d.versions || [])){
    const s = Number(v.season);
    const k = isNaN(s) ? 0 : s;
    if (!map.has(k)) map.set(k, []);
    map.get(k).push(v);
  }
  return [...map.entries()].sort((a, b) => {
    const ka = a[0] === 0 ? 1e9 : a[0], kb = b[0] === 0 ? 1e9 : b[0];
    return ka - kb;
  }).map(([season, versions]) => ({ season, versions }));
}
function seriesThumb(d, v){
  if (v && v.poster && v.poster_scope === "version") return v.poster;
  return d.backdrop || d.poster || "";
}
function seriesFileMeta(v){
  const parts = [];
  if (v && v.width && v.height) parts.push(v.width + "×" + v.height);
  if (v && v.size) parts.push(fmtBytes(v.size));
  if (v && v.kind) parts.push(String(v.kind).toUpperCase());
  if (v && v.extZh) parts.push("外挂字幕");
  return parts.join(" · ");
}
function seriesSeasonRoute(id, s){ return "#/movie/" + encodeURIComponent(id) + "/season/" + Number(s); }
function seriesEpisodeRoute(id, v){
  return "#/movie/" + encodeURIComponent(id) + "/episode/" + Number(v.season || 0) + "/" + Number(v.episode || 0);
}
function seriesPlayVersion(d, v){
  if (!v){ deps.openPlayer(d.id); return; }
  if (String(v.id) !== String(d.id)) deps.openPlayer(v.id);
  else if (v.file) deps.openPlayer(d.id, "", v.file);
  else deps.openPlayer(d.id);
}
function seriesBindActions(d, root, rerender){
  const fav = root.querySelector("[data-se-fav]");
  const wch = root.querySelector("[data-se-watched]");
  const paint = (btn, on, onHtml, offHtml) => {
    if (!btn) return;
    btn.classList.toggle("on", !!on);
    btn.innerHTML = on ? onHtml : offHtml;
  };
  paint(fav, d.favorite, "✓ 已收藏", "＋ 收藏");
  paint(wch, d.played, "● 已看", "○ 标为已看");
  const toggle = async (btn, onAct, act, onHtml, offHtml, key) => {
    if (!btn || btn.disabled) return;
    const on = !!d[key];
    btn.disabled = true;
    try {
      await api("/api/emby/action", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id:d.id, action: on ? onAct : act }) });
      d[key] = !on;
      if (key === "played" && d.episode_mode){
        (d.versions || []).forEach(v => {
          v.played = d.played;
          if (d.played){ v.progress_ms = 0; v.progress_pct = 0; }
        });
      }
      paint(btn, d[key], onHtml, offHtml);
      if (key === "played" && rerender) rerender();
    } catch(e){ toast("操作失败：" + e.message, true); }
    btn.disabled = false;
  };
  if (fav) fav.onclick = () => toggle(fav, "unfavorite", "favorite", "✓ 已收藏", "＋ 收藏", "favorite");
  if (wch) wch.onclick = () => toggle(wch, "unplayed", "played", "● 已看", "○ 标为已看", "played");
}
function seriesGoBack(d, r){
  if (r.view === "episode"){
    location.hash = seriesSeasonRoute(d.id, r.season || 0);
    return;
  }
  if (r.view === "season"){
    location.hash = "#/movie/" + encodeURIComponent(d.id);
    return;
  }
  location.hash = "#/overview";
}
function seriesBindFileActions(d, root, rerender){
  root.querySelectorAll("[data-se-file-act]").forEach(btn => {
    btn.onclick = async (e) => {
      e.preventDefault(); e.stopPropagation();
      if (btn.disabled) return;
      const fid = Number(btn.dataset.seFileId);
      const v = (d.versions || []).find(x => Number(x.file_id) === fid);
      if (!v) return;
      const key = btn.dataset.seFileAct;
      const on = key === "played" ? !!v.played : !!v.favorite;
      const action = key === "played" ? (on ? "unplayed" : "played") : (on ? "unfavorite" : "favorite");
      btn.disabled = true;
      try {
        await api("/api/emby/action", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id:d.id, action, file_id: fid }) });
        v[key] = !on;
        if (key === "played" && v.played){ v.progress_ms = 0; v.progress_pct = 0; }
        d.played = (d.versions || []).length > 0 && (d.versions || []).every(x => x.played);
        if (rerender) rerender();
      } catch(err){ toast("操作失败：" + err.message, true); btn.disabled = false; }
    };
  });
}
function seriesBindNav(d, root, r){
  root.querySelectorAll("[data-se-route]").forEach(el => {
    el.onclick = (e) => {
      if (e.target.closest("button[data-se-play],button[data-se-file-act]")) return;
      location.hash = el.dataset.seRoute;
    };
  });
  root.querySelectorAll("[data-se-play]").forEach(btn => {
    btn.onclick = (e) => {
      e.stopPropagation();
      const file = btn.dataset.sePlay || "";
      const v = (d.versions || []).find(x => x.file === file) || null;
      seriesPlayVersion(d, v);
    };
  });
  root.querySelectorAll("[data-se-back]").forEach(btn => {
    btn.onclick = () => seriesGoBack(d, r);
  });
  root.querySelectorAll("[data-se-back-season]").forEach(btn => {
    btn.onclick = () => { location.hash = seriesSeasonRoute(d.id, btn.dataset.seBackSeason || 0); };
  });
  seriesBindFileActions(d, root, () => renderSeriesRoute(d, [], deps.currentMovieRoute()));
}
/* 键盘回退键（Backspace）逐层返回：单集 → 季 → 剧集 → 首页 */
document.addEventListener("keydown", e => {
  if (e.key !== "Backspace" && e.key !== "BrowserBack") return;
  if (e.ctrlKey || e.metaKey || e.altKey) return;
  const t = e.target;
  if (t && (t.tagName === "INPUT" || t.tagName === "TEXTAREA" || t.tagName === "SELECT" || t.isContentEditable)) return;
  if (deps.currentPage() !== "movie") return;
  const r = deps.currentMovieRoute();
  if (SERIES_STATE && SERIES_STATE.d && SERIES_STATE.d.id === r.id){
    e.preventDefault();
    seriesGoBack(SERIES_STATE.d, r);
    return;
  }
  e.preventDefault();
  location.hash = "#/overview";
});
function seriesPct(v){
  const p = Number(v && v.progress_pct);
  return isFinite(p) ? Math.max(0, Math.min(100, p)) : 0;
}
function seriesEpActs(v){
  const fid = (v && v.file_id !== undefined) ? String(v.file_id) : "";
  return `<span class="se-acts">
    <button type="button" class="se-ep-act ${v.played ? "on" : ""}" data-se-file-act="played" data-se-file-id="${esc(fid)}" title="${v.played ? "取消已看" : "标记已看"}" aria-label="已看">${v.played ? "✓" : "○"}</button>
    <button type="button" class="se-ep-act ${v.favorite ? "on" : ""}" data-se-file-act="favorite" data-se-file-id="${esc(fid)}" title="${v.favorite ? "取消收藏" : "收藏"}" aria-label="收藏">${v.favorite ? "♥" : "♡"}</button>
  </span>`;
}
function seriesEpisodeCard(d, v, cur){
  const pct = seriesPct(v);
  return `<div class="se-card ${cur ? "cur" : ""}" role="button" tabindex="0" data-se-route="${esc(seriesEpisodeRoute(d.id, v))}">
    <div class="se-card-img"><img src="${esc(seriesThumb(d, v))}" alt="" loading="lazy">${seriesEpActs(v)}${(!v.played && pct > 0) ? `<div class="se-prog"><i style="width:${pct}%"></i></div>` : ""}</div>
    <div class="se-card-title">${esc(v.episode_code || v.label || "剧集")}${v.played ? " · 已看" : ""}</div>
    <div class="se-card-sub">${esc(v.label || seriesBaseName(v.file))}${(!v.played && pct > 0) ? " · " + pct + "%" : ""}</div>
  </div>`;
}
export function renderSeriesRoute(d, shots, r){
  SERIES_STATE = { d, r };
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
  seriesBindActions(d, c, () => renderSeriesRoute(d, shots, deps.currentMovieRoute()));
  seriesBindNav(d, c, r);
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
  seriesBindNav(d, c, r);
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
  seriesBindNav(d, c, r);
}
