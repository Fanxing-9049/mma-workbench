// @ts-nocheck
import { $ } from "../../shared/src/index";
import { currentSearchTerm } from "./router";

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
