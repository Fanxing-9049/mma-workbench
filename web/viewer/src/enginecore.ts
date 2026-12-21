// @ts-nocheck
import { $ } from "../../shared/src/index";

let deps = null;
export function initEngine(d){ deps = d; }
export function getDeps(){ return deps; }

// 记录创建过的媒体节点：即使 ArtPlayer/DPlayer 销毁后把 <video> 移出 DOM，
// 只要还在播放，关闭播放器时也必须能找到并停掉，否则会出现“关掉播放器还有声音”。
const TRACKED_MEDIA = new Set();

export function trackMedia(v){
  if (v) TRACKED_MEDIA.add(v);
}

export function stopMedia(v){
  if (!v) return;
  try { v.pause(); } catch(_){}
  try { v.autoplay = false; v.removeAttribute("autoplay"); } catch(_){}
  try { v.removeAttribute("src"); } catch(_){}
  try { v.load(); } catch(_){}
}

export function destroyPlayer(){
  const old = deps.getCUR(); deps.setCUR(null);
  // ArtPlayer 的网页全屏会把播放器节点移动到 body；销毁前必须先退回容器，否则会留下盖住页面的孤儿节点
  if (old && old.art && old.art.fullscreenWeb){ try { old.art.fullscreenWeb = false; } catch(_){} }
  if (old && old.video){ try { old.video.pause(); old.video.autoplay = false; } catch(_){} }
  if (old){ try { old.destroy(); } catch(_){} }
  // 统一停掉所有创建过的媒体节点（包括已经脱离 DOM 的旧节点）
  TRACKED_MEDIA.forEach(stopMedia);
  TRACKED_MEDIA.clear();
  // 兜底清理容器内/body 上的残留媒体
  document.querySelectorAll("#pvideo video, #pvideo audio, body > .art-video-player video, body > .art-video-player audio")
    .forEach(stopMedia);
  document.querySelectorAll("body > .art-video-player").forEach(e => { try { e.remove(); } catch(_){} });
  const box = $("pvideo"); if (box){ box.innerHTML = ""; box.className = ""; }
}
export function curVideo(){
  const c = deps.getCUR();
  return c && c.video ? c.video : null;
}
export function absTime(){
  const c = deps.getCUR();
  if (!c) return 0;
  const v = curVideo();
  const raw = (typeof c.time === "function") ? c.time() : (v ? v.currentTime : 0);
  const n = Number(raw);
  const p = deps.getPLAYER();
  return (isFinite(n) ? n : 0) + ((p && p._t0) || 0);
}
export function fmtClock(sec){
  sec = Math.max(0, Math.floor(Number(sec) || 0));
  const h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60), ss = sec % 60;
  return (h > 0 ? String(h).padStart(2, "0") + ":" : "") + String(m).padStart(2, "0") + ":" + String(ss).padStart(2, "0");
}
export function sendProgress(stopped){
  const p = deps.getPLAYER();
  const c = deps.getCUR();
  if (!p || !c) return;
  if (p.kind === "folder") return;
  const v = curVideo() || {};
  const ticks = Math.round(absTime() * 1e7);
  let durTicks = 0;
  const pd = Number(p.duration_ticks);
  if (isFinite(pd) && pd > 0){
    durTicks = Math.round(pd);
  } else {
    const dur = Number(v.duration);
    durTicks = (isFinite(dur) && dur > 0) ? Math.round(dur * 1e7) : 0;
  }
  return fetch("/api/emby/progress", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id:p.id, ver:p.ver || "", msid:p.msid, session:p.session, ticks, duration_ticks: durTicks, stopped: !!stopped, paused: !!(v && v.paused) }) }).catch(() => {});
}
export function transcodeURL(meta, start){
  const st = Math.max(0, start || 0).toFixed(3);
  if (meta && meta.kind === "folder"){
    return `/api/transcode?lib=${encodeURIComponent(meta.lib)}&rel=${encodeURIComponent(meta.rel)}&ver=${encodeURIComponent(meta.file || "")}&start=${st}`;
  }
  const id = (meta && (meta.baseId || meta.id)) || "";
  const ver = (meta && meta.ver) || "";
  // Catalog items with a known duration use segmented HLS (1s/2s TS) so start
  // and seek don't restart a fragmented-MP4 pipe; fall back when duration is unknown.
  if (meta && Number(meta.duration_ms) > 0){
    return `/api/hls/master.m3u8?id=${encodeURIComponent(id)}&ver=${encodeURIComponent(ver)}&start=${st}`;
  }
  return `/api/transcode?id=${encodeURIComponent(id)}&ver=${encodeURIComponent(ver)}&start=${st}`;
}
