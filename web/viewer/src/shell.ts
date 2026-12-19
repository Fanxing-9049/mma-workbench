// @ts-nocheck
import { $, fmtBytes, api } from "../../shared/src/index";
import { currentSearchTerm } from "./router";

/* ================= state ================= */
let CFG = null;
let LIBS = null;
export function setCfg(v){ CFG = v; }

/* ================= base helpers ================= */
/* ---------- 服务端登录 ---------- */
(function(){
  const gate = $("loginGate"), form = $("loginForm"), err = $("lgErr");
  if (!gate || !form) return;
  form.addEventListener("submit", async e => {
    e.preventDefault();
    const u = $("lgUser").value.trim(), p = $("lgPass").value;
    const btn = form.querySelector("button[type=submit]");
    if (err) err.classList.remove("show");
    if (btn) btn.disabled = true;
    try {
      const r = await fetch("/api/login", {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: JSON.stringify({user: u, pass: p})
      });
      const d = await r.json().catch(() => ({}));
      if (!r.ok || !d.ok) throw new Error(d.error || "用户名或密码错误");
      location.reload();
    } catch (ex) {
      if (err){ err.textContent = ex.message || "用户名或密码错误"; err.classList.add("show"); }
      if (btn) btn.disabled = false;
      $("lgPass").focus(); $("lgPass").select();
    }
  });
})();

/* ================= theme ================= */
const THM_KEY = "mma_theme";
let THM = localStorage.getItem(THM_KEY) || "system";
const _mq = window.matchMedia("(prefers-color-scheme: dark)");
function applyTheme(){
  const dark = THM === "dark" || (THM === "system" && _mq.matches);
  document.documentElement.dataset.theme = dark ? "dark" : "light";
  const s = $("thm"); if (s) s.value = THM;
}
if (_mq.addEventListener) _mq.addEventListener("change", () => { if (THM === "system") applyTheme(); });
applyTheme();

if ($("thm")) $("thm").onchange = e => { THM = e.target.value; localStorage.setItem(THM_KEY, THM); applyTheme(); };
const _nsb = $("navSearchBtn"), _nsp = $("searchPop"), _nsi = $("navSearchInput");
function closeSearchPop(){ if(_nsp) _nsp.classList.remove("open"); if(_nsb) _nsb.classList.remove("open"); }
if (_nsb && _nsp && _nsi){
  _nsb.addEventListener("click", () => {
    const open = !_nsp.classList.contains("open");
    _nsp.classList.toggle("open", open);
    _nsb.classList.toggle("open", open);
    if (open){ _nsi.value = currentSearchTerm() || ""; setTimeout(() => _nsi.focus(), 30); }
  });
  _nsi.addEventListener("keydown", e => {
    if (e.key === "Enter"){
      e.preventDefault();
      const q = _nsi.value.trim();
      if (!q) return;
      closeSearchPop();
      location.hash = "#/search/" + encodeURIComponent(q);
    } else if (e.key === "Escape"){ closeSearchPop(); _nsb.focus(); }
  });
  document.addEventListener("mousedown", e => {
    if (!_nsp.contains(e.target) && !_nsb.contains(e.target)) closeSearchPop();
  });
}
/* ================= custom page scrollbar ================= */
const _ps = $("pageScroll"), _pst = $("pageScrollThumb");
let _psDrag = false, _psStartY = 0, _psStartTop = 0, _psThumbH = 0;
function psUpdate(){
  if (!_ps || !_pst) return;
  const doc = document.documentElement;
  const sh = doc.scrollHeight, ch = window.innerHeight;
  if (sh <= ch + 2){ _ps.classList.remove("show"); return; }
  _ps.classList.add("show");
  _psThumbH = Math.max(32, Math.round(ch * ch / sh));
  _pst.style.height = _psThumbH + "px";
  const maxScroll = sh - ch, maxTop = ch - _psThumbH;
  const top = maxScroll > 0 ? (window.scrollY / maxScroll) * maxTop : 0;
  _pst.style.top = Math.round(Math.max(0, Math.min(maxTop, top))) + "px";
}
if (_ps && _pst){
  window.addEventListener("scroll", psUpdate, {passive:true});
  window.addEventListener("resize", psUpdate);
  window.addEventListener("load", psUpdate);
  document.addEventListener("load", psUpdate, true);
  _pst.addEventListener("mousedown", e => {
    e.preventDefault(); e.stopPropagation();
    _psDrag = true; _psStartY = e.clientY;
    _psStartTop = parseFloat(_pst.style.top) || 0;
    _ps.classList.add("drag");
    document.body.style.userSelect = "none";
  });
  window.addEventListener("mousemove", e => {
    if (!_psDrag) return;
    const doc = document.documentElement, sh = doc.scrollHeight, ch = window.innerHeight;
    const maxTop = ch - _psThumbH;
    if (maxTop <= 0) return;
    const top = Math.max(0, Math.min(maxTop, _psStartTop + (e.clientY - _psStartY)));
    window.scrollTo(0, (top / maxTop) * (sh - ch));
  });
  window.addEventListener("mouseup", () => {
    if (!_psDrag) return;
    _psDrag = false; _ps.classList.remove("drag");
    document.body.style.userSelect = "";
  });
  _ps.addEventListener("mousedown", e => {
    if (e.target !== _ps) return;
    const r = _ps.getBoundingClientRect();
    const y = e.clientY - r.top;
    const doc = document.documentElement, sh = doc.scrollHeight, ch = window.innerHeight;
    const maxTop = ch - _psThumbH;
    if (maxTop <= 0) return;
    const ratio = Math.max(0, Math.min(1, (y - _psThumbH / 2) / maxTop));
    window.scrollTo(0, ratio * (sh - ch));
  });
  if (window.MutationObserver){
    const _mc = $("content");
    if (_mc) new MutationObserver(() => setTimeout(psUpdate, 80)).observe(_mc, {childList:true, subtree:true});
  }
  setTimeout(psUpdate, 300);
}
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
