// @ts-nocheck
import { esc, fmtBytes } from "../../shared/src/index";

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
  // 剧集模式优先每集抽帧缩略图；poster_scope="version" 常只是同目录共用海报，放后面
  if (v && v.file_id && d && d.episode_mode) return "/api/emby/epthumb?id=" + encodeURIComponent(d.id) + "&fid=" + encodeURIComponent(v.file_id);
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
