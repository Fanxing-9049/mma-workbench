// @ts-nocheck
import { $, fmtBytes, api } from "../../shared/src/index";
import "./shellui";
import "./shellscroll";

/* ================= state ================= */
let CFG = null;
let LIBS = null;
export function setCfg(v){ CFG = v; }

/* ================= topbar disk ================= */
export function renderTopDisk(){
  const disks = (CFG && CFG.disks) || [];
  if (!disks.length) { $("topdisk").textContent = ""; return; }
  const d = disks[0];
  const pct = d.total ? Math.round(d.used / d.total * 100) : 0;
  $("topdisk").innerHTML = `<span>存储空间管理</span><span class="pill">已用 ${pct}% · 剩余 ${fmtBytes(d.free)}</span>`;
}
/* ================= 概览 ================= */
export async function ensureLibs(){
  if (LIBS) return LIBS;
  try { LIBS = await api("/api/libs"); } catch(e){ LIBS = { libraries: [] }; }
  return LIBS;
}
let RAIL_BIG = null, RAIL_MDC = null;
export function startRail(track){
  const wrap = track.closest(".heroRail");
  const view = track.closest(".rview");
  if (!wrap || !view) return { nudge(){}, update(){} };
  const prev = wrap.querySelector(".rarrow.prev");
  const next = wrap.querySelector(".rarrow.next");
  const update = () => {
    const max = Math.max(0, view.scrollWidth - view.clientWidth);
    if (prev) prev.disabled = view.scrollLeft <= 2;
    if (next) next.disabled = view.scrollLeft >= max - 2;
  };
  const nudge = dir => {
    const max = Math.max(0, view.scrollWidth - view.clientWidth);
    view.scrollLeft = Math.max(0, Math.min(max, view.scrollLeft + dir * view.clientWidth));
    update();
  };
  if (prev) prev.onclick = () => nudge(-1);
  if (next) next.onclick = () => nudge(1);
  view.addEventListener("scroll", update, { passive: true });
  window.addEventListener("resize", update);
  requestAnimationFrame(update);
  return { nudge, update };
}

export { getCap, setCap, currentPage, currentMovieRoute, currentMovieId, currentLib, currentSearchTerm, route } from "./router";
export { initRealtime } from "./realtime";
