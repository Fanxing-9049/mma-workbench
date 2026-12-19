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

export function setSeriesState(v: any): void {
  SERIES_STATE = v;
}

/* ================= 剧集：Emby 风格三层（剧集 / 季 / 单集） ================= */
export function seriesSeasonLabel(s){ return Number(s) === 0 ? "特别篇" : "第" + Number(s) + "季"; }
export function seriesBaseName(f){ return String(f || "").split("/").pop(); }
export function seriesGroups(d){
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
export function seriesThumb(d, v){
  if (v && v.poster && v.poster_scope === "version") return v.poster;
  return d.backdrop || d.poster || "";
}
export function seriesFileMeta(v){
  const parts = [];
  if (v && v.width && v.height) parts.push(v.width + "×" + v.height);
  if (v && v.size) parts.push(fmtBytes(v.size));
  if (v && v.kind) parts.push(String(v.kind).toUpperCase());
  if (v && v.extZh) parts.push("外挂字幕");
  return parts.join(" · ");
}
export function seriesSeasonRoute(id, s){ return "#/movie/" + encodeURIComponent(id) + "/season/" + Number(s); }
export function seriesEpisodeRoute(id, v){
  return "#/movie/" + encodeURIComponent(id) + "/episode/" + Number(v.season || 0) + "/" + Number(v.episode || 0);
}
function seriesPlayVersion(d, v){
  if (!v){ deps.openPlayer(d.id); return; }
  if (String(v.id) !== String(d.id)) deps.openPlayer(v.id);
  else if (v.file) deps.openPlayer(d.id, "", v.file);
  else deps.openPlayer(d.id);
}
export function seriesBindActions(d, root, rerender){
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
export function seriesBindNav(d, root, r, rerender){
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
  seriesBindFileActions(d, root, rerender);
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
export function seriesPct(v){
  const p = Number(v && v.progress_pct);
  return isFinite(p) ? Math.max(0, Math.min(100, p)) : 0;
}
export function seriesEpActs(v){
  const fid = (v && v.file_id !== undefined) ? String(v.file_id) : "";
  return `<span class="se-acts">
    <button type="button" class="se-ep-act ${v.played ? "on" : ""}" data-se-file-act="played" data-se-file-id="${esc(fid)}" title="${v.played ? "取消已看" : "标记已看"}" aria-label="已看">${v.played ? "✓" : "○"}</button>
    <button type="button" class="se-ep-act ${v.favorite ? "on" : ""}" data-se-file-act="favorite" data-se-file-id="${esc(fid)}" title="${v.favorite ? "取消收藏" : "收藏"}" aria-label="收藏">${v.favorite ? "♥" : "♡"}</button>
  </span>`;
}
export function seriesEpisodeCard(d, v, cur){
  const pct = seriesPct(v);
  return `<div class="se-card ${cur ? "cur" : ""}" role="button" tabindex="0" data-se-route="${esc(seriesEpisodeRoute(d.id, v))}">
    <div class="se-card-img"><img src="${esc(seriesThumb(d, v))}" alt="" loading="lazy">${seriesEpActs(v)}${(!v.played && pct > 0) ? `<div class="se-prog"><i style="width:${pct}%"></i></div>` : ""}</div>
    <div class="se-card-title">${esc(v.episode_code || v.label || "剧集")}${v.played ? " · 已看" : ""}</div>
    <div class="se-card-sub">${esc(v.label || seriesBaseName(v.file))}${(!v.played && pct > 0) ? " · " + pct + "%" : ""}</div>
  </div>`;
}
